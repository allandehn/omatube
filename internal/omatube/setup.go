package omatube

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ShareFile resolves a shared asset next to the running binary or in /usr/share/omatube.
func ShareFile(name string) string {
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		candidate := filepath.Join(filepath.Dir(filepath.Dir(exe)), "share", name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return filepath.Join("/usr/share/omatube", name)
}

// OmatubeCommand returns "omatube" when installed at /usr/bin/omatube, otherwise the binary path.
func OmatubeCommand() string {
	exe, err := os.Executable()
	if err != nil {
		return "omatube"
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if exe == "/usr/bin/omatube" {
		return "omatube"
	}
	return exe
}

// BackupFile copies an existing file to <name>.bak.<unix_ts>.
func BackupFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	bak := fmt.Sprintf("%s.bak.%d", path, time.Now().Unix())
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(bak, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

// UpsertBlock creates or updates a delimited configuration block in path.
func UpsertBlock(path string, begin string, end string, body string, backup bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	existing := ""
	existed := false
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
		existed = true
	} else if !os.IsNotExist(err) {
		return err
	}
	block := fmt.Sprintf("%s\n%s\n%s\n", begin, strings.TrimRight(body, " \t\r\n"), end)
	pattern := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(begin) + `\n.*?` + regexp.QuoteMeta(end) + `\n?`)

	var updated string
	if loc := pattern.FindStringIndex(existing); loc != nil {
		updated = existing[:loc[0]] + block + existing[loc[1]:]
	} else {
		prefix := existing
		if prefix != "" && !strings.HasSuffix(prefix, "\n") {
			prefix += "\n"
		}
		if prefix != "" && !strings.HasSuffix(prefix, "\n\n") {
			prefix += "\n"
		}
		updated = prefix + block
	}

	if updated != existing {
		if backup && existed {
			if err := BackupFile(path); err != nil {
				return err
			}
		}
		if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// RemoveBlock strips a delimited configuration block from path if present.
func RemoveBlock(path string, begin string, end string, backup bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	existing := string(data)
	pattern := regexp.MustCompile(`(?s)\n*` + regexp.QuoteMeta(begin) + `\n.*?` + regexp.QuoteMeta(end) + `\n*`)
	loc := pattern.FindStringIndex(existing)
	if loc == nil {
		return nil
	}
	updated := existing[:loc[0]] + "\n" + existing[loc[1]:]
	updated = strings.Trim(updated, "\n")
	if updated != "" {
		updated += "\n"
	}
	if updated != existing {
		if backup {
			if err := BackupFile(path); err != nil {
				return err
			}
		}
		if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// MaybeReloadHyprland triggers `hyprctl reload` when inside a live Hyprland session unless noReload is true.
func MaybeReloadHyprland(noReload bool) {
	if noReload {
		return
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		if _, err := exec.LookPath("hyprctl"); err == nil {
			_ = exec.Command("hyprctl", "reload").Run()
		}
	}
}

func maybeSyncShellPlugin(enable bool, noReload bool) {
	if noReload {
		return
	}
	if _, err := exec.LookPath("omarchy-shell"); err != nil {
		return
	}
	runShell := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "omarchy-shell", args...).Output()
		return strings.TrimSpace(string(out)), err
	}
	if enable {
		_, _ = runShell("shell", "rescanPlugins")
		deadline := time.Now().Add(3 * time.Second)
		for {
			out, err := runShell("shell", "enablePlugin", PluginID, "{}")
			if err != nil || out != "unknown" || !time.Now().Before(deadline) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	} else {
		_, _ = runShell("shell", "disablePlugin", PluginID)
		_, _ = runShell("shell", "rescanPlugins")
	}
}

// BuildHyprlandRule generates the omatube Hyprland Lua window rule (with optional cascade slots).
func BuildHyprlandRule(win WindowConfig) string {
	escapedClass := strings.ReplaceAll(AppID, ".", `\\.`)
	ws := strings.TrimSpace(win.Workspace)
	silent := win.Silent
	isFloat := win.Float
	width := win.Width
	if width == 0 {
		width = 1280
	}
	height := win.Height
	if height == 0 {
		height = 720
	}
	keepAspect := win.KeepAspectRatio
	cascadeStep := win.CascadeStep

	var commonLines []string
	if ws != "" && !strings.EqualFold(ws, "current") {
		wsVal := ws
		if silent && !strings.HasSuffix(ws, " silent") {
			wsVal = ws + " silent"
		}
		commonLines = append(commonLines, fmt.Sprintf(`workspace = "%s",`, wsVal))
	}
	if silent {
		commonLines = append(commonLines, "no_initial_focus = true,")
	}

	if !isFloat || cascadeStep <= 0 {
		lines := []string{fmt.Sprintf(`o.window("^%s$", {`, escapedClass)}
		for _, line := range commonLines {
			lines = append(lines, "  "+line)
		}
		if isFloat {
			lines = append(lines, "  float = true,", "  center = true,", fmt.Sprintf("  size = { %d, %d },", width, height))
			if keepAspect {
				lines = append(lines, "  keep_aspect_ratio = true,")
			}
		} else {
			lines = append(lines, "  tile = true,")
		}
		lines = append(lines, "})")
		return strings.Join(lines, "\n")
	}

	ruleBody := []string{`      name = "omatube-window",`}
	for _, line := range commonLines {
		ruleBody = append(ruleBody, "      "+line)
	}
	ruleBody = append(ruleBody,
		"      float = true,",
		fmt.Sprintf("      size = { %d, %d },", width, height),
		fmt.Sprintf(`      move = string.format("(monitor_w-%d)/2+(%%d) (monitor_h-%d)/2+(%%d)", off, off),`, width, height),
	)
	if keepAspect {
		ruleBody = append(ruleBody, "      keep_aspect_ratio = true,")
	}
	ruleFields := strings.Join(ruleBody, "\n")

	return "do\n" +
		fmt.Sprintf("  local app_class = %q\n", AppID) +
		fmt.Sprintf("  local step = %d\n", cascadeStep) +
		"  local max_slots = 5\n" +
		"  local slots = {}\n" +
		"  local next_slot = 0\n\n" +
		"  local function pick_slot()\n" +
		"    local used = {}\n" +
		"    local count = 0\n" +
		"    for _, s in pairs(slots) do\n" +
		"      used[s] = true\n" +
		"      count = count + 1\n" +
		"    end\n" +
		"    for s = 0, max_slots - 1 do\n" +
		"      if not used[s] then\n" +
		"        return s\n" +
		"      end\n" +
		"    end\n" +
		"    return count % max_slots\n" +
		"  end\n\n" +
		"  local function rule_for(slot, with_match)\n" +
		"    local off = slot * step\n" +
		"    local r = {\n" +
		ruleFields + "\n" +
		"    }\n" +
		"    if with_match then\n" +
		fmt.Sprintf("      r.match = { class = \"^%s$\" }\n", escapedClass) +
		"    end\n" +
		"    return r\n" +
		"  end\n\n" +
		"  for _, w in ipairs(hl.get_windows()) do\n" +
		"    if w.class == app_class and w.address then\n" +
		"      slots[w.address] = pick_slot()\n" +
		"    end\n" +
		"  end\n" +
		"  next_slot = pick_slot()\n" +
		fmt.Sprintf("  o.window(\"^%s$\", rule_for(next_slot, false))\n\n", escapedClass) +
		"  hl.on(\"window.open\", function(w)\n" +
		"    if w and w.class == app_class and w.address then\n" +
		"      slots[w.address] = next_slot\n" +
		"      next_slot = pick_slot()\n" +
		"      hl.window_rule(rule_for(next_slot, true))\n" +
		"    end\n" +
		"  end)\n\n" +
		"  hl.on(\"window.destroy\", function(w)\n" +
		"    if w and w.address and slots[w.address] ~= nil then\n" +
		"      slots[w.address] = nil\n" +
		"      next_slot = pick_slot()\n" +
		"      hl.window_rule(rule_for(next_slot, true))\n" +
		"    end\n" +
		"  end)\n" +
		"end"
}

func syncSymlink(src string, dst string, backupExisting bool) error {
	srcAbs, err := filepath.Abs(src)
	if err == nil {
		if resolved, rerr := filepath.EvalSymlinks(srcAbs); rerr == nil {
			srcAbs = resolved
		}
	} else {
		srcAbs = src
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	info, err := os.Lstat(dst)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if resolved, rerr := filepath.EvalSymlinks(dst); rerr == nil && resolved == srcAbs {
				return nil
			}
			if err := os.Remove(dst); err != nil {
				return err
			}
		} else if info.IsDir() {
			return fmt.Errorf("%s already exists as a directory", dst)
		} else {
			if backupExisting {
				if err := BackupFile(dst); err != nil {
					return err
				}
			}
			if err := os.Remove(dst); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Symlink(srcAbs, dst)
}

func copyFile(src string, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(src); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, mode)
}

func runSetup() error {
	home := HomeDir()

	cfgDst := ConfigPath()
	if _, err := os.Stat(cfgDst); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if err := copyFile(ShareFile("config.toml"), cfgDst); err != nil {
			return err
		}
	}

	cfg := LoadConfig()

	if err := syncSymlink(
		ShareFile("youtube-progress-sync.lua"),
		filepath.Join(home, ".config", "mpv", "scripts", "youtube-progress-sync.lua"),
		true,
	); err != nil {
		return err
	}

	srcIcon := ShareFile("omatube-symbolic.svg")
	if _, err := os.Stat(srcIcon); err == nil {
		if err := syncSymlink(
			srcIcon,
			filepath.Join(home, ".local", "share", "icons", "hicolor", "scalable", "apps", "omatube-symbolic.svg"),
			true,
		); err != nil {
			return err
		}
	}

	srcPlugin := ShareFile(filepath.Join("omarchy-plugin", PluginID))
	if info, err := os.Stat(srcPlugin); err == nil && info.IsDir() {
		dstPlugin := PluginDir()
		if dstInfo, lerr := os.Lstat(dstPlugin); lerr == nil && dstInfo.Mode()&os.ModeSymlink == 0 && dstInfo.IsDir() {
			fmt.Fprintf(os.Stderr, "omatube: warning: %s already exists as a directory; leaving it untouched\n", dstPlugin)
		} else if err := syncSymlink(srcPlugin, dstPlugin, true); err != nil {
			return err
		}
	}

	blocks := []struct {
		rel    string
		begin  string
		end    string
		body   string
		backup bool
	}{
		{
			rel:   filepath.Join(".config", "mpv", "mpv.conf"),
			begin: "# omatube: begin",
			end:   "# omatube: end",
			body:  "save-position-on-quit=yes\nhwdec=auto-safe\nwatch-later-options-append=audio-channels",
		},
		{
			rel:   filepath.Join(".config", "mpv", "input.conf"),
			begin: "# omatube: begin",
			end:   "# omatube: end",
			body:  `Ctrl+m cycle-values audio-channels mono auto-safe; show-text "Audio channels: ${audio-channels}"`,
		},
		{
			rel:   filepath.Join(".config", "yt-dlp", "config"),
			begin: "# omatube: begin",
			end:   "# omatube: end",
			body:  "--js-runtimes node",
		},
		{
			rel:    filepath.Join(".config", "hypr", "hyprland.lua"),
			begin:  "-- omatube: begin",
			end:    "-- omatube: end",
			body:   BuildHyprlandRule(cfg.Window),
			backup: true,
		},
	}
	for _, b := range blocks {
		if err := UpsertBlock(filepath.Join(home, b.rel), b.begin, b.end, b.body, b.backup); err != nil {
			return err
		}
	}

	cmd := OmatubeCommand()
	var bindLines []string
	launchBind := strings.TrimSpace(cfg.Bindings.Launch)
	resumeBind := strings.TrimSpace(cfg.Bindings.Resume)
	if launchBind != "" {
		bindLines = append(bindLines, fmt.Sprintf(`o.rebind(%q, "Play clipboard URL in mpv", %q)`, launchBind, cmd))
	}
	if resumeBind != "" {
		bindLines = append(bindLines, fmt.Sprintf(`o.rebind(%q, "Resume or browse Omatube history", %q)`, resumeBind, cmd+" --resume-last"))
	}

	bindingsPath := filepath.Join(home, ".config", "hypr", "bindings.lua")
	if len(bindLines) > 0 {
		if err := UpsertBlock(
			bindingsPath,
			"-- omatube: begin",
			"-- omatube: end",
			strings.Join(bindLines, "\n"),
			true,
		); err != nil {
			return err
		}
	} else {
		if err := RemoveBlock(bindingsPath, "-- omatube: begin", "-- omatube: end", true); err != nil {
			return err
		}
	}
	return nil
}

// CmdSetup installs user configuration, symlinks, mpv/yt-dlp/Hyprland blocks, and reloads Hyprland.
func CmdSetup(noReload bool) int {
	if err := runSetup(); err != nil {
		fmt.Fprintf(os.Stderr, "omatube: setup failed: %v\n", err)
		return 1
	}
	MaybeReloadHyprland(noReload)
	maybeSyncShellPlugin(true, noReload)
	fmt.Println("omatube setup complete.")
	return 0
}

func runRemove() error {
	home := HomeDir()

	dstLua := filepath.Join(home, ".config", "mpv", "scripts", "youtube-progress-sync.lua")
	if info, err := os.Lstat(dstLua); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(dstLua); err == nil && filepath.Base(resolved) == "youtube-progress-sync.lua" {
			if err := os.Remove(dstLua); err != nil {
				return err
			}
		}
	}

	dstIcon := filepath.Join(home, ".local", "share", "icons", "hicolor", "scalable", "apps", "omatube-symbolic.svg")
	if info, err := os.Lstat(dstIcon); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(dstIcon); err == nil && filepath.Base(resolved) == "omatube-symbolic.svg" {
			if err := os.Remove(dstIcon); err != nil {
				return err
			}
		}
	}

	dstPlugin := PluginDir()
	if info, err := os.Lstat(dstPlugin); err == nil && info.Mode()&os.ModeSymlink != 0 {
		shouldRemove := false
		if resolved, rerr := filepath.EvalSymlinks(dstPlugin); rerr == nil {
			shouldRemove = filepath.Base(resolved) == PluginID
		} else if target, rerr := os.Readlink(dstPlugin); rerr == nil {
			shouldRemove = filepath.Base(filepath.Clean(target)) == PluginID
		}
		if shouldRemove {
			if err := os.Remove(dstPlugin); err != nil {
				return err
			}
		}
	}

	removals := []struct {
		rel    string
		begin  string
		end    string
		backup bool
	}{
		{filepath.Join(".config", "mpv", "mpv.conf"), "# omatube: begin", "# omatube: end", false},
		{filepath.Join(".config", "mpv", "input.conf"), "# omatube: begin", "# omatube: end", false},
		{filepath.Join(".config", "yt-dlp", "config"), "# omatube: begin", "# omatube: end", false},
		{filepath.Join(".config", "hypr", "hyprland.lua"), "-- omatube: begin", "-- omatube: end", true},
		{filepath.Join(".config", "hypr", "bindings.lua"), "-- omatube: begin", "-- omatube: end", true},
	}
	for _, r := range removals {
		if err := RemoveBlock(filepath.Join(home, r.rel), r.begin, r.end, r.backup); err != nil {
			return err
		}
	}
	return nil
}

// CmdRemove removes user-config integrations while preserving config.toml and local state files.
func CmdRemove(noReload bool) int {
	if err := runRemove(); err != nil {
		fmt.Fprintf(os.Stderr, "omatube: remove failed: %v\n", err)
		return 1
	}
	MaybeReloadHyprland(noReload)
	maybeSyncShellPlugin(false, noReload)
	fmt.Println("omatube configuration removed.")
	fmt.Println(
		"Kept user config (~/.config/omatube/config.toml) and local state " +
			"(~/.local/state/mpv/omatube-history.json, ~/.local/state/mpv/omatube-queue.json, " +
			"~/.local/state/mpv/last-youtube-url, ~/.local/state/mpv/watch_later/).",
	)
	return 0
}
