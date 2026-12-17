package omatube

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ShareFile resolves a shared asset from the repo checkout (if running locally) or /usr/share/omatube.
func ShareFile(name string) string {
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		candidate := filepath.Join(filepath.Dir(filepath.Dir(exe)), "share", name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		if exe != "/usr/bin/omatube" {
			if cwd, err := os.Getwd(); err == nil {
				cwdCandidate := filepath.Join(cwd, "share", name)
				if _, err := os.Stat(cwdCandidate); err == nil {
					return cwdCandidate
				}
			}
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
func BackupFile(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	bak := fmt.Sprintf("%s.bak.%d", path, time.Now().Unix())
	src, err := os.Open(path)
	if err != nil {
		return
	}
	defer src.Close()
	dst, err := os.OpenFile(bak, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return
	}
	defer dst.Close()
	_, _ = io.Copy(dst, src)
}

// UpsertBlock creates or updates a delimited configuration block in path.
func UpsertBlock(path string, begin string, end string, body string, backup bool) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	existing := ""
	existed := false
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
		existed = true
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
			BackupFile(path)
		}
		_ = os.WriteFile(path, []byte(updated), 0o644)
	}
}

// RemoveBlock strips a delimited configuration block from path if present.
func RemoveBlock(path string, begin string, end string, backup bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	existing := string(data)
	pattern := regexp.MustCompile(`(?s)\n*` + regexp.QuoteMeta(begin) + `\n.*?` + regexp.QuoteMeta(end) + `\n*`)
	loc := pattern.FindStringIndex(existing)
	if loc == nil {
		return
	}
	updated := existing[:loc[0]] + "\n" + existing[loc[1]:]
	updated = strings.Trim(updated, "\n")
	if updated != "" {
		updated += "\n"
	}
	if updated != existing {
		if backup {
			BackupFile(path)
		}
		_ = os.WriteFile(path, []byte(updated), 0o644)
	}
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

func syncSymlink(src string, dst string, backupExisting bool) {
	srcAbs, err := filepath.Abs(src)
	if err == nil {
		if resolved, rerr := filepath.EvalSymlinks(srcAbs); rerr == nil {
			srcAbs = resolved
		}
	} else {
		srcAbs = src
	}

	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	info, err := os.Lstat(dst)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if resolved, rerr := filepath.EvalSymlinks(dst); rerr == nil && resolved == srcAbs {
				return
			}
			_ = os.Remove(dst)
		} else {
			if backupExisting {
				BackupFile(dst)
			}
			_ = os.Remove(dst)
		}
	}
	_ = os.Symlink(srcAbs, dst)
}

func copyFile(src string, dst string) {
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(src); err == nil {
		mode = info.Mode().Perm()
	}
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	_ = os.WriteFile(dst, data, mode)
}

// CmdSetup installs user configuration, symlinks, mpv/yt-dlp/Hyprland blocks, and reloads Hyprland.
func CmdSetup(noReload bool) int {
	home := HomeDir()

	cfgDst := ConfigPath()
	if _, err := os.Stat(cfgDst); os.IsNotExist(err) {
		copyFile(ShareFile("config.toml"), cfgDst)
	}

	cfg := LoadConfig()

	syncSymlink(
		ShareFile("youtube-progress-sync.lua"),
		filepath.Join(home, ".config", "mpv", "scripts", "youtube-progress-sync.lua"),
		true,
	)

	srcIcon := ShareFile("omatube-symbolic.svg")
	if _, err := os.Stat(srcIcon); err == nil {
		syncSymlink(
			srcIcon,
			filepath.Join(home, ".local", "share", "icons", "hicolor", "scalable", "apps", "omatube-symbolic.svg"),
			true,
		)
	}

	UpsertBlock(
		filepath.Join(home, ".config", "mpv", "mpv.conf"),
		"# omatube: begin",
		"# omatube: end",
		"save-position-on-quit=yes\nhwdec=auto-safe\nwatch-later-options-append=audio-channels",
		false,
	)
	UpsertBlock(
		filepath.Join(home, ".config", "mpv", "input.conf"),
		"# omatube: begin",
		"# omatube: end",
		`Ctrl+m cycle-values audio-channels mono auto-safe; show-text "Audio channels: ${audio-channels}"`,
		false,
	)
	UpsertBlock(
		filepath.Join(home, ".config", "yt-dlp", "config"),
		"# omatube: begin",
		"# omatube: end",
		"--js-runtimes node",
		false,
	)
	UpsertBlock(
		filepath.Join(home, ".config", "hypr", "hyprland.lua"),
		"-- omatube: begin",
		"-- omatube: end",
		BuildHyprlandRule(cfg.Window),
		true,
	)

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
		UpsertBlock(
			bindingsPath,
			"-- omatube: begin",
			"-- omatube: end",
			strings.Join(bindLines, "\n"),
			true,
		)
	} else {
		RemoveBlock(bindingsPath, "-- omatube: begin", "-- omatube: end", true)
	}

	MaybeReloadHyprland(noReload)
	fmt.Println("omatube setup complete.")
	return 0
}

// CmdRemove removes user-config integrations while preserving config.toml and local state files.
func CmdRemove(noReload bool) int {
	home := HomeDir()

	dstLua := filepath.Join(home, ".config", "mpv", "scripts", "youtube-progress-sync.lua")
	if info, err := os.Lstat(dstLua); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(dstLua); err == nil && filepath.Base(resolved) == "youtube-progress-sync.lua" {
			_ = os.Remove(dstLua)
		}
	}

	dstIcon := filepath.Join(home, ".local", "share", "icons", "hicolor", "scalable", "apps", "omatube-symbolic.svg")
	if info, err := os.Lstat(dstIcon); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(dstIcon); err == nil && filepath.Base(resolved) == "omatube-symbolic.svg" {
			_ = os.Remove(dstIcon)
		}
	}

	RemoveBlock(filepath.Join(home, ".config", "mpv", "mpv.conf"), "# omatube: begin", "# omatube: end", false)
	RemoveBlock(filepath.Join(home, ".config", "mpv", "input.conf"), "# omatube: begin", "# omatube: end", false)
	RemoveBlock(filepath.Join(home, ".config", "yt-dlp", "config"), "# omatube: begin", "# omatube: end", false)
	RemoveBlock(filepath.Join(home, ".config", "hypr", "hyprland.lua"), "-- omatube: begin", "-- omatube: end", true)
	RemoveBlock(filepath.Join(home, ".config", "hypr", "bindings.lua"), "-- omatube: begin", "-- omatube: end", true)
	MaybeReloadHyprland(noReload)
	fmt.Println("omatube configuration removed.")
	fmt.Println(
		"Kept user config (~/.config/omatube/config.toml) and local state " +
			"(~/.local/state/mpv/omatube-history.json, ~/.local/state/mpv/last-youtube-url, " +
			"~/.local/state/mpv/watch_later/).",
	)
	return 0
}
