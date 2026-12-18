package omatube

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildHyprlandRuleAndLuaExecution(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Window.CascadeStep = 0
	plain := BuildHyprlandRule(cfg.Window)
	if !strings.Contains(plain, "center = true,") || strings.Contains(plain, "hl.on(") {
		t.Errorf("unexpected non-cascading rule:\n%s", plain)
	}

	tiled := BuildHyprlandRule(WindowConfig{
		Float:       false,
		Workspace:   "2",
		Silent:      false,
		CascadeStep: 32,
	})
	if !strings.Contains(tiled, "tile = true,") || strings.Contains(tiled, "hl.on(") {
		t.Errorf("unexpected tiled rule:\n%s", tiled)
	}

	luaBin, err := exec.LookPath("lua")
	if err != nil {
		luaBin, err = exec.LookPath("luajit")
	}
	if err != nil {
		t.Skip("lua/luajit not installed")
	}

	ruleLua := BuildHyprlandRule(DefaultConfig().Window)
	harness := "local handlers = {}\n" +
		"local moves = {}\n" +
		"local o_calls = 0\n" +
		"local initial_windows = {}\n" +
		"o = {\n" +
		"  window = function(cls, r)\n" +
		"    o_calls = o_calls + 1\n" +
		"    table.insert(moves, r.move)\n" +
		"  end\n" +
		"}\n" +
		"hl = {\n" +
		"  get_windows = function() return initial_windows end,\n" +
		"  on = function(ev, fn) handlers[ev] = fn end,\n" +
		"  window_rule = function(r) table.insert(moves, r.move) end,\n" +
		"}\n" +
		ruleLua + "\n" +
		`handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x1" })` + "\n" +
		`handlers["window.open"]({ class = "Alacritty", address = "0x99" })` + "\n" +
		`handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x2" })` + "\n" +
		`handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x3" })` + "\n" +
		`handlers["window.destroy"]({ address = "0x2" })` + "\n" +
		`handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x4" })` + "\n" +
		`handlers["window.destroy"]({ address = "0x1" })` + "\n" +
		`handlers["window.destroy"]({ address = "0x3" })` + "\n" +
		`handlers["window.destroy"]({ address = "0x4" })` + "\n" +
		`print("O_CALLS=" .. o_calls)` + "\n" +
		`for i, m in ipairs(moves) do print(i .. ":" .. m) end` + "\n"

	out, err := exec.Command(luaBin, "-e", harness).CombinedOutput()
	if err != nil {
		t.Fatalf("lua harness failed: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if lines[0] != "O_CALLS=1" {
		t.Fatalf("lines[0] = %q, want O_CALLS=1", lines[0])
	}
	expectedOffsets := []string{"0", "32", "64", "96", "32", "96", "0", "0", "0"}
	if len(lines)-1 != len(expectedOffsets) {
		t.Fatalf("got %d move lines, want %d:\n%s", len(lines)-1, len(expectedOffsets), out)
	}
	for i, off := range expectedOffsets {
		want := strings.Join([]string{
			strings.TrimSpace(lines[0]),
		}, "")
		_ = want
		wantLine := ""
		switch i {
		default:
			wantLine = string(rune('1'+i)) + ":(monitor_w-1280)/2+(" + off + ") (monitor_h-720)/2+(" + off + ")"
		}
		if lines[i+1] != wantLine {
			t.Errorf("line %d = %q, want %q", i+1, lines[i+1], wantLine)
		}
	}

	reloadHarness := "local last_move = nil\n" +
		"o = { window = function(_, r) last_move = r.move end }\n" +
		"hl = {\n" +
		`  get_windows = function() return { { class = "dk.allandehn.mpv-youtube", address = "0xa" }, { class = "dk.allandehn.mpv-youtube", address = "0xb" } } end,` + "\n" +
		"  on = function() end,\n" +
		"  window_rule = function(r) last_move = r.move end,\n" +
		"}\n" +
		ruleLua + "\nprint(last_move)\n"

	reloadOut, err := exec.Command(luaBin, "-e", reloadHarness).CombinedOutput()
	if err != nil {
		t.Fatalf("reload lua harness failed: %v\n%s", err, reloadOut)
	}
	if got := strings.TrimSpace(string(reloadOut)); got != "(monitor_w-1280)/2+(64) (monitor_h-720)/2+(64)" {
		t.Errorf("reload move = %q, want +64", got)
	}
}

func TestUpsertAndRemoveBlockIdempotent(t *testing.T) {
	tmp := t.TempDir()
	p := filepath.Join(tmp, "test.conf")
	if err := os.WriteFile(p, []byte("volume=80\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpsertBlock(p, "# omatube: begin", "# omatube: end", "line1=1\nline2=$2", false); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(p)
	if err := UpsertBlock(p, "# omatube: begin", "# omatube: end", "line1=1\nline2=$2", false); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(p)
	if string(first) != string(second) {
		t.Errorf("UpsertBlock not idempotent:\n%s\nvs\n%s", first, second)
	}
	if !strings.Contains(string(first), "line2=$2") {
		t.Errorf("$2 damaged in UpsertBlock: %s", first)
	}
	if err := RemoveBlock(p, "# omatube: begin", "# omatube: end", false); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	if string(after) != "volume=80\n" {
		t.Errorf("RemoveBlock left %q, want %q", after, "volume=80\n")
	}

	// Write failure (parent path is a regular file) returns error
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpsertBlock(filepath.Join(blocker, "mpv.conf"), "# b", "# e", "x", false); err == nil {
		t.Errorf("expected error when parent path is a file")
	}
	if err := copyFile(filepath.Join(tmp, "missing-src"), filepath.Join(tmp, "dst")); err == nil {
		t.Errorf("expected copyFile error on missing source")
	}
}

func TestCmdSetupFailsOnWriteError(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	if err := os.MkdirAll(filepath.Join(tmp, ".config"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Make ~/.config/mpv (and ~/.config/omatube if config.toml needs copying) fail on directory creation
	if err := os.WriteFile(filepath.Join(tmp, ".config", "mpv"), []byte("not a dir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(tmp, ".config", "omatube")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("[playback]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := CmdSetup(true); rc == 0 {
		t.Fatalf("CmdSetup returned 0 despite ~/.config/mpv being a file")
	}
}

func TestPluginSymlinkAndRemoval(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	src := filepath.Join(tmp, "repo-share", "omarchy-plugin", PluginID)
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte(`{"schemaVersion":1,"id":"allandehn.omatube"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := syncSymlink(src, PluginDir(), true); err != nil {
		t.Fatalf("syncSymlink plugin failed: %v", err)
	}
	info, err := os.Lstat(PluginDir())
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink at %s, err=%v", PluginDir(), err)
	}

	if err := runRemove(); err != nil {
		t.Fatalf("runRemove failed: %v", err)
	}
	if _, err := os.Lstat(PluginDir()); !os.IsNotExist(err) {
		t.Fatalf("expected plugin symlink removed, got err=%v", err)
	}

	// Broken symlink pointing to a missing allandehn.omatube target must also be removed.
	missingTarget := filepath.Join(tmp, "gone", PluginID)
	if err := os.Symlink(missingTarget, PluginDir()); err != nil {
		t.Fatal(err)
	}
	if err := runRemove(); err != nil {
		t.Fatalf("runRemove on broken symlink failed: %v", err)
	}
	if _, err := os.Lstat(PluginDir()); !os.IsNotExist(err) {
		t.Fatalf("expected broken plugin symlink removed, got err=%v", err)
	}

	// Real directory at PluginDir() must fail syncSymlink without leaving .bak.* files and survive runRemove untouched.
	keepFile := filepath.Join(PluginDir(), "user-file.txt")
	if err := os.MkdirAll(PluginDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keepFile, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncSymlink(src, PluginDir(), true); err == nil {
		t.Fatalf("expected syncSymlink to fail when dst is a real directory")
	}
	baks, _ := filepath.Glob(filepath.Join(filepath.Dir(PluginDir()), "*.bak.*"))
	if len(baks) != 0 {
		t.Fatalf("syncSymlink created unexpected backup files for directory: %v", baks)
	}
	if err := runRemove(); err != nil {
		t.Fatalf("runRemove with real plugin directory failed: %v", err)
	}
	if data, err := os.ReadFile(keepFile); err != nil || string(data) != "keep\n" {
		t.Fatalf("real plugin directory contents altered: data=%q err=%v", data, err)
	}
}

func TestMaybeSyncShellPluginRetriesUntilOK(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	countFile := filepath.Join(tmp, "enable-count")
	logFile := filepath.Join(tmp, "calls.log")
	stub := filepath.Join(binDir, "omarchy-shell")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> " + logFile + "\n" +
		"if [ \"$1\" = \"shell\" ] && [ \"$2\" = \"enablePlugin\" ]; then\n" +
		"  n=0\n" +
		"  [ -f " + countFile + " ] && n=$(cat " + countFile + ")\n" +
		"  n=$((n + 1))\n" +
		"  echo \"$n\" > " + countFile + "\n" +
		"  if [ \"$n\" -lt 3 ]; then echo unknown; else echo ok; fi\n" +
		"fi\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	maybeSyncShellPlugin(true, false)

	cntBytes, err := os.ReadFile(countFile)
	if err != nil || strings.TrimSpace(string(cntBytes)) != "3" {
		t.Fatalf("expected 3 enablePlugin attempts, got %q err=%v", strings.TrimSpace(string(cntBytes)), err)
	}
	logBytes, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logBytes), "shell rescanPlugins") {
		t.Fatalf("expected rescanPlugins before enablePlugin, got:\n%s", logBytes)
	}
}
