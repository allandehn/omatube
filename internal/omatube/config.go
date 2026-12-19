package omatube

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PlaybackConfig holds [playback] settings from config.toml.
type PlaybackConfig struct {
	Audio          string
	PauseExisting  bool
	Notifications  bool
	UseCookies     bool
	XCookies       bool
	SyncYouTube    bool
	Browser        string
	Keyring        string
	PlayerClient   string
	HistoryLimit   int
	Autoplay       bool
	SingleInstance bool
	PlaylistPrompt string
	HistoryMaxSize string
	HidePlayer     bool
}

// WindowConfig holds [window] settings from config.toml.
type WindowConfig struct {
	Workspace       string
	Silent          bool
	Float           bool
	Width           int
	Height          int
	KeepAspectRatio bool
	CascadeStep     int
}

// BindingsConfig holds [bindings] settings from config.toml.
type BindingsConfig struct {
	Launch string
	Resume string
}

// Config holds the full omatube configuration.
type Config struct {
	Playback PlaybackConfig
	Window   WindowConfig
	Bindings BindingsConfig
}

// DefaultConfig returns a copy of the built-in default configuration.
func DefaultConfig() Config {
	return Config{
		Playback: PlaybackConfig{
			Audio:          "default",
			PauseExisting:  true,
			Notifications:  true,
			UseCookies:     true,
			XCookies:       false,
			SyncYouTube:    true,
			Browser:        "auto",
			Keyring:        "GNOMEKEYRING",
			PlayerClient:   "",
			HistoryLimit:   50,
			Autoplay:       true,
			SingleInstance: true,
			PlaylistPrompt: "ask",
			HistoryMaxSize: "10MB",
			HidePlayer:     false,
		},
		Window: WindowConfig{
			Workspace:       "special:scratchpad",
			Silent:          true,
			Float:           true,
			Width:           1280,
			Height:          720,
			KeepAspectRatio: true,
			CascadeStep:     32,
		},
		Bindings: BindingsConfig{
			Launch: "SUPER + SHIFT + Y",
			Resume: "SUPER + CTRL + SHIFT + Y",
		},
	}
}

// HomeDir returns the effective user home directory (respecting $HOME).
func HomeDir() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "/"
}

// ConfigPath returns the user config.toml path.
func ConfigPath() string {
	return filepath.Join(HomeDir(), ".config", "omatube", "config.toml")
}

// LastURLPath returns the legacy last-played URL file path.
func LastURLPath() string {
	return filepath.Join(HomeDir(), ".local", "state", "mpv", "last-youtube-url")
}

// HistoryPath returns the playback history JSON path.
func HistoryPath() string {
	return filepath.Join(HomeDir(), ".local", "state", "mpv", "omatube-history.json")
}

// QueuePath returns the active nested queue JSON path.
func QueuePath() string {
	return filepath.Join(HomeDir(), ".local", "state", "mpv", "omatube-queue.json")
}

// QueueLockPath returns the advisory flock file path for omatube-queue.json.
func QueueLockPath() string {
	return filepath.Join(HomeDir(), ".local", "state", "mpv", "omatube-queue.lock")
}

// MpvLogPath returns the mpv session log path.
func MpvLogPath() string {
	return filepath.Join(HomeDir(), ".local", "state", "mpv", "omatube.log")
}

// IPCDir returns the runtime directory for mpv IPC sockets and temporary hero icons.
func IPCDir() string {
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		rt = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(rt, "mpv-youtube")
}

// LoadConfig loads ~/.config/omatube/config.toml over DefaultConfig, logging a warning on invalid syntax.
func LoadConfig() Config {
	cfg := DefaultConfig()
	path := ConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "omatube: warning: invalid %s: %v\n", path, err)
		}
		return cfg
	}

	parsed, err := parseTOMLSubset(string(data))
	if err != nil {
		fmt.Fprintf(os.Stderr, "omatube: warning: invalid %s: %v\n", path, err)
		return cfg
	}

	if sec, ok := parsed["playback"]; ok {
		applyStr(sec, "audio", &cfg.Playback.Audio)
		applyBool(sec, "pause_existing", &cfg.Playback.PauseExisting)
		applyBool(sec, "notifications", &cfg.Playback.Notifications)
		applyBool(sec, "use_cookies", &cfg.Playback.UseCookies)
		applyBool(sec, "x_cookies", &cfg.Playback.XCookies)
		applyBool(sec, "sync_youtube", &cfg.Playback.SyncYouTube)
		applyStr(sec, "browser", &cfg.Playback.Browser)
		applyStr(sec, "keyring", &cfg.Playback.Keyring)
		applyStr(sec, "player_client", &cfg.Playback.PlayerClient)
		applyInt(sec, "history_limit", 0, &cfg.Playback.HistoryLimit)
		applyBool(sec, "autoplay", &cfg.Playback.Autoplay)
		applyBool(sec, "single_instance", &cfg.Playback.SingleInstance)
		applyStr(sec, "playlist_prompt", &cfg.Playback.PlaylistPrompt)
		applyStr(sec, "history_max_size", &cfg.Playback.HistoryMaxSize)
		applyBool(sec, "hide_player", &cfg.Playback.HidePlayer)
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Playback.PlaylistPrompt)) {
	case "ask", "playlist", "video":
		cfg.Playback.PlaylistPrompt = strings.ToLower(strings.TrimSpace(cfg.Playback.PlaylistPrompt))
	default:
		cfg.Playback.PlaylistPrompt = "ask"
	}
	if sec, ok := parsed["window"]; ok {
		applyStr(sec, "workspace", &cfg.Window.Workspace)
		applyBool(sec, "silent", &cfg.Window.Silent)
		applyBool(sec, "float", &cfg.Window.Float)
		applyInt(sec, "width", 1, &cfg.Window.Width)
		applyInt(sec, "height", 1, &cfg.Window.Height)
		applyBool(sec, "keep_aspect_ratio", &cfg.Window.KeepAspectRatio)
		applyInt(sec, "cascade_step", 0, &cfg.Window.CascadeStep)
	}
	if sec, ok := parsed["bindings"]; ok {
		applyStr(sec, "launch", &cfg.Bindings.Launch)
		applyStr(sec, "resume", &cfg.Bindings.Resume)
	}
	return cfg
}

func applyStr(sec map[string]any, key string, dst *string) {
	if v, ok := sec[key]; ok {
		if s, ok := v.(string); ok {
			*dst = s
		}
	}
}

func applyBool(sec map[string]any, key string, dst *bool) {
	if v, ok := sec[key]; ok {
		if b, ok := v.(bool); ok {
			*dst = b
		}
	}
}

func applyInt(sec map[string]any, key string, minVal int, dst *int) {
	if v, ok := sec[key]; ok {
		if n, ok := v.(int); ok && n >= minVal {
			*dst = n
		}
	}
}

func parseTOMLSubset(src string) (map[string]map[string]any, error) {
	src = strings.TrimPrefix(src, "\uFEFF")
	sections := map[string]map[string]any{}
	current := ""

	lines := strings.Split(src, "\n")
	for idx, rawLine := range lines {
		lineNum := idx + 1
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			end := findSectionClose(line)
			if end < 0 {
				return nil, fmt.Errorf("line %d: unclosed section header", lineNum)
			}
			rest := strings.TrimSpace(line[end+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return nil, fmt.Errorf("line %d: unexpected trailing characters after section", lineNum)
			}
			secName := strings.TrimSpace(line[1:end])
			if secName == "" {
				return nil, fmt.Errorf("line %d: empty section name", lineNum)
			}
			current = secName
			if _, exists := sections[current]; !exists {
				sections[current] = map[string]any{}
			}
			continue
		}

		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("line %d: expected key = value", lineNum)
		}
		key := strings.TrimSpace(line[:eq])
		key = strings.Trim(key, `"'`)
		if key == "" || strings.ContainsAny(key, " \t") {
			return nil, fmt.Errorf("line %d: invalid key %q", lineNum, key)
		}
		valRaw := strings.TrimSpace(line[eq+1:])
		if valRaw == "" {
			return nil, fmt.Errorf("line %d: missing value for %q", lineNum, key)
		}
		val, err := parseTOMLValue(valRaw)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		if _, exists := sections[current]; !exists {
			sections[current] = map[string]any{}
		}
		if _, dup := sections[current][key]; dup {
			return nil, fmt.Errorf("line %d: duplicate key %q", lineNum, key)
		}
		sections[current][key] = val
	}
	return sections, nil
}

func findSectionClose(line string) int {
	for i := 1; i < len(line); i++ {
		if line[i] == ']' {
			return i
		}
	}
	return -1
}

func parseTOMLValue(raw string) (any, error) {
	if strings.HasPrefix(raw, `"`) {
		return parseTOMLBasicString(raw)
	}
	if strings.HasPrefix(raw, `'`) {
		return parseTOMLLiteralString(raw)
	}

	val := stripInlineComment(raw)
	switch val {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}

	cleanNum := strings.ReplaceAll(val, "_", "")
	if base, prefixLen := intRadix(cleanNum); base != 10 {
		if n, err := strconv.ParseInt(cleanNum[prefixLen:], base, 64); err == nil {
			return int(n), nil
		}
		return nil, fmt.Errorf("invalid integer %q", val)
	}
	if n, err := strconv.Atoi(cleanNum); err == nil {
		return n, nil
	}
	if f, err := strconv.ParseFloat(cleanNum, 64); err == nil {
		return f, nil
	}
	return nil, fmt.Errorf("invalid value %q", val)
}

func intRadix(s string) (int, int) {
	switch {
	case strings.HasPrefix(s, "0x"):
		return 16, 2
	case strings.HasPrefix(s, "0o"):
		return 8, 2
	case strings.HasPrefix(s, "0b"):
		return 2, 2
	default:
		return 10, 0
	}
}

func parseTOMLBasicString(raw string) (string, error) {
	var b strings.Builder
	i := 1
	for i < len(raw) {
		ch := raw[i]
		if ch == '"' {
			rest := strings.TrimSpace(raw[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return "", fmt.Errorf("unexpected characters after string")
			}
			return b.String(), nil
		}
		if ch == '\\' {
			i++
			if i >= len(raw) {
				return "", fmt.Errorf("unterminated escape sequence")
			}
			switch raw[i] {
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			default:
				return "", fmt.Errorf("unknown escape \\%c", raw[i])
			}
			i++
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return "", fmt.Errorf("unterminated string")
}

func parseTOMLLiteralString(raw string) (string, error) {
	end := strings.IndexByte(raw[1:], '\'')
	if end < 0 {
		return "", fmt.Errorf("unterminated literal string")
	}
	rest := strings.TrimSpace(raw[1+end+1:])
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return "", fmt.Errorf("unexpected characters after literal string")
	}
	return raw[1 : 1+end], nil
}

func stripInlineComment(raw string) string {
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' {
			return strings.TrimSpace(raw[:i])
		}
	}
	return strings.TrimSpace(raw)
}

var byteSizeRe = regexp.MustCompile(`(?i)^\s*([0-9]+(?:\.[0-9]+)?)\s*(b|k|kb|kib|m|mb|mib|g|gb|gib)?\s*$`)

// ParseByteSize parses strings like "0", "512KB", "10MB", "1GB" into bytes (1024-based).
func ParseByteSize(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty size")
	}
	m := byteSizeRe.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("invalid size %q", raw)
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || val < 0 {
		return 0, fmt.Errorf("invalid size %q", raw)
	}
	var mult float64 = 1
	switch strings.ToLower(m[2]) {
	case "", "b":
		mult = 1
	case "k", "kb", "kib":
		mult = 1024
	case "m", "mb", "mib":
		mult = 1024 * 1024
	case "g", "gb", "gib":
		mult = 1024 * 1024 * 1024
	}
	return int64(val * mult), nil
}

var ageTokenRe = regexp.MustCompile(`(?i)^\s*([0-9]+)\s*([wdhms])\s*$`)

// ParseAgeDuration parses human age strings such as "1w", "7d", "24h", "30m", "60s".
func ParseAgeDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if m := ageTokenRe.FindStringSubmatch(s); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		switch strings.ToLower(m[2]) {
		case "w":
			return time.Duration(n) * 7 * 24 * time.Hour, nil
		case "d":
			return time.Duration(n) * 24 * time.Hour, nil
		case "h":
			return time.Duration(n) * time.Hour, nil
		case "m":
			return time.Duration(n) * time.Minute, nil
		case "s":
			return time.Duration(n) * time.Second, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	return d, nil
}

// SetPlaybackBool sets or updates a boolean key inside [playback] in config.toml, preserving comments.
func SetPlaybackBool(key string, val bool) error {
	valStr := "false"
	if val {
		valStr = "true"
	}
	return setPlaybackRawValue(key, valStr)
}

// SetPlaybackString sets or updates a string key inside [playback] in config.toml, preserving comments.
func SetPlaybackString(key string, val string) error {
	return setPlaybackRawValue(key, strconv.Quote(val))
}

func setPlaybackRawValue(key string, valStr string) error {
	if key == "" {
		return fmt.Errorf("empty config key")
	}
	for _, r := range key {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
			return fmt.Errorf("invalid config key %q", key)
		}
	}

	cfgPath := ConfigPath()
	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if tpl, tplErr := os.ReadFile(ShareFile("config.toml")); tplErr == nil {
			rawBytes = tpl
		} else {
			rawBytes = []byte("[playback]\n")
		}
	}

	lines := strings.Split(string(rawBytes), "\n")
	section := ""
	inPlayback := false
	playbackEnd := -1
	replaced := false

	for i, rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && !strings.HasPrefix(trimmed, "[[") {
			if inPlayback && playbackEnd < 0 {
				playbackEnd = i
			}
			section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			inPlayback = section == "playback"
			continue
		}
		if inPlayback && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if eq := strings.IndexByte(line, '='); eq > 0 {
				lhs := strings.TrimSpace(line[:eq])
				if lhs == key {
					rhs := line[eq+1:]
					comment := ""
					if hash := strings.IndexByte(rhs, '#'); hash >= 0 {
						comment = "  " + strings.TrimSpace(rhs[hash:])
					}
					indentLen := len(line) - len(strings.TrimLeft(line, " \t"))
					indent := line[:indentLen]
					cr := ""
					if strings.HasSuffix(rawLine, "\r") {
						cr = "\r"
					}
					lines[i] = fmt.Sprintf("%s%s = %s%s%s", indent, key, valStr, comment, cr)
					replaced = true
					break
				}
			}
		}
	}

	if !replaced {
		newLine := fmt.Sprintf("%s = %s", key, valStr)
		if playbackEnd >= 0 {
			out := make([]string, 0, len(lines)+1)
			out = append(out, lines[:playbackEnd]...)
			out = append(out, newLine)
			out = append(out, lines[playbackEnd:]...)
			lines = out
		} else if inPlayback {
			// Insert before trailing empty lines if file ended with newline.
			insertAt := len(lines)
			for insertAt > 0 && strings.TrimSpace(lines[insertAt-1]) == "" {
				insertAt--
			}
			out := make([]string, 0, len(lines)+1)
			out = append(out, lines[:insertAt]...)
			out = append(out, newLine)
			out = append(out, lines[insertAt:]...)
			lines = out
		} else {
			if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
				lines = append(lines, "")
			}
			lines = append(lines, "[playback]", newLine, "")
		}
	}

	outText := strings.Join(lines, "\n")
	if !strings.HasSuffix(outText, "\n") {
		outText += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.%d.tmp", cfgPath, os.Getpid())
	if err := os.WriteFile(tmpPath, []byte(outText), 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, cfgPath)
}
