package omatube

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	HistoryRemoveGlyph   = "󰆴"
	HistoryRemoveLabel   = "Remove from history…"
	HistoryRemoveSubtext = "Drop entries from list (keeps saved resume progress)"
)

var (
	ansiEscapeRe  = regexp.MustCompile(`(?:\x1b\[|\x9b)[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[PX^_][^\x1b]*\x1b\\|\x1b[@-_]`)
	wsControlRe   = regexp.MustCompile("[\t\n\r\\v\\f]+")
	controlCharRe = regexp.MustCompile(`[\x00-\x1f\x7f-\x9f]+`)
	multiSpaceRe  = regexp.MustCompile(` {2,}`)
)

// HistoryEntry represents one item loaded from playback history or the legacy seed file.
type HistoryEntry struct {
	URL           string   `json:"url"`
	Title         string   `json:"title"`
	Pos           float64  `json:"pos"`
	Duration      *float64 `json:"duration,omitempty"`
	Finished      bool     `json:"finished"`
	PlayedAt      float64  `json:"played_at"`
	Source        string   `json:"source,omitempty"`
	HasWatchLater bool     `json:"-"`
}

// HistoryMenuRow represents one formatted menu row.
type HistoryMenuRow struct {
	Glyph   string
	Label   string
	Subtext string
	Entry   HistoryEntry
}

// WatchLaterFile returns the uppercase-MD5 mpv watch_later path for canonicalURL.
func WatchLaterFile(canonicalURL string) string {
	sum := md5.Sum([]byte(canonicalURL))
	digest := strings.ToUpper(hex.EncodeToString(sum[:]))
	return filepath.Join(HomeDir(), ".local", "state", "mpv", "watch_later", digest)
}

// WatchLaterHasAudioChannels reports whether a watch_later entry saved audio-channels.
func WatchLaterHasAudioChannels(canonicalURL string) bool {
	data, err := os.ReadFile(WatchLaterFile(canonicalURL))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "audio-channels=") {
			return true
		}
	}
	return false
}

// WatchLaterStart returns the saved start= position from mpv watch_later, or nil if unavailable.
func WatchLaterStart(canonicalURL string) *float64 {
	data, err := os.ReadFile(WatchLaterFile(canonicalURL))
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		stripped := strings.TrimSpace(line)
		if strings.HasPrefix(stripped, "start=") {
			valStr := strings.SplitN(stripped, "=", 2)[1]
			val, err := strconv.ParseFloat(valStr, 64)
			if err == nil && !math.IsNaN(val) && !math.IsInf(val, 0) && val >= 0 {
				return &val
			}
		}
	}
	return nil
}

// FormatPos formats an exact playback position (e.g. "12m 48s", "1h 18m").
func FormatPos(sec float64) string {
	total := int(sec)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	rem := total % 3600
	m := rem / 60
	s := rem % 60
	if h > 0 {
		if m > 0 {
			return fmt.Sprintf("%dh %dm", h, m)
		}
		return fmt.Sprintf("%dh", h)
	}
	if m > 0 {
		if s > 0 {
			return fmt.Sprintf("%dm %ds", m, s)
		}
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}

// FormatDuration formats a duration rounded to nearest second (e.g. "1h 18m", "35m").
func FormatDuration(sec float64) string {
	total := int(sec + 0.5)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	rem := total % 3600
	m := rem / 60
	s := rem % 60
	if h > 0 && m > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if h > 0 {
		return fmt.Sprintf("%dh", h)
	}
	if m > 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}

// FormatAgo formats a relative timestamp relative to now (defaults to current time if now == nil).
func FormatAgo(playedAt float64, now *float64) string {
	if playedAt <= 0 {
		return ""
	}
	ref := float64(time.Now().UnixNano()) / 1e9
	if now != nil {
		ref = *now
	}
	delta := ref - playedAt
	if delta < 0 {
		delta = 0
	}
	switch {
	case delta < 60:
		return "just now"
	case delta < 3600:
		return fmt.Sprintf("%dm ago", int(delta/60))
	case delta < 86400:
		return fmt.Sprintf("%dh ago", int(delta/3600))
	case delta < 2*86400:
		return "Yesterday"
	case delta < 30*86400:
		return fmt.Sprintf("%dd ago", int(delta/86400))
	default:
		sec := int64(playedAt)
		nsec := int64((playedAt - float64(sec)) * 1e9)
		return time.Unix(sec, nsec).Local().Format("2006-01-02")
	}
}

// SanitizeTitle strips ANSI escape sequences and C0/DEL/C1 control characters from titles.
func SanitizeTitle(raw string, fallback string) string {
	if fallback == "" {
		fallback = "Video"
	}
	text := ansiEscapeRe.ReplaceAllString(raw, "")
	text = wsControlRe.ReplaceAllString(text, " ")
	text = controlCharRe.ReplaceAllString(text, "")
	text = multiSpaceRe.ReplaceAllString(text, " ")
	text = strings.TrimSpace(text)
	if text == "" {
		return fallback
	}
	return text
}

func entrySource(u string, rawSource string) string {
	src := strings.ToLower(strings.TrimSpace(rawSource))
	switch src {
	case "youtube", "x", "other":
		return src
	}
	if IsYouTubeURL(u) {
		return "youtube"
	}
	if IsXURL(u) {
		return "x"
	}
	return "other"
}

func jsonString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func jsonFloat(m map[string]any, key string) (float64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func jsonBool(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	default:
		return true
	}
}

// LoadHistory reads playback history capped by limit (if non-nil), optionally falling back to last-youtube-url.
func LoadHistory(limit *int, fallbackLastURL bool) []HistoryEntry {
	var entries []HistoryEntry
	if limit == nil || *limit > 0 {
		path := HistoryPath()
		if data, err := os.ReadFile(path); err == nil {
			var rawItems []any
			if jsonErr := json.Unmarshal(data, &rawItems); jsonErr == nil && rawItems != nil {
				seen := map[string]bool{}
				for _, rawItem := range rawItems {
					item, ok := rawItem.(map[string]any)
					if !ok || item == nil {
						continue
					}
					u, ok := ValidateHistoryURL(jsonString(item, "url"))
					if !ok || seen[u] {
						continue
					}
					seen[u] = true

					title := SanitizeTitle(jsonString(item, "title"), u)
					pos := 0.0
					if p, ok := jsonFloat(item, "pos"); ok && p >= 0 {
						pos = p
					}
					var dur *float64
					if d, ok := jsonFloat(item, "duration"); ok && d > 0 {
						durVal := d
						dur = &durVal
					}
					finished := jsonBool(item, "finished")
					playedAt := 0.0
					if ts, ok := jsonFloat(item, "played_at"); ok && ts > 0 {
						playedAt = ts
					}

					wlPos := WatchLaterStart(u)
					hasWL := wlPos != nil
					if hasWL {
						pos = *wlPos
						finished = dur != nil && *dur > 30 && *wlPos >= *dur-10
					}

					entries = append(entries, HistoryEntry{
						URL:           u,
						Title:         title,
						Pos:           pos,
						Duration:      dur,
						Finished:      finished,
						PlayedAt:      playedAt,
						Source:        entrySource(u, jsonString(item, "source")),
						HasWatchLater: hasWL,
					})
					if limit != nil && len(entries) >= *limit {
						break
					}
				}
			}
		}
	}

	if len(entries) == 0 && fallbackLastURL {
		if lastCanon, ok := ValidateHistoryURL(ReadLastYouTubeURL()); ok {
			wlPos := WatchLaterStart(lastCanon)
			pos := 0.0
			if wlPos != nil {
				pos = *wlPos
			}
			entries = append(entries, HistoryEntry{
				URL:           lastCanon,
				Title:         lastCanon,
				Pos:           pos,
				Duration:      nil,
				Finished:      false,
				PlayedAt:      0.0,
				Source:        entrySource(lastCanon, ""),
				HasWatchLater: wlPos != nil,
			})
		}
	}

	return entries
}

func shortURLID(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if v := u.Query().Get("v"); v != "" {
		return v
	}
	segs := nonEmptySegments(u.Path)
	if len(segs) > 0 {
		return segs[len(segs)-1]
	}
	return rawURL
}

func truncateRunes(s string, max int, suffix string) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	cut := strings.TrimRight(string(runes[:max]), " \t\r\n")
	return cut + suffix
}

// FormatHistoryRow formats glyph, sanitized label, and metadata subtext for a history entry.
func FormatHistoryRow(entry HistoryEntry, now *float64) (string, string, string) {
	src := entry.Source
	if src == "" {
		src = "other"
	}
	glyph := "󰐊"
	switch src {
	case "youtube":
		glyph = "󰗃"
	case "x":
		glyph = "𝕏"
	}

	fallback := SanitizeTitle(entry.URL, "Video")
	title := entry.Title
	if title == "" {
		title = fallback
	}
	label := SanitizeTitle(title, fallback)
	if len([]rune(label)) > 120 {
		label = truncateRunes(label, 117, "…")
	}

	var parts []string
	switch {
	case entry.Finished:
		if entry.Duration != nil && *entry.Duration > 0 {
			parts = append(parts, "Watched · "+FormatDuration(*entry.Duration))
		} else {
			parts = append(parts, "Watched")
		}
	case entry.Pos >= 5 && entry.Duration != nil && *entry.Duration > 0:
		left := *entry.Duration - entry.Pos
		if left < 0 {
			left = 0
		}
		parts = append(parts, fmt.Sprintf("%s (%s left)", FormatPos(entry.Pos), FormatDuration(left)))
	case entry.Pos >= 5:
		parts = append(parts, FormatPos(entry.Pos))
	case entry.Duration != nil && *entry.Duration > 0:
		parts = append(parts, FormatDuration(*entry.Duration))
	}

	if ago := FormatAgo(entry.PlayedAt, now); ago != "" {
		parts = append(parts, ago)
	}

	if len(parts) == 0 {
		switch src {
		case "youtube":
			parts = append(parts, "YouTube")
		case "x":
			parts = append(parts, "X")
		default:
			parts = append(parts, "Video")
		}
	}

	return glyph, label, strings.Join(parts, " · ")
}

type rowKey struct {
	label   string
	subtext string
}

// BuildHistoryMenuRows formats entries and disambiguates duplicate rows and action-row collisions.
func BuildHistoryMenuRows(entries []HistoryEntry, now *float64) []HistoryMenuRow {
	adjusted := make([]HistoryMenuRow, 0, len(entries))
	counts := map[rowKey]int{
		{label: HistoryRemoveLabel, subtext: HistoryRemoveSubtext}: 1,
	}

	for _, e := range entries {
		glyph, label, subtext := FormatHistoryRow(e, now)
		if label == HistoryRemoveLabel {
			label = fmt.Sprintf("%s (%s)", label, shortURLID(e.URL))
		}
		adjusted = append(adjusted, HistoryMenuRow{
			Glyph:   glyph,
			Label:   label,
			Subtext: subtext,
			Entry:   e,
		})
		counts[rowKey{label: label, subtext: subtext}]++
	}

	out := make([]HistoryMenuRow, 0, len(adjusted))
	for _, row := range adjusted {
		if counts[rowKey{label: row.Label, subtext: row.Subtext}] > 1 {
			row.Subtext = fmt.Sprintf("%s · %s", row.Subtext, shortURLID(row.Entry.URL))
		}
		out = append(out, row)
	}
	return out
}

// RemoveFromHistory drops matching URLs from omatube-history.json without touching watch_later progress.
func RemoveFromHistory(urls map[string]bool) int {
	if len(urls) == 0 {
		return 0
	}
	path := HistoryPath()
	removed := 0
	var keptURLs []string

	if data, err := os.ReadFile(path); err == nil {
		var rawItems []json.RawMessage
		if jsonErr := json.Unmarshal(data, &rawItems); jsonErr == nil && rawItems != nil {
			kept := make([]json.RawMessage, 0, len(rawItems))
			for _, raw := range rawItems {
				var item map[string]any
				if err := json.Unmarshal(raw, &item); err == nil && item != nil {
					rawURL := strings.TrimSpace(jsonString(item, "url"))
					canonItem, ok := ValidateHistoryURL(rawURL)
					if urls[rawURL] || (ok && urls[canonItem]) {
						removed++
						continue
					}
					kept = append(kept, raw)
					if ok && IsResumableURL(canonItem) {
						keptURLs = append(keptURLs, canonItem)
					}
				} else {
					kept = append(kept, raw)
				}
			}
			if removed > 0 {
				if encoded, err := json.Marshal(kept); err == nil {
					tmpPath := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
					if writeErr := os.WriteFile(tmpPath, append(encoded, '\n'), 0o644); writeErr == nil {
						_ = os.Rename(tmpPath, path)
					}
				}
			}
		}
	}

	// Keep last-youtube-url aligned so a removed item doesn't resurface via the fallback seed.
	lastURL := ReadLastYouTubeURL()
	if lastURL != "" {
		canonLast, _ := NormalizeURL(lastURL)
		if urls[lastURL] || urls[canonLast] {
			if removed == 0 {
				removed = 1
			}
			if len(keptURLs) > 0 {
				SaveLastYouTubeURL(keptURLs[0])
			} else {
				_ = os.Remove(LastURLPath())
			}
		}
	}
	return removed
}

// ClearHistory removes all playback history files without touching watch_later progress.
func ClearHistory(dryRun bool) (int, []string) {
	histFile := HistoryPath()
	lastFile := LastURLPath()
	var existingFiles []string
	count := 0

	if info, err := os.Stat(histFile); err == nil && !info.IsDir() {
		existingFiles = append(existingFiles, histFile)
		if data, err := os.ReadFile(histFile); err == nil {
			var rawItems []any
			if json.Unmarshal(data, &rawItems) == nil && rawItems != nil {
				for _, rawItem := range rawItems {
					if m, ok := rawItem.(map[string]any); ok && m != nil && jsonString(m, "url") != "" {
						count++
					}
				}
			}
		}
	}

	if info, err := os.Stat(lastFile); err == nil && !info.IsDir() {
		existingFiles = append(existingFiles, lastFile)
		if count == 0 && ReadLastYouTubeURL() != "" {
			count = 1
		}
	}

	if !dryRun {
		for _, fpath := range existingFiles {
			_ = os.Remove(fpath)
		}
	}

	sort.Strings(existingFiles)
	// Preserve original order [histFile, lastFile] when both exist
	if len(existingFiles) == 2 && existingFiles[0] == lastFile {
		existingFiles[0], existingFiles[1] = existingFiles[1], existingFiles[0]
	}
	return count, existingFiles
}

// WriteHistoryAtomic writes entries to omatube-history.json, enforcing count and byte-size caps.
func WriteHistoryAtomic(entries []HistoryEntry, limit int, maxSizeBytes int64) error {
	path := HistoryPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	if entries == nil {
		entries = []HistoryEntry{}
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if maxSizeBytes > 0 {
		for len(entries) > 0 && int64(len(encoded)+1) > maxSizeBytes {
			entries = entries[:len(entries)-1]
			encoded, err = json.Marshal(entries)
			if err != nil {
				return err
			}
		}
	}
	tmpPath := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmpPath, append(encoded, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// RecordHistoryEntry upserts an entry at the front of omatube-history.json and enforces limits.
func RecordHistoryEntry(entry HistoryEntry, limit int, maxSizeBytes int64) error {
	if limit <= 0 {
		return nil
	}
	canon, ok := ValidateHistoryURL(entry.URL)
	if !ok {
		return nil
	}
	if entry.PlayedAt <= 0 {
		entry.PlayedAt = nowUnixFloat()
	}
	entry.URL = canon
	entry.Title = SanitizeTitle(entry.Title, canon)
	entry.Source = entrySource(canon, entry.Source)
	if entry.Pos < 0 {
		entry.Pos = 0
	}

	existing := LoadHistory(nil, false)
	kept := make([]HistoryEntry, 0, len(existing)+1)
	for _, old := range existing {
		if old.URL == canon {
			if entry.Title == canon && old.Title != "" {
				entry.Title = old.Title
			}
			if entry.Duration == nil && old.Duration != nil {
				d := *old.Duration
				entry.Duration = &d
			}
			continue
		}
		kept = append(kept, old)
	}
	updated := append([]HistoryEntry{entry}, kept...)
	if err := WriteHistoryAtomic(updated, limit, maxSizeBytes); err != nil {
		return err
	}
	if IsResumableURL(canon) {
		SaveLastYouTubeURL(canon)
	}
	return nil
}

// ClearHistoryOlderThan removes history entries older than maxAge without touching watch_later.
func ClearHistoryOlderThan(maxAge time.Duration, dryRun bool, now *float64) (int, int) {
	path := HistoryPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	var rawItems []json.RawMessage
	if json.Unmarshal(data, &rawItems) != nil || rawItems == nil {
		return 0, 0
	}
	ref := nowUnixFloat()
	if now != nil {
		ref = *now
	}
	cutoff := ref - maxAge.Seconds()
	kept := make([]json.RawMessage, 0, len(rawItems))
	removed := 0
	var keptURLs []string
	for _, raw := range rawItems {
		var item map[string]any
		if json.Unmarshal(raw, &item) == nil && item != nil {
			playedAt, hasTS := jsonFloat(item, "played_at")
			if hasTS && playedAt > 0 && playedAt < cutoff {
				removed++
				continue
			}
			if canon, ok := ValidateHistoryURL(jsonString(item, "url")); ok && IsResumableURL(canon) {
				keptURLs = append(keptURLs, canon)
			}
		}
		kept = append(kept, raw)
	}
	if !dryRun && removed > 0 {
		if encoded, err := json.Marshal(kept); err == nil {
			tmpPath := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
			if writeErr := os.WriteFile(tmpPath, append(encoded, '\n'), 0o644); writeErr == nil {
				_ = os.Rename(tmpPath, path)
			}
		}
		lastURL := ReadLastYouTubeURL()
		if lastURL != "" {
			canonLast, _ := NormalizeURL(lastURL)
			found := false
			for _, ku := range keptURLs {
				if ku == lastURL || ku == canonLast {
					found = true
					break
				}
			}
			if !found {
				if len(keptURLs) > 0 {
					SaveLastYouTubeURL(keptURLs[0])
				} else {
					_ = os.Remove(LastURLPath())
				}
			}
		}
	}
	return removed, len(kept)
}
