package omatube

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeTitleAndFormatting(t *testing.T) {
	hostile := "\x1b[31mRed\x1b[0m \x1b]0;spoof\x07Title\x00\x07\x1f\t\nLine\x7f\u0085\u009b32mClean"
	if got := SanitizeTitle(hostile, "Video"); got != "Red Title LineClean" {
		t.Errorf("SanitizeTitle(hostile) = %q, want %q", got, "Red Title LineClean")
	}
	if got := SanitizeTitle("\x1b[31m\x00\x07\x1b[0m", "Fallback"); got != "Fallback" {
		t.Errorf("SanitizeTitle(empty) = %q, want Fallback", got)
	}

	if got := FormatPos(768); got != "12m 48s" {
		t.Errorf("FormatPos(768) = %q", got)
	}
	if got := FormatDuration(2142); got != "35m" {
		t.Errorf("FormatDuration(2142) = %q", got)
	}

	now := 1000000.0
	if got := FormatAgo(now-30, &now); got != "just now" {
		t.Errorf("FormatAgo 30s = %q", got)
	}
	if got := FormatAgo(now-7200, &now); got != "2h ago" {
		t.Errorf("FormatAgo 2h = %q", got)
	}
	if got := FormatAgo(now-86400, &now); got != "Yesterday" {
		t.Errorf("FormatAgo 1d = %q", got)
	}
	if got := FormatAgo(now-3*86400, &now); got != "3d ago" {
		t.Errorf("FormatAgo 3d = %q", got)
	}
}

func TestBuildHistoryMenuRowsDisambiguationAndRemoveCollision(t *testing.T) {
	now := 1000000.0
	yt1 := "https://www.youtube.com/watch?v=UIcS6PxnDnQ"
	yt2 := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	dur := 600.0

	dups := []HistoryEntry{
		{URL: yt1, Title: "Same Title", Pos: 0, Duration: &dur, PlayedAt: now, Source: "youtube"},
		{URL: yt2, Title: "Same Title", Pos: 0, Duration: &dur, PlayedAt: now, Source: "youtube"},
	}
	rows := BuildHistoryMenuRows(dups, &now)
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}
	if rows[0].Subtext == rows[1].Subtext {
		t.Fatalf("duplicate rows were not disambiguated: %q vs %q", rows[0].Subtext, rows[1].Subtext)
	}
	if !strings.Contains(rows[0].Subtext, "UIcS6PxnDnQ") || !strings.Contains(rows[1].Subtext, "dQw4w9WgXcQ") {
		t.Errorf("disambiguated subtexts missing IDs: %q / %q", rows[0].Subtext, rows[1].Subtext)
	}

	spoof := []HistoryEntry{
		{URL: yt1, Title: HistoryRemoveLabel, Pos: 0, Duration: &dur, PlayedAt: now, Source: "youtube"},
	}
	spoofRows := BuildHistoryMenuRows(spoof, &now)
	if spoofRows[0].Label == HistoryRemoveLabel {
		t.Errorf("video matching remove action label was not disambiguated: %q", spoofRows[0].Label)
	}
	if !strings.Contains(spoofRows[0].Label, "UIcS6PxnDnQ") {
		t.Errorf("disambiguated label missing ID: %q", spoofRows[0].Label)
	}
}

func TestLoadHistoryLimitsAndCorruptJSON(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	stateDir := filepath.Join(tmp, ".local", "state", "mpv")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	histFile := HistoryPath()
	lastFile := LastURLPath()

	if err := os.WriteFile(lastFile, []byte("https://www.youtube.com/watch?v=dQw4w9WgXcQ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(histFile, []byte("{corrupt json"), 0o644)

	zero := 0
	// With limit=0 and fallbackLastURL=false -> returns empty even though lastFile exists
	if got := LoadHistory(&zero, false); len(got) != 0 {
		t.Errorf("LoadHistory(0, false) = %d entries, want 0", len(got))
	}
	// With limit=0 and fallbackLastURL=true -> returns seed entry from last-youtube-url
	if got := LoadHistory(&zero, true); len(got) != 1 || got[0].URL != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
		t.Errorf("LoadHistory(0, true) = %+v", got)
	}

	raw, _ := json.Marshal([]map[string]any{
		{"url": "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "title": "One"},
		{"url": "https://evil.example/video", "title": "Bad"},
		{"url": "https://x.com/user/status/123456", "title": "Two"},
		{"url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "title": "Three"},
	})
	if err := os.WriteFile(histFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	two := 2
	got := LoadHistory(&two, true)
	if len(got) != 2 || got[0].Title != "One" || got[1].Title != "Two" {
		t.Errorf("LoadHistory(2) = %+v, want [One Two]", got)
	}
}

func TestRecordHistoryByteCapAndClearOlderThan(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	base := 1_700_000_000.0
	entries := []struct {
		url      string
		title    string
		playedAt float64
	}{
		{"https://www.youtube.com/watch?v=11111111111", "Old One " + strings.Repeat("x", 80), base - 10*86400},
		{"https://www.youtube.com/watch?v=22222222222", "Recent Two " + strings.Repeat("y", 80), base - 2*86400},
		{"https://www.youtube.com/watch?v=33333333333", "Newest Three " + strings.Repeat("z", 80), base - 60},
	}
	for _, e := range entries {
		if err := RecordHistoryEntry(HistoryEntry{
			URL:      e.url,
			Title:    e.title,
			Pos:      30,
			PlayedAt: e.playedAt,
			Source:   "youtube",
		}, 50, 1024*1024); err != nil {
			t.Fatalf("RecordHistoryEntry failed: %v", err)
		}
	}

	// Age prune dry-run should report 1 old entry without deleting it.
	week, _ := ParseAgeDuration("1w")
	rmDry, remDry := ClearHistoryOlderThan(week, true, &base)
	if rmDry != 1 || remDry != 2 {
		t.Fatalf("dry ClearHistoryOlderThan(1w) = (%d, %d), want (1, 2)", rmDry, remDry)
	}
	if len(LoadHistory(nil, false)) != 3 {
		t.Fatalf("expected 3 entries after dry-run")
	}

	rmReal, remReal := ClearHistoryOlderThan(week, false, &base)
	if rmReal != 1 || remReal != 2 {
		t.Fatalf("real ClearHistoryOlderThan(1w) = (%d, %d), want (1, 2)", rmReal, remReal)
	}
	if got := LoadHistory(nil, false); len(got) != 2 {
		t.Fatalf("expected 2 entries after age prune, got %d", len(got))
	}

	// Enforce a tight byte cap (~260 bytes, fits only ~1 entry).
	if err := RecordHistoryEntry(HistoryEntry{
		URL:      "https://www.youtube.com/watch?v=44444444444",
		Title:    "Tight Cap",
		Pos:      10,
		PlayedAt: base,
		Source:   "youtube",
	}, 50, 260); err != nil {
		t.Fatalf("RecordHistoryEntry(260B) failed: %v", err)
	}
	gotCap := LoadHistory(nil, false)
	if len(gotCap) != 1 || gotCap[0].Title != "Tight Cap" {
		t.Fatalf("expected byte-size cap to keep only newest entry, got %+v", gotCap)
	}
}
