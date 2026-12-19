package omatube

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// PrintHelp prints CLI usage information.
func PrintHelp() {
	fmt.Print(
		fmt.Sprintf("omatube %s - Scratchpad YouTube & X mpv launcher\n\n", Version) +
			"Usage:\n" +
			"  omatube [--queue|--play-next] [--playlist|--single] [--mono|--stereo] [--player-client CLIENT] [--dry-run] [URL]\n" +
			"                                                     Play (or queue) clipboard/argument URL in mpv\n" +
			"  omatube --resume-last [--mono|--stereo] [--player-client CLIENT] [--dry-run]\n" +
			"                                                     Resume last video, or pick from history if multiple exist\n" +
			"  omatube --history [--print] [--mono|--stereo] [--player-client CLIENT] [--dry-run]\n" +
			"                                                     Always open playback history picker (or --print list)\n" +
			"  omatube --history-remove [--dry-run]               Remove entries from history (keeps saved progress)\n" +
			"  omatube --history-clear [AGE] [--dry-run]          Clear all history (or entries older than AGE, e.g. 1w, 7d, 24h)\n" +
			"  omatube console [--history] [--dry-run]          Open or toggle the Quickshell media console\n" +
			"  omatube console-state [--json]                     Dump queue, history, player, and config state\n" +
			"  omatube queue <list|status|play|remove|clear [--dry-run]|next|prev> [ARGS]\n" +
			"                                                     Inspect or control the active playback queue\n" +
			"  omatube player <toggle-pause|hide|show|audio <mono|stereo|default>>\n" +
			"                                                     Control the active mpv Scratchpad window\n" +
			"  omatube config set <autoplay|audio|hide_player> <value>\n" +
			"                                                     Persist [playback] settings in config.toml\n" +
			"  omatube history <list [--json]|remove <URL>>       Inspect or remove watched history entries\n" +
			"  omatube setup [--no-reload]                        Configure mpv, yt-dlp, Hyprland, and config.toml\n" +
			"  omatube remove [--no-reload]                       Remove omatube user configuration\n" +
			"  omatube --version                                  Show version\n" +
			"  omatube --help                                     Show this help\n\n" +
			"Config:\n" +
			"  ~/.config/omatube/config.toml                      Preferences (playback, window, bindings)\n",
	)
}

func containsFlag(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

func hasWhitespace(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func selfExecutable() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return "omatube"
}

func resolveHistoryMaxBytes(playback PlaybackConfig) int64 {
	n, err := ParseByteSize(playback.HistoryMaxSize)
	if err != nil {
		return 10 * 1024 * 1024
	}
	return n
}

func printJSON(v any) int {
	enc, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "omatube: json error: %v\n", err)
		return 1
	}
	fmt.Println(string(enc))
	return 0
}

func spawnPlaylistExpander(nodeID, playlistURL, initialVideoID string) {
	args := []string{
		"--internal-expand-playlist",
		"--node-id=" + nodeID,
		"--playlist-url=" + playlistURL,
	}
	if initialVideoID != "" {
		args = append(args, "--initial-video="+initialVideoID)
	}
	cmd := exec.Command(selfExecutable(), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	_ = cmd.Start()
}

func buildMpvCommand(
	target QueueTarget,
	cfg Config,
	cliAudio string,
	cliPlayerClient *string,
	startSec *float64,
	explicitStart bool,
	loadingMessage string,
	dryRun bool,
) ([]string, string) {
	playback := cfg.Playback
	sockDir := IPCDir()
	logFile := MpvLogPath()
	notifyID := ""
	if !dryRun {
		_ = os.MkdirAll(sockDir, 0o755)
		CleanupStaleHeroIcons(sockDir, 60*time.Second)
		_ = os.MkdirAll(filepath.Dir(logFile), 0o755)
		if playback.Notifications {
			notifyID = Notify("Omatube", loadingMessage, "low", true, "", true, nil)
		}
	}
	ipcSock := filepath.Join(sockDir, fmt.Sprintf("mpv-%d.sock", os.Getpid()))
	resolvedBrowser := ResolveBrowser(playback.Browser)
	notifVal := "no"
	if playback.Notifications {
		notifVal = "yes"
	}

	mpvCmd := []string{
		"mpv",
		"--wayland-app-id=" + AppID,
		"--input-ipc-server=" + ipcSock,
	}
	if playback.HidePlayer {
		mpvCmd = append(mpvCmd, "--force-window=no", "--vid=no")
	} else {
		mpvCmd = append(mpvCmd, "--force-window=immediate")
	}
	if playback.SingleInstance {
		mpvCmd = append(mpvCmd, "--idle=yes")
	}
	mpvCmd = append(mpvCmd,
		"--log-file="+logFile,
		"--script-opts-append=omatube-active=yes",
		"--script-opts-append=omatube-log_file="+logFile,
		"--script-opts-append=omatube-notifications="+notifVal,
		"--script-opts-append=omatube-workspace="+cfg.Window.Workspace,
		"--script-opts-append=omatube-runtime_dir="+sockDir,
		fmt.Sprintf("--script-opts-append=omatube-history_limit=%d", playback.HistoryLimit),
	)
	if playback.SingleInstance {
		mpvCmd = append(mpvCmd,
			"--script-opts-append=omatube-queue_active=yes",
			"--script-opts-append=omatube-omatube_bin="+selfExecutable(),
			"--script-opts-append=omatube-ipc_socket="+ipcSock,
		)
		if target.NodeID != "" {
			mpvCmd = append(mpvCmd, "--script-opts-append=omatube-node_id="+target.NodeID)
		}
		if target.TrackID != "" {
			mpvCmd = append(mpvCmd, "--script-opts-append=omatube-track_id="+target.TrackID)
		}
		if target.PlaylistLen > 0 && target.PlaylistIdx > 0 {
			mpvCmd = append(mpvCmd, fmt.Sprintf("--script-opts-append=omatube-playlist_pos=%d/%d", target.PlaylistIdx, target.PlaylistLen))
		}
	}

	if IsResumableURL(target.URL) && !strings.Contains(target.URL, ",") {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-history_url="+target.URL)
	}
	if resolvedBrowser != "" {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-browser="+resolvedBrowser)
	}
	if notifyID != "" {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-notify_id="+notifyID)
	}
	if explicitStart {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-started_at=yes")
	}

	for _, part := range YtdlRawOptionsParts(target.URL, playback, cliPlayerClient) {
		mpvCmd = append(mpvCmd, "--ytdl-raw-options-append="+part)
	}

	if audioCh := ResolveAudioChannels(cliAudio, playback.Audio, target.URL); audioCh != "" {
		mpvCmd = append(mpvCmd, "--audio-channels="+audioCh)
	}

	if startSec != nil {
		mpvCmd = append(mpvCmd, "--start="+formatFloatCompact(*startSec))
	} else if WatchLaterStart(target.URL) == nil && target.Pos > 0 {
		mpvCmd = append(mpvCmd, "--start="+formatFloatCompact(target.Pos))
	}
	mpvCmd = append(mpvCmd, target.URL)
	return mpvCmd, ipcSock
}

func execMpvProcess(mpvCmd []string) int {
	if uwsmPath, err := exec.LookPath("uwsm-app"); err == nil {
		execArgs := append([]string{"uwsm-app", "--"}, mpvCmd...)
		if err := syscall.Exec(uwsmPath, execArgs, os.Environ()); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: exec uwsm-app: %v\n", err)
			return 1
		}
	}
	mpvPath, err := exec.LookPath("mpv")
	if err != nil {
		fmt.Fprintf(os.Stderr, "omatube: mpv not found: %v\n", err)
		return 127
	}
	if err := syscall.Exec(mpvPath, mpvCmd, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "omatube: exec mpv: %v\n", err)
		return 1
	}
	return 0
}

func playTarget(
	target QueueTarget,
	cfg Config,
	cliAudio string,
	cliPlayerClient *string,
	startSec *float64,
	explicitStart bool,
	loadingMessage string,
	dryRun bool,
) int {
	if cfg.Playback.SingleInstance && !dryRun {
		if sock := FindActiveSocket(); sock != "" {
			if cfg.Playback.Notifications {
				CleanupStaleHeroIcons(IPCDir(), 60*time.Second)
			}
			if err := LoadIntoRunningMpv(sock, target, cfg, cliAudio, cliPlayerClient, startSec); err == nil {
				return 0
			}
		}
	}

	if !cfg.Playback.SingleInstance && !dryRun && cfg.Playback.PauseExisting {
		PauseRunningInstances()
	}

	mpvCmd, _ := buildMpvCommand(target, cfg, cliAudio, cliPlayerClient, startSec, explicitStart, loadingMessage, dryRun)
	if dryRun {
		quoted := make([]string, len(mpvCmd))
		for i, a := range mpvCmd {
			quoted[i] = ShellQuote(a)
		}
		fmt.Println(strings.Join(quoted, " "))
		return 0
	}
	return execMpvProcess(mpvCmd)
}

func cmdQueue(args []string) int {
	if len(args) == 0 {
		PrintHelp()
		return 2
	}
	cfg := LoadConfig()
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list":
		jsonOut := containsFlag(rest, "--json")
		q := LoadQueue()
		EnrichQueueFromWatchLater(&q)
		if jsonOut {
			return printJSON(q)
		}
		if len(q.Nodes) == 0 {
			fmt.Println("Queue is empty.")
			return 0
		}
		for i, n := range q.Nodes {
			activeMark := " "
			if n.ID == q.ActiveNodeID {
				activeMark = "▶"
			}
			if n.Kind == "playlist" {
				exp := ""
				if n.Expanding {
					exp = " [expanding…]"
				}
				fmt.Printf("%s [%d] %s (%d tracks)%s  (id=%s)\n", activeMark, i+1, n.Title, len(n.Items), exp, n.ID)
				for j, tr := range n.Items {
					tMark := " "
					if n.ID == q.ActiveNodeID && tr.ID == q.ActiveTrackID {
						tMark = "▶"
					}
					fmt.Printf("    %s %d/%d %s  (id=%s)\n", tMark, j+1, len(n.Items), tr.Title, tr.ID)
				}
			} else {
				fmt.Printf("%s [%d] %s  (id=%s)\n", activeMark, i+1, n.Title, n.ID)
			}
		}
		return 0

	case "status":
		jsonOut := containsFlag(rest, "--json")
		q := LoadQueue()
		sock := FindActiveSocket()
		player := QueryMpvStatus(sock)
		status := map[string]any{
			"active_node_id":  q.ActiveNodeID,
			"active_track_id": q.ActiveTrackID,
			"queue_count":     len(q.Nodes),
			"player":          player,
		}
		if jsonOut {
			return printJSON(status)
		}
		running, _ := player["running"].(bool)
		fmt.Printf("Queue items: %d | Active node: %s | Player running: %v\n", len(q.Nodes), q.ActiveNodeID, running)
		return 0

	case "play":
		if len(rest) == 0 {
			fmt.Fprintln(os.Stderr, "omatube: queue play requires <node_id> [track_id]")
			return 2
		}
		nodeID := rest[0]
		trackID := ""
		if len(rest) > 1 {
			trackID = rest[1]
		}
		var target QueueTarget
		var found bool
		if _, err := UpdateQueueLocked(func(q *QueueState) error {
			target, found = SelectTarget(q, nodeID, trackID)
			if !found {
				return fmt.Errorf("queue item not found: %s", nodeID)
			}
			return nil
		}); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: %v\n", err)
			return 1
		}
		return playTarget(target, cfg, "", nil, nil, false, "Loading queued video…", false)

	case "remove":
		if len(rest) == 0 {
			fmt.Fprintln(os.Stderr, "omatube: queue remove requires <node_id> [track_id]")
			return 2
		}
		nodeID := rest[0]
		trackID := ""
		if len(rest) > 1 {
			trackID = rest[1]
		}
		var wasPlaying bool
		var nextTarget *QueueTarget
		var deleted bool
		if _, err := UpdateQueueLocked(func(q *QueueState) error {
			wasPlaying = q.ActiveNodeID == nodeID && (trackID == "" || q.ActiveTrackID == trackID)
			deleted = DeleteQueueItem(q, nodeID, trackID)
			if !deleted {
				return fmt.Errorf("queue item not found: %s", nodeID)
			}
			if wasPlaying && len(q.Nodes) > 0 {
				if q.ActiveNodeID != "" {
					if idx := findNodeIndex(q, q.ActiveNodeID); idx >= 0 {
						if t, ok := targetForNode(q.Nodes[idx]); ok {
							q.ActiveNodeID = t.NodeID
							q.ActiveTrackID = t.TrackID
							nextTarget = &t
							return nil
						}
					}
				}
				if t, ok := targetForNode(q.Nodes[0]); ok {
					q.ActiveNodeID = t.NodeID
					q.ActiveTrackID = t.TrackID
					nextTarget = &t
				}
			}
			return nil
		}); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: %v\n", err)
			return 1
		}
		if wasPlaying {
			if sock := FindActiveSocket(); sock != "" {
				if nextTarget != nil && cfg.Playback.Autoplay {
					_ = LoadIntoRunningMpv(sock, *nextTarget, cfg, "", nil, nil)
				} else if nextTarget == nil {
					_ = QuitMpv(sock)
				}
			}
		}
		return 0

	case "clear":
		dryRun := containsFlag(rest, "--dry-run")
		if dryRun {
			q := LoadQueue()
			if len(q.Nodes) == 0 {
				fmt.Println("DRY RUN: Queue is already empty.")
				return 0
			}
			noun := "items"
			if len(q.Nodes) == 1 {
				noun = "item"
			}
			fmt.Printf("DRY RUN: would clear %d queue %s (keeping watch_later and history):\n", len(q.Nodes), noun)
			for _, n := range q.Nodes {
				if n.Kind == "playlist" {
					fmt.Printf("  [playlist] %s (%d tracks)\n", n.Title, len(n.Items))
				} else {
					fmt.Printf("  %s\n", n.Title)
				}
			}
			return 0
		}
		if _, err := UpdateQueueLocked(func(q *QueueState) error {
			q.Nodes = []QueueNode{}
			q.ActiveNodeID = ""
			q.ActiveTrackID = ""
			return nil
		}); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: %v\n", err)
			return 1
		}
		if sock := FindActiveSocket(); sock != "" {
			_ = QuitMpv(sock)
		}
		fmt.Println("Cleared playback queue.")
		return 0

	case "next", "prev":
		var target QueueTarget
		var ok bool
		_, err := UpdateQueueLocked(func(q *QueueState) error {
			if sub == "next" {
				target, ok = NextTarget(q)
			} else {
				target, ok = PrevTarget(q)
			}
			if !ok {
				return fmt.Errorf("no %s item in queue", sub)
			}
			return nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "omatube: %v\n", err)
			return 1
		}
		return playTarget(target, cfg, "", nil, nil, false, "Loading queued video…", false)

	default:
		fmt.Fprintf(os.Stderr, "omatube: unknown queue subcommand %q\n", sub)
		return 2
	}
}

func cmdHistoryList(args []string) int {
	cfg := LoadConfig()
	limit := cfg.Playback.HistoryLimit
	entries := LoadHistory(&limit, false)
	if containsFlag(args, "--json") {
		if entries == nil {
			entries = []HistoryEntry{}
		}
		return printJSON(entries)
	}
	if len(entries) == 0 {
		fmt.Println("No playback history found.")
		return 0
	}
	for _, r := range BuildHistoryMenuRows(entries, nil) {
		fmt.Printf("%s  %s — %s\n", r.Glyph, r.Label, r.Subtext)
	}
	return 0
}

func cmdConsoleState() int {
	cfg := LoadConfig()
	q := LoadQueue()
	EnrichQueueFromWatchLater(&q)
	if q.Nodes == nil {
		q.Nodes = []QueueNode{}
	}
	limit := cfg.Playback.HistoryLimit
	entries := LoadHistory(&limit, false)
	if entries == nil {
		entries = []HistoryEntry{}
	}
	sock := FindActiveSocket()
	player := QueryMpvStatus(sock)
	return printJSON(map[string]any{
		"queue":   q,
		"history": entries,
		"player":  player,
		"config": map[string]any{
			"autoplay":         cfg.Playback.Autoplay,
			"single_instance":  cfg.Playback.SingleInstance,
			"playlist_prompt":  cfg.Playback.PlaylistPrompt,
			"audio":            cfg.Playback.Audio,
			"hide_player":      cfg.Playback.HidePlayer,
			"history_limit":    cfg.Playback.HistoryLimit,
			"history_max_size": cfg.Playback.HistoryMaxSize,
		},
	})
}

func cmdConsole(args []string) int {
	view := "queue"
	if containsFlag(args, "--history") {
		view = "history"
	}
	dryRun := containsFlag(args, "--dry-run")
	if dryRun {
		payload, _ := json.Marshal(map[string]any{
			"mode":   "console",
			"view":   view,
			"toggle": true,
		})
		fmt.Printf("omarchy-shell shell summon %s %s\n", PluginID, ShellQuote(string(payload)))
		return 0
	}
	if SummonConsole(view, true) {
		return 0
	}
	if view == "history" {
		return Main([]string{"--history"})
	}
	return Main([]string{"--resume-last"})
}

func cmdPlayer(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "omatube: usage: omatube player <toggle-pause|hide|show|audio <mono|stereo|default>>")
		return 2
	}
	switch args[0] {
	case "hide", "audio-only":
		if err := SetPlaybackBool("hide_player", true); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: config update failed: %v\n", err)
			return 1
		}
		if sock := FindActiveSocket(); sock != "" {
			if err := HideMpvWindow(sock); err != nil {
				fmt.Fprintf(os.Stderr, "omatube: hide player failed: %v\n", err)
				return 1
			}
		}
		fmt.Println("Player window hidden (audio-only).")
		return 0
	case "show", "video":
		if err := SetPlaybackBool("hide_player", false); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: config update failed: %v\n", err)
			return 1
		}
		sock := FindActiveSocket()
		if sock == "" {
			fmt.Println("Player window will be shown on next launch.")
			return 0
		}
		cfg := LoadConfig()
		if _, err := ShowMpvWindow(sock, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: show player failed: %v\n", err)
			return 1
		}
		FocusOmatubeWindow(4 * time.Second)
		fmt.Println("Player window shown.")
		return 0
	}

	sock := FindActiveSocket()
	if sock == "" {
		fmt.Fprintln(os.Stderr, "omatube: no active omatube player window")
		return 1
	}
	switch args[0] {
	case "toggle-pause":
		if err := TogglePauseMpv(sock); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: toggle pause failed: %v\n", err)
			return 1
		}
		fmt.Println("Toggled playback pause.")
		return 0
	case "audio":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "omatube: usage: omatube player audio <mono|stereo|default>")
			return 2
		}
		if err := SetAudioChannelsMpv(sock, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: %v\n", err)
			return 1
		}
		fmt.Printf("Set audio channels: %s\n", strings.ToLower(strings.TrimSpace(args[1])))
		return 0
	default:
		fmt.Fprintf(os.Stderr, "omatube: unknown player subcommand %q\n", args[0])
		return 2
	}
}

func cmdConfig(args []string) int {
	if len(args) < 3 || args[0] != "set" {
		fmt.Fprintln(os.Stderr, "omatube: usage: omatube config set <autoplay|audio|hide_player> <value>")
		return 2
	}
	key := strings.ToLower(strings.TrimSpace(args[1]))
	rawVal := strings.ToLower(strings.TrimSpace(args[2]))
	switch key {
	case "autoplay":
		cfg := LoadConfig()
		var next bool
		switch rawVal {
		case "on", "true", "1", "yes":
			next = true
		case "off", "false", "0", "no":
			next = false
		case "toggle":
			next = !cfg.Playback.Autoplay
		default:
			fmt.Fprintf(os.Stderr, "omatube: invalid autoplay value %q (expected on, off, or toggle)\n", args[2])
			return 2
		}
		if err := SetPlaybackBool("autoplay", next); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: config update failed: %v\n", err)
			return 1
		}
		fmt.Printf("autoplay = %t\n", next)
		return 0
	case "audio":
		cfg := LoadConfig()
		sock := FindActiveSocket()
		var next string
		switch rawVal {
		case "mono", "stereo", "default":
			next = rawVal
		case "toggle":
			curMono := strings.EqualFold(strings.TrimSpace(cfg.Playback.Audio), "mono")
			if sock != "" {
				if resp, err := SendIPCCommand(sock, "get_property", "audio-channels"); err == nil {
					if ch, ok := resp["data"].(string); ok {
						ch = strings.ToLower(strings.TrimSpace(ch))
						if ch == "mono" {
							curMono = true
						} else if ch != "" {
							curMono = false
						}
					}
				}
			}
			if curMono {
				next = "stereo"
			} else {
				next = "mono"
			}
		default:
			fmt.Fprintf(os.Stderr, "omatube: invalid audio value %q (expected mono, stereo, default, or toggle)\n", args[2])
			return 2
		}
		if err := SetPlaybackString("audio", next); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: config update failed: %v\n", err)
			return 1
		}
		if sock != "" {
			if err := SetAudioChannelsMpv(sock, next); err != nil {
				fmt.Fprintf(os.Stderr, "omatube: %v\n", err)
				return 1
			}
		}
		fmt.Printf("audio = %s\n", next)
		return 0
	case "hide_player":
		cfg := LoadConfig()
		var next bool
		switch rawVal {
		case "on", "true", "1", "yes":
			next = true
		case "off", "false", "0", "no":
			next = false
		case "toggle":
			next = !cfg.Playback.HidePlayer
		default:
			fmt.Fprintf(os.Stderr, "omatube: invalid hide_player value %q (expected on, off, or toggle)\n", args[2])
			return 2
		}
		if err := SetPlaybackBool("hide_player", next); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: config update failed: %v\n", err)
			return 1
		}
		if sock := FindActiveSocket(); sock != "" {
			if next {
				if err := HideMpvWindow(sock); err != nil {
					fmt.Fprintf(os.Stderr, "omatube: hide player failed: %v\n", err)
					return 1
				}
			} else {
				cfg.Playback.HidePlayer = false
				if _, err := ShowMpvWindow(sock, cfg); err != nil {
					fmt.Fprintf(os.Stderr, "omatube: show player failed: %v\n", err)
					return 1
				}
				FocusOmatubeWindow(4 * time.Second)
			}
		}
		fmt.Printf("hide_player = %t\n", next)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "omatube: unsupported config key %q\n", args[1])
		return 2
	}
}

func cmdHistoryRemoveURL(args []string) int {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		fmt.Fprintln(os.Stderr, "omatube: usage: omatube history remove <url>")
		return 2
	}
	raw := strings.TrimSpace(args[0])
	targets := map[string]bool{raw: true}
	if canon, ok := ValidateHistoryURL(raw); ok {
		targets[canon] = true
	}
	removed := RemoveFromHistory(targets)
	fmt.Printf("Removed %d history item(s).\n", removed)
	return 0
}

func cmdInternalHook(mode string, args []string) int {
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	rawURL := fs.String("url", "", "")
	pos := fs.Float64("pos", 0, "")
	dur := fs.Float64("duration", 0, "")
	nodeID := fs.String("node-id", "", "")
	trackID := fs.String("track-id", "", "")
	title := fs.String("title", "", "")
	ipcSock := fs.String("ipc-socket", "", "")
	playlistURL := fs.String("playlist-url", "", "")
	initialVideo := fs.String("initial-video", "", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg := LoadConfig()
	maxBytes := resolveHistoryMaxBytes(cfg.Playback)

	switch mode {
	case "--internal-expand-playlist":
		parsed := ClassifyURL(*playlistURL)
		if parsed.PlaylistURL == "" {
			parsed.PlaylistURL = *playlistURL
		}
		if *nodeID == "" || parsed.PlaylistURL == "" {
			return 2
		}
		if err := ExpandPlaylistNode(*nodeID, parsed, *initialVideo, cfg); err != nil {
			return 1
		}
		return 0

	case "--internal-on-progress":
		var durPtr *float64
		if *dur > 0 {
			d := *dur
			durPtr = &d
		}
		_, _ = UpdateQueueLocked(func(q *QueueState) error {
			UpdateProgress(q, *nodeID, *trackID, *rawURL, *title, *pos, durPtr)
			return nil
		})
		finished := durPtr != nil && *durPtr > 30 && *pos >= (*durPtr-10)
		histPos := *pos
		if finished && durPtr != nil {
			histPos = *durPtr
		}
		_ = RecordHistoryEntry(HistoryEntry{
			URL:      *rawURL,
			Title:    *title,
			Pos:      histPos,
			Duration: durPtr,
			Finished: finished,
			PlayedAt: nowUnixFloat(),
		}, cfg.Playback.HistoryLimit, maxBytes)
		return 0

	case "--internal-on-eof":
		var durPtr *float64
		if *dur > 0 {
			d := *dur
			durPtr = &d
		}
		histPos := *pos
		if durPtr != nil {
			histPos = *durPtr
		}
		_ = RecordHistoryEntry(HistoryEntry{
			URL:      *rawURL,
			Title:    *title,
			Pos:      histPos,
			Duration: durPtr,
			Finished: true,
			PlayedAt: nowUnixFloat(),
		}, cfg.Playback.HistoryLimit, maxBytes)

		var nextTarget *QueueTarget
		var removed bool
		var queueEmpty bool
		_, _ = UpdateQueueLocked(func(q *QueueState) error {
			removed, nextTarget = CompleteTrack(q, *nodeID, *trackID, *rawURL)
			queueEmpty = len(q.Nodes) == 0
			return nil
		})
		if *ipcSock != "" && cfg.Playback.Autoplay {
			if nextTarget != nil {
				_ = LoadIntoRunningMpv(*ipcSock, *nextTarget, cfg, "", nil, nil)
			} else if removed && queueEmpty {
				_ = QuitMpv(*ipcSock)
			}
		}
		return 0
	}
	return 2
}

func handleClearHistoryCommand(clearAge string, dryRun bool, notifications bool) int {
	if clearAge != "" {
		age, err := ParseAgeDuration(clearAge)
		if err != nil {
			fmt.Fprintf(os.Stderr, "omatube: invalid history age %q: %v\n", clearAge, err)
			return 2
		}
		removed, remaining := ClearHistoryOlderThan(age, dryRun, nil)
		noun := "entries"
		if removed == 1 {
			noun = "entry"
		}
		if dryRun {
			fmt.Printf("DRY RUN: would remove %d %s older than %s (%d remaining, watch_later progress kept)\n", removed, noun, clearAge, remaining)
			return 0
		}
		msg := fmt.Sprintf("Removed %d history %s older than %s (%d remaining)", removed, noun, clearAge, remaining)
		if removed == 0 {
			msg = fmt.Sprintf("No playback history entries older than %s.", clearAge)
		}
		fmt.Println(msg)
		if notifications && removed > 0 {
			Notify("Omatube", msg, "low", true, "", false, nil)
		}
		return 0
	}

	count, files := ClearHistory(dryRun)
	if len(files) == 0 {
		if dryRun {
			fmt.Println("DRY RUN: No playback history to clear")
		} else {
			fmt.Println("No playback history to clear.")
		}
		return 0
	}
	noun := "items"
	if count == 1 {
		noun = "item"
	}
	if dryRun {
		if count > 0 {
			fmt.Printf("DRY RUN: would clear %d %s from history (keeping watch_later progress):\n", count, noun)
		} else {
			fmt.Println("DRY RUN: would remove playback history files (keeping watch_later progress):")
		}
		for _, fpath := range files {
			fmt.Printf("  %s\n", fpath)
		}
		return 0
	}
	var msg string
	if count > 0 {
		msg = fmt.Sprintf("Cleared %d %s from history (watch_later progress kept)", count, noun)
	} else {
		msg = "Cleared playback history files (watch_later progress kept)"
	}
	fmt.Println(msg)
	if notifications {
		Notify("Omatube", msg, "low", true, "", false, nil)
	}
	return 0
}

// Main is the CLI entry point for omatube.
func Main(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-V":
			fmt.Printf("omatube %s\n", Version)
			return 0
		case "--help", "-h":
			PrintHelp()
			return 0
		case "setup":
			return CmdSetup(containsFlag(args[1:], "--no-reload"))
		case "remove":
			return CmdRemove(containsFlag(args[1:], "--no-reload"))
		case "queue":
			return cmdQueue(args[1:])
		case "console":
			return cmdConsole(args[1:])
		case "console-state":
			return cmdConsoleState()
		case "player":
			return cmdPlayer(args[1:])
		case "config":
			return cmdConfig(args[1:])
		case "history":
			if len(args) > 1 {
				switch args[1] {
				case "list":
					return cmdHistoryList(args[2:])
				case "remove":
					return cmdHistoryRemoveURL(args[2:])
				}
			}
			fmt.Fprintln(os.Stderr, "omatube: usage: omatube history <list [--json]|remove <url>>")
			return 2
		case "--internal-on-progress", "--internal-on-eof", "--internal-expand-playlist":
			return cmdInternalHook(args[0], args[1:])
		}
	}

	dryRun := false
	resumeLast := false
	showHistory := false
	removeHistory := false
	clearHistoryFlag := false
	clearHistoryAge := ""
	printHistory := false
	queueFlag := false
	playNextFlag := false
	forcePlaylist := false
	forceSingle := false
	cliAudio := ""
	var cliPlayerClient *string
	var positional []string

flagLoop:
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positional = append(positional, args[i+1:]...)
			break flagLoop
		case arg == "--dry-run":
			dryRun = true
		case arg == "--resume-last":
			resumeLast = true
		case arg == "--history":
			showHistory = true
		case arg == "--history-remove":
			removeHistory = true
		case arg == "--history-clear":
			clearHistoryFlag = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				clearHistoryAge = args[i]
			}
		case strings.HasPrefix(arg, "--history-clear="):
			clearHistoryFlag = true
			clearHistoryAge = strings.SplitN(arg, "=", 2)[1]
		case arg == "--print":
			printHistory = true
		case arg == "--queue":
			queueFlag = true
		case arg == "--play-next":
			playNextFlag = true
		case arg == "--playlist":
			forcePlaylist = true
		case arg == "--single":
			forceSingle = true
		case arg == "--mono":
			cliAudio = "mono"
		case arg == "--stereo":
			cliAudio = "stereo"
		case arg == "--player-client":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "omatube: --player-client requires a value")
				return 2
			}
			i++
			val := args[i]
			cliPlayerClient = &val
		case strings.HasPrefix(arg, "--player-client="):
			val := strings.SplitN(arg, "=", 2)[1]
			cliPlayerClient = &val
		default:
			positional = append(positional, arg)
		}
	}

	cfg := LoadConfig()
	playback := cfg.Playback
	historyLimit := playback.HistoryLimit
	notificationsEnabled := playback.Notifications

	if clearHistoryFlag {
		return handleClearHistoryCommand(clearHistoryAge, dryRun, notificationsEnabled)
	}

	if removeHistory {
		entries := LoadHistory(&historyLimit, historyLimit > 0)
		if len(entries) == 0 {
			msg := "No playback history found"
			toast := "No playback history yet"
			if historyLimit == 0 {
				msg = "Playback history is disabled (history_limit = 0)"
				toast = "Playback history is disabled"
			}
			if dryRun {
				fmt.Printf("IGNORED: %s\n", msg)
			} else {
				Notify("Omatube", toast, "low", true, "", false, nil)
			}
			return 0
		}
		toRemove := PickHistoryRemovals(entries, nil)
		return ApplyHistoryRemovals(entries, toRemove, dryRun, notificationsEnabled)
	}

	if showHistory || resumeLast {
		if !dryRun && !printHistory {
			if showHistory {
				if SummonConsole("history", true) {
					return 0
				}
			} else {
				q := LoadQueue()
				histPre := LoadHistory(&historyLimit, historyLimit > 0 || resumeLast)
				if len(q.Nodes) > 0 {
					if SummonConsole("queue", true) {
						return 0
					}
				} else if len(histPre) > 1 {
					if SummonConsole("history", true) {
						return 0
					}
				}
			}
		}

		entries := LoadHistory(&historyLimit, historyLimit > 0 || resumeLast)
		if len(entries) == 0 {
			var dryMsg, toastMsg string
			switch {
			case showHistory && historyLimit == 0:
				dryMsg = "IGNORED: Playback history is disabled (history_limit = 0)"
				toastMsg = "Playback history is disabled"
			case showHistory:
				dryMsg = "IGNORED: No playback history found"
				toastMsg = "No playback history yet"
			default:
				dryMsg = "IGNORED: No last played YouTube or X video found"
				toastMsg = "No last played YouTube or X video found"
			}
			if dryRun || printHistory {
				fmt.Println(dryMsg)
			} else {
				Notify("Omatube", toastMsg, "low", true, "", false, nil)
			}
			return 0
		}

		if showHistory && printHistory {
			for _, r := range BuildHistoryMenuRows(entries, nil) {
				fmt.Printf("%s  %s — %s\n", r.Glyph, r.Label, r.Subtext)
			}
			return 0
		}

		var chosen *HistoryEntry
		loadingMessage := "Loading video…"
		if !showHistory && len(entries) == 1 {
			if !playback.SingleInstance && !dryRun && WindowIsRunning() {
				Notify("Omatube", "Already open on Scratchpad (Super+S)", "low", true, "", false, nil)
				return 0
			}
			e := entries[0]
			chosen = &e
			loadingMessage = "Resuming last video…"
		} else {
			picked := PickHistoryEntry(entries, nil, true)
			if picked.RemoveAction {
				toRemove := PickHistoryRemovals(entries, nil)
				return ApplyHistoryRemovals(entries, toRemove, dryRun, notificationsEnabled)
			}
			if picked.Entry == nil {
				return 0
			}
			chosen = picked.Entry
		}

		canonURL, valid := ValidateHistoryURL(chosen.URL)
		if !valid {
			if dryRun {
				fmt.Println("IGNORED: History entry does not contain a valid YouTube or X URL")
			} else {
				Notify("Omatube", "History entry does not contain a valid YouTube or X URL", "low", true, "", false, nil)
			}
			return 0
		}

		var startSec *float64
		if chosen.HasWatchLater {
			startSec = nil
			if loadingMessage == "Loading video…" {
				loadingMessage = "Resuming video…"
			}
		} else if !chosen.Finished && chosen.Pos >= 5.0 {
			posCopy := chosen.Pos
			startSec = &posCopy
			if loadingMessage == "Loading video…" {
				loadingMessage = "Resuming video…"
			}
		}

		parsed := ClassifyURL(canonURL)
		target := QueueTarget{
			URL:    canonURL,
			Title:  chosen.Title,
			Source: parsed.Provider,
		}
		if !dryRun {
			if IsResumableURL(canonURL) {
				SaveLastYouTubeURL(canonURL)
			}
			if playback.SingleInstance {
				_, _ = UpdateQueueLocked(func(q *QueueState) error {
					t, ok := IngestVideo(q, InsertPlayNow, parsed, chosen.Title)
					if ok {
						target = t
					}
					return nil
				})
			}
		}
		return playTarget(target, cfg, cliAudio, cliPlayerClient, startSec, false, loadingMessage, dryRun)
	}

	raw := ""
	if len(positional) > 0 {
		raw = positional[0]
	} else {
		raw = ReadClipboard()
	}
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "<") && strings.HasSuffix(u, ">") && len(u) >= 2 {
		u = strings.TrimSpace(u[1 : len(u)-1])
	}

	if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || hasWhitespace(u) {
		if dryRun {
			fmt.Println("IGNORED: Clipboard does not contain a URL")
		} else {
			Notify("mpv clipboard", "Clipboard does not contain a URL", "low", true, "", false, nil)
		}
		return 0
	}

	insertMode := InsertPlayNow
	if queueFlag {
		insertMode = InsertQueue
	} else if playNextFlag {
		insertMode = InsertPlayNext
	}

	parsed := ClassifyURL(u)
	usePlaylist := false
	switch parsed.Kind {
	case URLKindPlaylist:
		usePlaylist = true
	case URLKindVideoInPlaylist:
		switch {
		case forcePlaylist:
			usePlaylist = true
		case forceSingle:
			usePlaylist = false
		case playback.PlaylistPrompt == "playlist":
			usePlaylist = true
		case playback.PlaylistPrompt == "video":
			usePlaylist = false
		default:
			if dryRun {
				usePlaylist = false
			} else {
				choice := PickPlaylistChoice(parsed)
				if choice == "" {
					return 0
				}
				usePlaylist = choice == "playlist"
			}
		}
	}

	if usePlaylist {
		if dryRun {
			fmt.Printf("DRY RUN: would %s playlist %s\n", insertMode, parsed.PlaylistURL)
			return 0
		}
		if parsed.Kind == URLKindVideoInPlaylist && parsed.VideoURL != "" {
			var startSec *float64
			explicitStart := false
			if parsed.StartSeconds != nil {
				v := *parsed.StartSeconds
				startSec = &v
				explicitStart = v > 0
			}
			initPos := 0.0
			if startSec != nil {
				initPos = *startSec
			}
			initTrack := QueueTrack{
				ID:     newQueueID("t"),
				URL:    parsed.VideoURL,
				Title:  parsed.VideoURL,
				Pos:    initPos,
				Source: parsed.Provider,
			}
			var target QueueTarget
			_, err := UpdateQueueLocked(func(q *QueueState) error {
				t, ok := IngestPlaylist(q, insertMode, PlaylistMeta{
					URL:    parsed.PlaylistURL,
					Title:  "Loading playlist…",
					Source: parsed.Provider,
					Tracks: []QueueTrack{initTrack},
				}, parsed.VideoID, true)
				if !ok {
					return fmt.Errorf("failed to queue playlist")
				}
				target = t
				return nil
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "omatube: %v\n", err)
				return 1
			}
			if IsResumableURL(target.URL) {
				SaveLastYouTubeURL(target.URL)
			}
			spawnPlaylistExpander(target.NodeID, parsed.PlaylistURL, parsed.VideoID)
			if insertMode != InsertPlayNow {
				if notificationsEnabled {
					Notify("Omatube", "Added playlist to queue", "low", true, "", false, nil)
				}
				return 0
			}
			return playTarget(target, cfg, cliAudio, cliPlayerClient, startSec, explicitStart, "Loading playlist…", false)
		}

		// Pure playlist URL (/playlist?list=...): fetch flat items first.
		notifyID := ""
		if notificationsEnabled {
			notifyID = Notify("Omatube", "Fetching playlist…", "low", true, "", true, nil)
		}
		meta, err := FetchPlaylist(parsed, cfg)
		if err != nil {
			Notify("Omatube: playlist failed", err.Error(), "critical", false, notifyID, false, nil)
			return 1
		}
		var target QueueTarget
		_, lockErr := UpdateQueueLocked(func(q *QueueState) error {
			t, ok := IngestPlaylist(q, insertMode, meta, "", false)
			if !ok {
				return fmt.Errorf("playlist contained no items")
			}
			target = t
			return nil
		})
		if lockErr != nil {
			Notify("Omatube: queue error", lockErr.Error(), "critical", false, notifyID, false, nil)
			return 1
		}
		if IsResumableURL(target.URL) {
			SaveLastYouTubeURL(target.URL)
		}
		if insertMode != InsertPlayNow {
			msg := fmt.Sprintf("Queued playlist: %s (%d tracks)", meta.Title, len(meta.Tracks))
			fmt.Println(msg)
			if notificationsEnabled {
				Notify("Omatube", msg, "low", true, notifyID, false, nil)
			}
			return 0
		}
		return playTarget(target, cfg, cliAudio, cliPlayerClient, nil, false, fmt.Sprintf("Loading %s…", meta.Title), false)
	}

	// Single video / X / other URL
	canonURL := parsed.VideoURL
	if canonURL == "" {
		canonURL = parsed.CanonicalURL
	}
	var startSec *float64
	explicitStart := false
	if parsed.StartSeconds != nil {
		v := *parsed.StartSeconds
		startSec = &v
		explicitStart = v > 0
	}

	if dryRun {
		if insertMode != InsertPlayNow {
			fmt.Printf("DRY RUN: would %s video %s\n", insertMode, canonURL)
			return 0
		}
		target := QueueTarget{
			URL:    canonURL,
			Title:  canonURL,
			Source: parsed.Provider,
		}
		if startSec != nil {
			target.Pos = *startSec
		}
		return playTarget(target, cfg, cliAudio, cliPlayerClient, startSec, explicitStart, "Loading video…", true)
	}

	if IsResumableURL(canonURL) {
		SaveLastYouTubeURL(canonURL)
	}

	target := QueueTarget{
		URL:    canonURL,
		Title:  canonURL,
		Source: parsed.Provider,
	}
	if playback.SingleInstance || insertMode != InsertPlayNow {
		_, err := UpdateQueueLocked(func(q *QueueState) error {
			t, ok := IngestVideo(q, insertMode, parsed, canonURL)
			if ok {
				target = t
			}
			return nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "omatube: queue update error: %v\n", err)
			return 1
		}
	}

	if insertMode != InsertPlayNow {
		msg := "Added to queue"
		if insertMode == InsertPlayNext {
			msg = "Added to play next"
		}
		fmt.Printf("%s: %s\n", msg, target.URL)
		if notificationsEnabled {
			Notify("Omatube", msg, "low", true, "", false, nil)
		}
		return 0
	}

	return playTarget(target, cfg, cliAudio, cliPlayerClient, startSec, explicitStart, "Loading video…", false)
}
