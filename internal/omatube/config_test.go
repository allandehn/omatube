package omatube

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigDefaultsCustomAndBounds(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	// Missing config -> defaults
	cfg := LoadConfig()
	if cfg.Playback.HistoryLimit != 50 || cfg.Window.CascadeStep != 32 || cfg.Window.Width != 1280 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	cfgFile := ConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgFile), 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `# header comment
[playback]
audio = "mono" # inline comment
notifications = false
x_cookies = true
history_limit = 0 # disabled

[window]
workspace = "3"
silent = false
width = -10 # below min_val -> keeps default
height = 900
cascade_step = 0 # zero allowed
`
	if err := os.WriteFile(cfgFile, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg = LoadConfig()
	if cfg.Playback.Audio != "mono" || cfg.Playback.Notifications != false || cfg.Playback.XCookies != true || cfg.Playback.HistoryLimit != 0 {
		t.Errorf("unexpected playback config: %+v", cfg.Playback)
	}
	if cfg.Window.Workspace != "3" || cfg.Window.Silent != false || cfg.Window.Width != 1280 || cfg.Window.Height != 900 || cfg.Window.CascadeStep != 0 {
		t.Errorf("unexpected window config: %+v", cfg.Window)
	}

	// Corrupt TOML falls back safely to defaults
	if err := os.WriteFile(cfgFile, []byte("[broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg = LoadConfig()
	if cfg.Window.CascadeStep != 32 || cfg.Window.Height != 720 {
		t.Errorf("corrupt config should fall back to defaults, got %+v", cfg.Window)
	}

	// Duplicate key is rejected with warning and falls back to defaults
	if err := os.WriteFile(cfgFile, []byte("[playback]\nhistory_limit = 10\nhistory_limit = 20\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg = LoadConfig()
	if cfg.Playback.HistoryLimit != 50 {
		t.Errorf("duplicate key should fall back to default 50, got %d", cfg.Playback.HistoryLimit)
	}

	// Hex/octal/binary TOML integer literals work cleanly
	if err := os.WriteFile(cfgFile, []byte("[window]\ncascade_step = 0x10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg = LoadConfig()
	if cfg.Window.CascadeStep != 16 {
		t.Errorf("hex cascade_step = %d, want 16", cfg.Window.CascadeStep)
	}
}
