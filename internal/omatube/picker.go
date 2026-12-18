package omatube

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const PluginID = "allandehn.omatube"

// PluginDir returns the user's installed Omarchy shell plugin directory for omatube.
func PluginDir() string {
	return filepath.Join(HomeDir(), ".config", "omarchy", "plugins", PluginID)
}

func summonOverlay(payload map[string]any) bool {
	if _, err := exec.LookPath("omarchy-shell"); err != nil {
		return false
	}
	if info, err := os.Stat(filepath.Join(PluginDir(), "manifest.json")); err != nil || info.IsDir() {
		return false
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "omarchy-shell", "shell", "summon", PluginID, string(encoded)).Output()
	return err == nil && strings.TrimSpace(string(out)) == "ok"
}

// SummonConsole opens (or toggles) the Quickshell Omatube Console overlay on view ("queue" or "history").
func SummonConsole(view string, toggle bool) bool {
	if view == "" {
		view = "queue"
	}
	return summonOverlay(map[string]any{
		"mode":   "console",
		"view":   view,
		"toggle": toggle,
	})
}

// PickResult holds the outcome of PickHistoryEntry.
type PickResult struct {
	Entry        *HistoryEntry
	RemoveAction bool
}

// ApplyHistoryRemovals executes or dry-runs removing chosen URLs from history.
func ApplyHistoryRemovals(entries []HistoryEntry, toRemove map[string]bool, dryRun bool, notificationsEnabled bool) int {
	if len(toRemove) == 0 {
		return 0
	}
	var ordered []string
	for _, e := range entries {
		if toRemove[e.URL] {
			ordered = append(ordered, e.URL)
		}
	}
	if len(ordered) == 0 {
		for u := range toRemove {
			ordered = append(ordered, u)
		}
		sort.Strings(ordered)
	}

	if dryRun {
		count := len(ordered)
		noun := "items"
		if count == 1 {
			noun = "item"
		}
		fmt.Printf("DRY RUN: would remove %d %s from history:\n", count, noun)
		for _, u := range ordered {
			fmt.Printf("  %s\n", u)
		}
		return 0
	}

	count := RemoveFromHistory(toRemove)
	if count > 0 {
		noun := "items"
		if count == 1 {
			noun = "item"
		}
		msg := fmt.Sprintf("Removed %d %s from history", count, noun)
		fmt.Println(msg)
		if notificationsEnabled {
			Notify("Omatube", msg, "low", true, "", false, nil)
		}
	}
	return 0
}

func runPickerCmd(inputText string, name string, args ...string) (string, bool) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(inputText)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

// PickHistoryRemovals prompts the user to select one or more history URLs for removal.
func PickHistoryRemovals(entries []HistoryEntry, now *float64) map[string]bool {
	rows := BuildHistoryMenuRows(entries, now)
	if len(rows) == 0 {
		return map[string]bool{}
	}

	if _, err := exec.LookPath("omarchy-menu-select"); err == nil {
		var lines []string
		keyMap := make(map[string]string, len(rows))
		for _, r := range rows {
			lines = append(lines, fmt.Sprintf("%s\t%s\t%s", r.Glyph, r.Label, r.Subtext))
			keyMap[fmt.Sprintf("%s\t%s", r.Label, r.Subtext)] = r.Entry.URL
		}
		stdout, ok := runPickerCmd(
			strings.Join(lines, "\n")+"\n",
			"omarchy-menu-select", "Remove from History", "--", "--multiple", "--width", "760", "--maxheight", "520",
		)
		if !ok || strings.TrimSpace(stdout) == "" {
			return map[string]bool{}
		}
		var selected []any
		if err := json.Unmarshal([]byte(stdout), &selected); err != nil {
			return map[string]bool{}
		}
		out := map[string]bool{}
		for _, raw := range selected {
			if val, ok := raw.(string); ok {
				if u, exists := keyMap[val]; exists {
					out[u] = true
				}
			}
		}
		return out
	}

	var plainLines []string
	plainMap := make(map[string]string, len(rows))
	for _, r := range rows {
		line := fmt.Sprintf("%s  %s — %s", r.Glyph, r.Label, r.Subtext)
		plainLines = append(plainLines, line)
		plainMap[line] = r.Entry.URL
	}
	stdinText := strings.Join(plainLines, "\n") + "\n"

	if _, err := exec.LookPath("fzf"); err == nil {
		stdout, ok := runPickerCmd(
			stdinText,
			"fzf", "--multi", "--prompt", "Remove from History > ", "--height", "40%", "--reverse",
		)
		if !ok {
			return map[string]bool{}
		}
		out := map[string]bool{}
		for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
			line = strings.TrimSuffix(line, "\r")
			if u, exists := plainMap[line]; exists {
				out[u] = true
			}
		}
		return out
	}

	if _, err := exec.LookPath("walker"); err == nil {
		stdout, ok := runPickerCmd(stdinText, "walker", "--dmenu", "-p", "Remove from History")
		if !ok {
			return map[string]bool{}
		}
		picked := strings.TrimRight(stdout, "\r\n")
		if u, exists := plainMap[picked]; exists {
			return map[string]bool{u: true}
		}
		return map[string]bool{}
	}

	Notify("Omatube", "No menu picker found (omarchy-menu-select, walker, or fzf)", "normal", true, "", false, nil)
	return map[string]bool{}
}

// PickHistoryEntry prompts the user to select a history entry or the removal action.
func PickHistoryEntry(entries []HistoryEntry, now *float64, allowRemove bool) PickResult {
	rows := BuildHistoryMenuRows(entries, now)
	if len(rows) == 0 {
		return PickResult{}
	}

	if _, err := exec.LookPath("omarchy-menu-select"); err == nil {
		menuLines := make([]string, 0, len(rows)+1)
		keyMap := make(map[string]PickResult, len(rows)+1)
		for i := range rows {
			r := rows[i]
			menuLines = append(menuLines, fmt.Sprintf("%s\t%s\t%s", r.Glyph, r.Label, r.Subtext))
			entryCopy := r.Entry
			keyMap[fmt.Sprintf("%s\t%s", r.Label, r.Subtext)] = PickResult{Entry: &entryCopy}
		}
		if allowRemove {
			menuLines = append(menuLines, fmt.Sprintf("%s\t%s\t%s", HistoryRemoveGlyph, HistoryRemoveLabel, HistoryRemoveSubtext))
			keyMap[fmt.Sprintf("%s\t%s", HistoryRemoveLabel, HistoryRemoveSubtext)] = PickResult{RemoveAction: true}
		}
		stdout, ok := runPickerCmd(
			strings.Join(menuLines, "\n")+"\n",
			"omarchy-menu-select", "Omatube History", "--", "--width", "760", "--maxheight", "520",
		)
		if !ok {
			return PickResult{}
		}
		return keyMap[strings.TrimRight(stdout, "\r\n")]
	}

	plainLines := make([]string, 0, len(rows)+1)
	plainMap := make(map[string]PickResult, len(rows)+1)
	for i := range rows {
		r := rows[i]
		line := fmt.Sprintf("%s  %s — %s", r.Glyph, r.Label, r.Subtext)
		plainLines = append(plainLines, line)
		entryCopy := r.Entry
		plainMap[line] = PickResult{Entry: &entryCopy}
	}
	if allowRemove {
		removeLine := fmt.Sprintf("%s  %s — %s", HistoryRemoveGlyph, HistoryRemoveLabel, HistoryRemoveSubtext)
		plainLines = append(plainLines, removeLine)
		plainMap[removeLine] = PickResult{RemoveAction: true}
	}
	stdinText := strings.Join(plainLines, "\n") + "\n"

	if _, err := exec.LookPath("walker"); err == nil {
		stdout, ok := runPickerCmd(stdinText, "walker", "--dmenu", "-p", "Omatube History")
		if !ok {
			return PickResult{}
		}
		return plainMap[strings.TrimRight(stdout, "\r\n")]
	}

	if _, err := exec.LookPath("fzf"); err == nil {
		stdout, ok := runPickerCmd(
			stdinText,
			"fzf", "--prompt", "Omatube History > ", "--height", "40%", "--reverse",
		)
		if !ok {
			return PickResult{}
		}
		return plainMap[strings.TrimRight(stdout, "\r\n")]
	}

	Notify("Omatube", "No menu picker found (omarchy-menu-select, walker, or fzf)", "normal", true, "", false, nil)
	return PickResult{}
}

// PickPlaylistChoice asks the user whether a mixed video+playlist URL should load the playlist or only the single video.
func PickPlaylistChoice(parsed ParsedMediaURL) string {
	if tmpDir, err := os.MkdirTemp("/tmp", "omatube-prompt-*"); err == nil {
		defer os.RemoveAll(tmpDir)
		selPath := filepath.Join(tmpDir, "selection")
		donePath := filepath.Join(tmpDir, "done")
		if summonOverlay(map[string]any{
			"mode":          "playlist-prompt",
			"url":           parsed.Raw,
			"playlistUrl":   parsed.PlaylistURL,
			"videoUrl":      parsed.VideoURL,
			"provider":      parsed.Provider,
			"selectionFile": selPath,
			"doneFile":      donePath,
		}) {
			deadline := time.Now().Add(60 * time.Second)
			for time.Now().Before(deadline) {
				if _, statErr := os.Stat(donePath); statErr == nil {
					data, _ := os.ReadFile(selPath)
					choice := strings.TrimSpace(string(data))
					if choice == "playlist" || choice == "video" {
						return choice
					}
					return ""
				}
				time.Sleep(25 * time.Millisecond)
			}
			return ""
		}
	}

	type choiceRow struct {
		glyph   string
		label   string
		subtext string
		value   string
	}
	choices := []choiceRow{
		{"󰐑", "Play whole playlist", "Queue all items and start at this video", "playlist"},
		{"󰐊", "Play this video only", "Open only the single video", "video"},
	}

	if _, err := exec.LookPath("omarchy-menu-select"); err == nil {
		lines := make([]string, 0, len(choices))
		keyMap := make(map[string]string, len(choices))
		for _, c := range choices {
			lines = append(lines, fmt.Sprintf("%s\t%s\t%s", c.glyph, c.label, c.subtext))
			keyMap[fmt.Sprintf("%s\t%s", c.label, c.subtext)] = c.value
		}
		stdout, ok := runPickerCmd(
			strings.Join(lines, "\n")+"\n",
			"omarchy-menu-select", "Playlist URL Detected", "--", "--width", "620", "--maxheight", "260",
		)
		if !ok {
			return ""
		}
		return keyMap[strings.TrimRight(stdout, "\r\n")]
	}

	plainLines := make([]string, 0, len(choices))
	plainMap := make(map[string]string, len(choices))
	for _, c := range choices {
		line := fmt.Sprintf("%s  %s — %s", c.glyph, c.label, c.subtext)
		plainLines = append(plainLines, line)
		plainMap[line] = c.value
	}
	stdinText := strings.Join(plainLines, "\n") + "\n"

	if _, err := exec.LookPath("walker"); err == nil {
		stdout, ok := runPickerCmd(stdinText, "walker", "--dmenu", "-p", "Playlist URL Detected")
		if !ok {
			return ""
		}
		return plainMap[strings.TrimRight(stdout, "\r\n")]
	}

	if _, err := exec.LookPath("fzf"); err == nil {
		stdout, ok := runPickerCmd(stdinText, "fzf", "--prompt", "Playlist > ", "--height", "30%", "--reverse")
		if !ok {
			return ""
		}
		return plainMap[strings.TrimRight(stdout, "\r\n")]
	}

	Notify("Omatube", "No menu picker found (omarchy-menu-select, walker, or fzf)", "normal", true, "", false, nil)
	return ""
}
