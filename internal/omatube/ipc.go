package omatube

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

var ipcRequestSeq uint64

// YtdlRawOptionsParts returns yt-dlp raw-option pairs appropriate for rawURL.
func YtdlRawOptionsParts(rawURL string, playback PlaybackConfig, cliPlayerClient *string) []string {
	var parts []string
	if IsYouTubeURL(rawURL) {
		if cookieSpec := CookiesFromBrowserSpec(playback, "use_cookies"); cookieSpec != "" {
			parts = append(parts, "cookies-from-browser="+cookieSpec)
		}
		if playerClient := YouTubePlayerClient(cliPlayerClient, playback); playerClient != "" {
			parts = append(parts, "extractor-args=youtube:player_client="+playerClient)
		}
	} else if IsXURL(rawURL) {
		if cookieSpec := CookiesFromBrowserSpec(playback, "x_cookies"); cookieSpec != "" {
			parts = append(parts, "cookies-from-browser="+cookieSpec)
		}
	}
	return parts
}

// isOmatubeSocket verifies that an alive mpv IPC socket belongs to an omatube window.
func isOmatubeSocket(sockPath string) bool {
	if resp, err := SendIPCCommand(sockPath, "get_property", "wayland-app-id"); err == nil {
		if id, ok := resp["data"].(string); ok && id == AppID {
			return true
		}
	}
	if resp, err := SendIPCCommand(sockPath, "get_property", "script-opts"); err == nil {
		if opts, ok := resp["data"].(map[string]any); ok {
			if active, ok := opts["omatube-active"].(string); ok && active == "yes" {
				return true
			}
		}
	}
	return false
}

// FindActiveSocket finds the newest responsive omatube mpv IPC socket in IPCDir(), removing stale sockets.
func FindActiveSocket() string {
	sockDir := IPCDir()
	matches, err := filepath.Glob(filepath.Join(sockDir, "*.sock"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	type sockInfo struct {
		path    string
		modTime time.Time
	}
	cands := make([]sockInfo, 0, len(matches))
	for _, p := range matches {
		if info, err := os.Stat(p); err == nil {
			cands = append(cands, sockInfo{path: p, modTime: info.ModTime()})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		return cands[i].modTime.After(cands[j].modTime)
	})

	for _, c := range cands {
		if _, err := SendIPCCommand(c.path, "get_property", "pid"); err == nil {
			if isOmatubeSocket(c.path) {
				return c.path
			}
		} else if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(c.path)
		}
	}
	return ""
}

// SendIPCCommand sends a JSON IPC request with a unique request_id and waits for the matching reply.
func SendIPCCommand(sockPath string, cmdArgs ...any) (map[string]any, error) {
	conn, err := net.DialTimeout("unix", sockPath, 500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	reqID := int64(atomic.AddUint64(&ipcRequestSeq, 1))
	payload := map[string]any{
		"command":    cmdArgs,
		"request_id": reqID,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(2 * time.Second)
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write(append(encoded, '\n')); err != nil {
		return nil, err
	}

	reader := bufio.NewReader(conn)
	for time.Now().Before(deadline) {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			var resp map[string]any
			if json.Unmarshal(line, &resp) == nil {
				if idVal, ok := resp["request_id"].(float64); ok && int64(idVal) == reqID {
					if errStr, _ := resp["error"].(string); errStr != "" && errStr != "success" {
						return resp, fmt.Errorf("mpv ipc error: %s", errStr)
					}
					return resp, nil
				}
			}
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	return nil, fmt.Errorf("mpv ipc timeout")
}

// BuildMpvFileOptions constructs per-file mpv options for IPC loadfile replacement.
func BuildMpvFileOptions(target QueueTarget, cfg Config, cliAudio string, cliPlayerClient *string, explicitStart *float64) map[string]string {
	opts := map[string]string{
		// Explicitly reset per-file ytdl-raw-options so cookies never leak across providers.
		"ytdl-raw-options": strings.Join(YtdlRawOptionsParts(target.URL, cfg.Playback, cliPlayerClient), ","),
	}
	if audioCh := ResolveAudioChannels(cliAudio, cfg.Playback.Audio, target.URL); audioCh != "" {
		opts["audio-channels"] = audioCh
	}
	if cfg.Playback.HidePlayer {
		opts["vid"] = "no"
	} else {
		opts["vid"] = "auto"
	}
	if explicitStart != nil {
		opts["start"] = formatFloatCompact(*explicitStart)
	} else if WatchLaterStart(target.URL) == nil && target.Pos > 0 {
		opts["start"] = formatFloatCompact(target.Pos)
	}
	return opts
}

// LoadIntoRunningMpv updates Lua metadata and replaces the currently playing media in mpv via IPC.
func LoadIntoRunningMpv(sockPath string, target QueueTarget, cfg Config, cliAudio string, cliPlayerClient *string, explicitStart *float64) error {
	playlistPos := ""
	if target.PlaylistLen > 0 && target.PlaylistIdx > 0 {
		playlistPos = fmt.Sprintf("%d/%d", target.PlaylistIdx, target.PlaylistLen)
	}
	meta := map[string]any{
		"node_id":       target.NodeID,
		"track_id":      target.TrackID,
		"history_url":   target.URL,
		"title":         target.Title,
		"playlist_pos":  playlistPos,
		"playlist_name": target.PlaylistName,
		"started_at":    explicitStart != nil && *explicitStart > 0,
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if _, err := SendIPCCommand(sockPath, "script-message", "omatube-load-meta", string(metaJSON)); err != nil {
		return err
	}
	opts := BuildMpvFileOptions(target, cfg, cliAudio, cliPlayerClient, explicitStart)
	_, err = SendIPCCommand(sockPath, "loadfile", target.URL, "replace", -1, opts)
	return err
}

// QuitMpv asks a running mpv instance to save watch-later state and exit cleanly.
func QuitMpv(sockPath string) error {
	_, err := SendIPCCommand(sockPath, "quit")
	return err
}

// TogglePauseMpv cycles pause state on a running mpv IPC socket.
func TogglePauseMpv(sockPath string) error {
	_, err := SendIPCCommand(sockPath, "cycle", "pause")
	return err
}

// SetAudioChannelsMpv updates audio-channels on a running mpv IPC socket ("mono", "stereo", "default").
func SetAudioChannelsMpv(sockPath, mode string) error {
	norm := strings.ToLower(strings.TrimSpace(mode))
	target := ""
	switch norm {
	case "mono":
		target = "mono"
	case "stereo", "default", "":
		target = "auto-safe"
	default:
		return fmt.Errorf("unsupported audio mode %q (expected mono, stereo, or default)", mode)
	}
	_, err := SendIPCCommand(sockPath, "set_property", "audio-channels", target)
	return err
}

// HideMpvWindow disables video output and destroys the mpv window while audio keeps playing.
func HideMpvWindow(sockPath string) error {
	_, _ = SendIPCCommand(sockPath, "set_property", "force-window", "no")
	_, err := SendIPCCommand(sockPath, "set_property", "vid", "no")
	return err
}

// HasVideoTrack reports whether the currently loaded media in mpv includes a video track.
func HasVideoTrack(sockPath string) bool {
	resp, err := SendIPCCommand(sockPath, "get_property", "track-list")
	if err != nil {
		return false
	}
	tracks, ok := resp["data"].([]any)
	if !ok {
		return false
	}
	for _, raw := range tracks {
		if m, ok := raw.(map[string]any); ok {
			if typ, _ := m["type"].(string); typ == "video" {
				return true
			}
		}
	}
	return false
}

func isVidDisabled(val any) bool {
	switch v := val.(type) {
	case bool:
		return !v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "no")
	default:
		return false
	}
}

func isRemoteStreamURL(p string) bool {
	lower := strings.ToLower(strings.TrimSpace(p))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// ShowMpvWindow re-enables video output on a running mpv instance.
// If the player was previously hidden (vid disabled) and a remote stream was fetched
// audio-only (no video track present), it reloads at the current position.
// It returns reloaded=true when a stream reload was triggered.
func ShowMpvWindow(sockPath string, cfg Config) (bool, error) {
	// Query options/vid before setting vid=auto because mpv reports get_property vid=false
	// for any audio-only stream even when vid=auto, whereas options/vid reflects the
	// actual disabled state (false/"no" vs "auto").
	wasHidden := false
	if optResp, err := SendIPCCommand(sockPath, "get_property", "options/vid"); err == nil {
		wasHidden = isVidDisabled(optResp["data"])
	} else if vidResp, err := SendIPCCommand(sockPath, "get_property", "vid"); err == nil {
		wasHidden = isVidDisabled(vidResp["data"])
	}

	_, _ = SendIPCCommand(sockPath, "set_property", "force-window", "yes")
	if _, err := SendIPCCommand(sockPath, "set_property", "vid", "auto"); err != nil {
		return false, err
	}
	if !wasHidden || HasVideoTrack(sockPath) {
		return false, nil
	}

	pathResp, err := SendIPCCommand(sockPath, "get_property", "path")
	if err != nil {
		return false, nil
	}
	curPath, _ := pathResp["data"].(string)
	curPath = strings.TrimSpace(curPath)
	if !isRemoteStreamURL(curPath) {
		return false, nil
	}

	var startPosPtr *float64
	if posResp, err := SendIPCCommand(sockPath, "get_property", "time-pos"); err == nil {
		if pos, ok := posResp["data"].(float64); ok && pos > 0 {
			p := pos
			startPosPtr = &p
		}
	}
	wasPaused := false
	if pauseResp, err := SendIPCCommand(sockPath, "get_property", "pause"); err == nil {
		if b, ok := pauseResp["data"].(bool); ok {
			wasPaused = b
		}
	}

	target := QueueTarget{URL: curPath}
	q := LoadQueue()
	if q.ActiveNodeID != "" {
		if active, ok := SelectTarget(&q, q.ActiveNodeID, q.ActiveTrackID); ok && strings.TrimSpace(active.URL) == curPath {
			target = active
		}
	}
	cfg.Playback.HidePlayer = false
	if err := LoadIntoRunningMpv(sockPath, target, cfg, "", nil, startPosPtr); err != nil {
		return false, err
	}
	if wasPaused {
		_, _ = SendIPCCommand(sockPath, "set_property", "pause", true)
	}
	return true, nil
}

// QueryMpvStatus queries playback properties from an active mpv IPC socket.
func QueryMpvStatus(sockPath string) map[string]any {
	out := map[string]any{
		"running": false,
	}
	if sockPath == "" {
		return out
	}
	out["socket"] = sockPath
	props := []string{"path", "media-title", "time-pos", "duration", "pause", "audio-channels", "vid", "vo-configured"}
	gotAny := false
	for _, prop := range props {
		resp, err := SendIPCCommand(sockPath, "get_property", prop)
		if err == nil {
			gotAny = true
			if val, ok := resp["data"]; ok {
				out[prop] = val
			}
		}
	}
	out["running"] = gotAny
	return out
}
