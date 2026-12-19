package omatube

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseByteSize(t *testing.T) {
	cases := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"0", 0, false},
		{"512B", 512, false},
		{"10KB", 10 * 1024, false},
		{"10MB", 10 * 1024 * 1024, false},
		{"1gb", 1024 * 1024 * 1024, false},
		{"", 0, true},
		{"-5MB", 0, true},
		{"10TB", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseByteSize(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseByteSize(%q) err=%v wantErr=%v", tc.in, err, tc.wantErr)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("ParseByteSize(%q)=%d want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseAgeDuration(t *testing.T) {
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"1w", 7 * 24 * time.Hour, false},
		{"7d", 7 * 24 * time.Hour, false},
		{"24h", 24 * time.Hour, false},
		{"30m", 30 * time.Minute, false},
		{"2h30m", 150 * time.Minute, false},
		{"0d", 0, true},
		{"-1w", 0, true},
		{"bad", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseAgeDuration(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseAgeDuration(%q) err=%v wantErr=%v", tc.in, err, tc.wantErr)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("ParseAgeDuration(%q)=%v want %v", tc.in, got, tc.want)
		}
	}
}

func TestLoadConfigNewFields(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	cfgDir := filepath.Join(tmp, ".config", "omatube")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `[playback]
autoplay = false
single_instance = false
hide_player = true
playlist_prompt = "playlist"
history_max_size = "2MB"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	if cfg.Playback.Autoplay != false || cfg.Playback.SingleInstance != false || cfg.Playback.HidePlayer != true {
		t.Fatalf("unexpected bool defaults: %+v", cfg.Playback)
	}
	if cfg.Playback.PlaylistPrompt != "playlist" || cfg.Playback.HistoryMaxSize != "2MB" {
		t.Fatalf("unexpected string fields: %+v", cfg.Playback)
	}

	// Invalid playlist_prompt falls back to "ask".
	content2 := "[playback]\nplaylist_prompt = \"bogus\"\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(content2), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg2 := LoadConfig()
	if cfg2.Playback.PlaylistPrompt != "ask" {
		t.Fatalf("expected fallback 'ask', got %q", cfg2.Playback.PlaylistPrompt)
	}
}

func TestSetPlaybackBoolPreservesComments(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	cfgDir := filepath.Join(tmp, ".config", "omatube")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := "# top comment\n[playback]\nautoplay = true  # auto advance\n\n[window]\nwidth = 1600\n"
	cfgFile := ConfigPath()
	if err := os.WriteFile(cfgFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := SetPlaybackBool("autoplay", false); err != nil {
		t.Fatalf("SetPlaybackBool(false) failed: %v", err)
	}
	gotText, _ := os.ReadFile(cfgFile)
	s := string(gotText)
	if !strings.Contains(s, "# top comment") || !strings.Contains(s, "# auto advance") || !strings.Contains(s, "width = 1600") {
		t.Fatalf("comments or unrelated section lost:\n%s", s)
	}
	cfg := LoadConfig()
	if cfg.Playback.Autoplay != false || cfg.Window.Width != 1600 {
		t.Fatalf("unexpected parsed config after SetPlaybackBool: %+v", cfg)
	}

	// Inserting a missing key inside [playback] preserves [window] after it.
	if err := SetPlaybackBool("notifications", false); err != nil {
		t.Fatalf("SetPlaybackBool(notifications) failed: %v", err)
	}
	cfg2 := LoadConfig()
	if cfg2.Playback.Notifications != false || cfg2.Window.Width != 1600 {
		t.Fatalf("unexpected parsed config after insert: %+v", cfg2)
	}
}

func TestSetPlaybackStringPreservesComments(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	cfgDir := filepath.Join(tmp, ".config", "omatube")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := "# top comment\n[playback]\naudio = \"default\"  # audio mode\n\n[window]\nwidth = 1600\n"
	cfgFile := ConfigPath()
	if err := os.WriteFile(cfgFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := SetPlaybackString("audio", "mono"); err != nil {
		t.Fatalf("SetPlaybackString(mono) failed: %v", err)
	}
	gotText, _ := os.ReadFile(cfgFile)
	s := string(gotText)
	if !strings.Contains(s, "# top comment") || !strings.Contains(s, "# audio mode") || !strings.Contains(s, `audio = "mono"`) {
		t.Fatalf("comments or value lost:\n%s", s)
	}
	cfg := LoadConfig()
	if cfg.Playback.Audio != "mono" || cfg.Window.Width != 1600 {
		t.Fatalf("unexpected parsed config after SetPlaybackString(mono): %+v", cfg)
	}

	if err := SetPlaybackString("audio", "stereo"); err != nil {
		t.Fatalf("SetPlaybackString(stereo) failed: %v", err)
	}
	cfg2 := LoadConfig()
	if cfg2.Playback.Audio != "stereo" {
		t.Fatalf("expected audio=stereo, got %q", cfg2.Playback.Audio)
	}
}
