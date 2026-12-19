package omatube

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var audioChannelMap = map[string]string{
	"mono":   "mono",
	"stereo": "auto-safe",
}

type desktopMapping struct {
	token   string
	browser string
}

var desktopBrowserMap = []desktopMapping{
	{"google-chrome", "chrome"},
	{"chromium", "chromium"},
	{"brave", "brave"},
	{"firefox", "firefox"},
	{"librewolf", "firefox"},
	{"vivaldi", "vivaldi"},
	{"opera", "opera"},
	{"microsoft-edge", "edge"},
	{"msedge", "edge"},
	{"whale", "whale"},
	{"chrome", "chrome"},
	{"edge", "edge"},
}

var browserProfileCandidates = []desktopMapping{
	{".config/google-chrome", "chrome"},
	{".config/chromium", "chromium"},
	{".config/BraveSoftware/Brave-Browser", "brave"},
	{".mozilla/firefox", "firefox"},
	{".config/vivaldi", "vivaldi"},
	{".config/opera", "opera"},
	{".config/microsoft-edge", "edge"},
}

var safeShellWordRe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// ShellQuote quotes a shell argument compatibly with POSIX sh / Python's shlex.quote.
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if safeShellWordRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// Notify sends a notification via omarchy-notification-send and optionally returns its numeric ID.
func Notify(
	summary string,
	body string,
	urgency string,
	transient bool,
	replaceID string,
	printID bool,
	execArgs []string,
) string {
	if urgency == "" {
		urgency = "low"
	}
	args := []string{"--app-name", "omatube", "-i", IconName, "-u", urgency}
	if transient {
		args = append(args, "--transient")
	}
	if replaceID != "" {
		args = append(args, "-r", replaceID)
	}
	if printID {
		args = append(args, "-p")
	}
	args = append(args, summary)
	if body != "" {
		args = append(args, body)
	}
	if len(execArgs) > 0 {
		args = append(args, "--exec")
		args = append(args, execArgs...)
	}

	cmd := exec.Command("omarchy-notification-send", args...)
	if printID {
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		nid := strings.TrimSpace(string(out))
		if isASCIIAllDigits(nid) {
			return nid
		}
		return ""
	}
	_ = cmd.Run()
	return ""
}

func isASCIIAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ReadClipboard reads the Wayland clipboard via wl-paste.
func ReadClipboard() string {
	out, err := exec.Command("wl-paste", "--no-newline").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// SaveLastYouTubeURL writes canonicalURL to last-youtube-url.
func SaveLastYouTubeURL(canonicalURL string) {
	p := LastURLPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(p, []byte(canonicalURL+"\n"), 0o644)
}

// ReadLastYouTubeURL returns the trimmed contents of last-youtube-url, or "".
func ReadLastYouTubeURL() string {
	data, err := os.ReadFile(LastURLPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// ResolveAudioChannels resolves CLI or soft-default config audio channels vs saved watch_later preference.
func ResolveAudioChannels(cliAudio string, configAudio string, canonicalURL string) string {
	if mapped, ok := audioChannelMap[cliAudio]; ok {
		return mapped
	}
	normCfg := strings.ToLower(strings.TrimSpace(configAudio))
	if mapped, ok := audioChannelMap[normCfg]; ok {
		if WatchLaterHasAudioChannels(canonicalURL) {
			return ""
		}
		return mapped
	}
	return ""
}

// CleanupStaleHeroIcons removes expired temporary hero-*.svg icons older than maxAge.
func CleanupStaleHeroIcons(sockDir string, maxAge time.Duration) {
	entries, err := os.ReadDir(sockDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasPrefix(name, "hero-") || !strings.HasSuffix(name, ".svg") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(sockDir, name))
		}
	}
}

// PauseRunningInstances pauses active mpv instances via their IPC sockets and cleans up dead sockets.
func PauseRunningInstances() int {
	sockDir := IPCDir()
	matches, err := filepath.Glob(filepath.Join(sockDir, "*.sock"))
	if err != nil {
		return 0
	}
	paused := 0
	for _, sockPath := range matches {
		conn, err := net.DialTimeout("unix", sockPath, 200*time.Millisecond)
		if err != nil {
			if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
				_ = os.Remove(sockPath)
			}
			continue
		}
		func() {
			defer conn.Close()
			deadline := time.Now().Add(200 * time.Millisecond)
			_ = conn.SetDeadline(deadline)
			if _, err := conn.Write([]byte(`{"command": ["set_property", "pause", true]}` + "\n")); err != nil {
				return
			}
			paused++
			buf := make([]byte, 4096)
			for time.Now().Before(deadline) {
				_ = conn.SetReadDeadline(deadline)
				n, readErr := conn.Read(buf)
				if n > 0 && strings.ContainsRune(string(buf[:n]), '\n') {
					break
				}
				if readErr != nil || n == 0 {
					break
				}
			}
		}()
	}
	return paused
}

// WindowIsRunning reports whether an omatube window is open in Hyprland.
func WindowIsRunning() bool {
	out, err := exec.Command("hyprctl", "clients", "-j").Output()
	if err != nil || len(out) == 0 {
		return false
	}
	var clients []struct {
		Class string `json:"class"`
	}
	if err := json.Unmarshal(out, &clients); err != nil {
		return false
	}
	for _, c := range clients {
		if c.Class == AppID {
			return true
		}
	}
	return false
}

// FocusOmatubeWindow reveals (if on a special workspace) and focuses the active omatube Hyprland window.
func FocusOmatubeWindow(waitTimeout time.Duration) bool {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return false
	}
	if _, err := exec.LookPath("hyprctl"); err != nil {
		return false
	}

	deadline := time.Now().Add(waitTimeout)
	var address, wsName string
	for {
		out, err := exec.Command("hyprctl", "clients", "-j").Output()
		if err == nil && len(out) > 0 {
			var clients []struct {
				Class     string `json:"class"`
				Address   string `json:"address"`
				Workspace struct {
					Name string `json:"name"`
				} `json:"workspace"`
			}
			if json.Unmarshal(out, &clients) == nil {
				for _, c := range clients {
					if c.Class == AppID && c.Address != "" {
						address = c.Address
						wsName = c.Workspace.Name
						break
					}
				}
			}
		}
		if address != "" || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if address == "" {
		return false
	}

	// Let any closing Quickshell overlay finish releasing focus.
	time.Sleep(50 * time.Millisecond)

	if strings.HasPrefix(wsName, "special:") {
		specialName := strings.TrimPrefix(wsName, "special:")
		alreadyVisible := false
		if monOut, err := exec.Command("hyprctl", "monitors", "-j").Output(); err == nil && len(monOut) > 0 {
			var monitors []struct {
				Focused          bool `json:"focused"`
				SpecialWorkspace struct {
					Name string `json:"name"`
				} `json:"specialWorkspace"`
			}
			if json.Unmarshal(monOut, &monitors) == nil {
				for _, m := range monitors {
					if m.Focused && m.SpecialWorkspace.Name == wsName {
						alreadyVisible = true
						break
					}
				}
			}
		}
		if !alreadyVisible && specialName != "" {
			_ = exec.Command("hyprctl", "dispatch", "togglespecialworkspace", specialName).Run()
		}
	}

	if err := exec.Command("hyprctl", "dispatch", "focuswindow", "address:"+address).Run(); err != nil {
		return false
	}
	return true
}

// MapDesktopToBrowser maps a desktop file ID (e.g. "google-chrome.desktop") to a yt-dlp browser name.
func MapDesktopToBrowser(desktopID string) string {
	name := strings.ToLower(strings.TrimSpace(desktopID))
	name = strings.TrimSuffix(name, ".desktop")
	if name == "" || name == "omarchy-browser" {
		return ""
	}
	for _, m := range desktopBrowserMap {
		if strings.Contains(name, m.token) {
			return m.browser
		}
	}
	return ""
}

// DetectDefaultBrowser detects the active desktop browser for cookie extraction.
func DetectDefaultBrowser() string {
	cmds := [][]string{
		{"omarchy-cmd-default-browser"},
		{"xdg-settings", "get", "default-web-browser"},
	}
	for _, argv := range cmds {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
		cancel()
		if err == nil {
			s := strings.TrimSpace(string(out))
			if s != "" {
				if mapped := MapDesktopToBrowser(s); mapped != "" {
					return mapped
				}
			}
		}
	}

	home := HomeDir()
	for _, cand := range browserProfileCandidates {
		info, err := os.Stat(filepath.Join(home, cand.token))
		if err == nil && info.IsDir() {
			return cand.browser
		}
	}
	return "chromium"
}

// ResolveBrowser resolves configured ("auto" or explicit) browser names.
func ResolveBrowser(configured string) string {
	val := strings.TrimSpace(configured)
	if val == "" {
		return ""
	}
	if strings.EqualFold(val, "auto") {
		return DetectDefaultBrowser()
	}
	return val
}

// CookiesFromBrowserSpec builds yt-dlp's cookies-from-browser argument for use_cookies or x_cookies.
func CookiesFromBrowserSpec(playback PlaybackConfig, flagKey string) string {
	enabled := playback.UseCookies
	if flagKey == "x_cookies" {
		enabled = playback.XCookies
	}
	if !enabled {
		return ""
	}
	browser := ResolveBrowser(playback.Browser)
	if browser == "" {
		return ""
	}
	if strings.EqualFold(browser, "firefox") {
		return browser
	}
	keyring := strings.ToLower(strings.TrimSpace(playback.Keyring))
	if keyring != "" {
		return browser + "+" + keyring
	}
	return browser
}

// YouTubePlayerClient resolves optional yt-dlp YouTube player_client extractor-args.
func YouTubePlayerClient(cliClient *string, playback PlaybackConfig) string {
	raw := playback.PlayerClient
	if cliClient != nil {
		raw = *cliClient
	}
	var parts []string
	for _, p := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	if len(parts) == 0 || (len(parts) == 1 && strings.EqualFold(parts[0], "default")) {
		return ""
	}
	return strings.Join(parts, ",")
}

func formatFloatCompact(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}
