package omatube

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// PrintHelp prints CLI usage information.
func PrintHelp() {
	fmt.Print(
		fmt.Sprintf("omatube %s - Scratchpad YouTube & X mpv launcher\n\n", Version) +
			"Usage:\n" +
			"  omatube [--mono|--stereo] [--player-client CLIENT] [--dry-run] [URL]\n" +
			"                                                     Play clipboard URL in mpv\n" +
			"  omatube --resume-last [--mono|--stereo] [--player-client CLIENT] [--dry-run]\n" +
			"                                                     Resume last video, or pick from history if multiple exist\n" +
			"  omatube --history [--print] [--mono|--stereo] [--player-client CLIENT] [--dry-run]\n" +
			"                                                     Always open playback history picker (or --print list)\n" +
			"  omatube --history-remove [--dry-run]               Remove entries from history (keeps saved progress)\n" +
			"  omatube --history-clear [--dry-run]                Clear all history entries (keeps saved progress)\n" +
			"  omatube setup [--no-reload]                        Configure mpv, yt-dlp, Hyprland, and config.toml\n" +
			"  omatube remove [--no-reload]                       Remove omatube user configuration\n" +
			"  omatube --version                                  Show version\n" +
			"  omatube --help                                     Show this help\n\n" +
			"Config:\n" +
			"  ~/.config/omatube/config.toml                      Preferences (playback, window, bindings)\n",
	)
}

func containsFlag(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

func hasWhitespace(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// Main is the CLI entry point for omatube.
func Main(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-V":
			fmt.Printf("omatube %s\n", Version)
			return 0
		case "--help", "-h":
			PrintHelp()
			return 0
		case "setup":
			return CmdSetup(containsFlag(args[1:], "--no-reload"))
		case "remove":
			return CmdRemove(containsFlag(args[1:], "--no-reload"))
		}
	}

	dryRun := false
	resumeLast := false
	showHistory := false
	removeHistory := false
	clearHistoryFlag := false
	printHistory := false
	cliAudio := ""
	var cliPlayerClient *string
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--dry-run":
			dryRun = true
		case arg == "--resume-last":
			resumeLast = true
		case arg == "--history":
			showHistory = true
		case arg == "--history-remove":
			removeHistory = true
		case arg == "--history-clear":
			clearHistoryFlag = true
		case arg == "--print":
			printHistory = true
		case arg == "--mono":
			cliAudio = "mono"
		case arg == "--stereo":
			cliAudio = "stereo"
		case arg == "--player-client":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "omatube: --player-client requires a value")
				return 2
			}
			i++
			val := args[i]
			cliPlayerClient = &val
		case strings.HasPrefix(arg, "--player-client="):
			val := strings.SplitN(arg, "=", 2)[1]
			cliPlayerClient = &val
		default:
			positional = append(positional, arg)
		}
	}

	cfg := LoadConfig()
	playback := cfg.Playback
	historyLimit := playback.HistoryLimit
	notificationsEnabled := playback.Notifications
	explicitStart := false
	loadingMessage := "Loading video…"

	if clearHistoryFlag {
		count, files := ClearHistory(dryRun)
		if len(files) == 0 {
			if dryRun {
				fmt.Println("DRY RUN: No playback history to clear")
			} else {
				fmt.Println("No playback history to clear.")
			}
			return 0
		}
		noun := "items"
		if count == 1 {
			noun = "item"
		}
		if dryRun {
			if count > 0 {
				fmt.Printf("DRY RUN: would clear %d %s from history (keeping watch_later progress):\n", count, noun)
			} else {
				fmt.Println("DRY RUN: would remove playback history files (keeping watch_later progress):")
			}
			for _, fpath := range files {
				fmt.Printf("  %s\n", fpath)
			}
			return 0
		}
		var msg string
		if count > 0 {
			msg = fmt.Sprintf("Cleared %d %s from history (watch_later progress kept)", count, noun)
		} else {
			msg = "Cleared playback history files (watch_later progress kept)"
		}
		fmt.Println(msg)
		if notificationsEnabled {
			Notify("Omatube", msg, "low", true, "", false, nil)
		}
		return 0
	}

	if removeHistory {
		entries := LoadHistory(&historyLimit, historyLimit > 0)
		if len(entries) == 0 {
			msg := "No playback history found"
			toast := "No playback history yet"
			if historyLimit == 0 {
				msg = "Playback history is disabled (history_limit = 0)"
				toast = "Playback history is disabled"
			}
			if dryRun {
				fmt.Printf("IGNORED: %s\n", msg)
			} else {
				Notify("Omatube", toast, "low", true, "", false, nil)
			}
			return 0
		}
		toRemove := PickHistoryRemovals(entries, nil)
		return ApplyHistoryRemovals(entries, toRemove, dryRun, notificationsEnabled)
	}

	var canonicalURL string
	var startSec *float64

	if showHistory || resumeLast {
		entries := LoadHistory(&historyLimit, historyLimit > 0 || resumeLast)
		if len(entries) == 0 {
			var dryMsg, toastMsg string
			switch {
			case showHistory && historyLimit == 0:
				dryMsg = "IGNORED: Playback history is disabled (history_limit = 0)"
				toastMsg = "Playback history is disabled"
			case showHistory:
				dryMsg = "IGNORED: No playback history found"
				toastMsg = "No playback history yet"
			default:
				dryMsg = "IGNORED: No last played YouTube or X video found"
				toastMsg = "No last played YouTube or X video found"
			}
			if dryRun || printHistory {
				fmt.Println(dryMsg)
			} else {
				Notify("Omatube", toastMsg, "low", true, "", false, nil)
			}
			return 0
		}

		if showHistory && printHistory {
			for _, r := range BuildHistoryMenuRows(entries, nil) {
				fmt.Printf("%s  %s — %s\n", r.Glyph, r.Label, r.Subtext)
			}
			return 0
		}

		var chosen *HistoryEntry
		if !showHistory && len(entries) == 1 {
			if !dryRun && WindowIsRunning() {
				Notify("Omatube", "Already open on Scratchpad (Super+S)", "low", true, "", false, nil)
				return 0
			}
			e := entries[0]
			chosen = &e
			loadingMessage = "Resuming last video…"
		} else {
			picked := PickHistoryEntry(entries, nil, true)
			if picked.RemoveAction {
				toRemove := PickHistoryRemovals(entries, nil)
				return ApplyHistoryRemovals(entries, toRemove, dryRun, notificationsEnabled)
			}
			if picked.Entry == nil {
				return 0
			}
			chosen = picked.Entry
			loadingMessage = "Loading video…"
		}

		var valid bool
		canonicalURL, valid = ValidateHistoryURL(chosen.URL)
		if !valid {
			if dryRun {
				fmt.Println("IGNORED: History entry does not contain a valid YouTube or X URL")
			} else {
				Notify("Omatube", "History entry does not contain a valid YouTube or X URL", "low", true, "", false, nil)
			}
			return 0
		}

		if chosen.HasWatchLater {
			startSec = nil
			if loadingMessage == "Loading video…" {
				loadingMessage = "Resuming video…"
			}
		} else if !chosen.Finished && chosen.Pos >= 5.0 {
			posCopy := chosen.Pos
			startSec = &posCopy
			if loadingMessage == "Loading video…" {
				loadingMessage = "Resuming video…"
			}
		} else {
			startSec = nil
		}

		if !dryRun {
			if playback.PauseExisting {
				PauseRunningInstances()
			}
			if IsResumableURL(canonicalURL) {
				SaveLastYouTubeURL(canonicalURL)
			}
		}
	} else {
		raw := ""
		if len(positional) > 0 {
			raw = positional[0]
		} else {
			raw = ReadClipboard()
		}
		u := strings.TrimSpace(raw)
		if strings.HasPrefix(u, "<") && strings.HasSuffix(u, ">") && len(u) >= 2 {
			u = strings.TrimSpace(u[1 : len(u)-1])
		}

		if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || hasWhitespace(u) {
			if dryRun {
				fmt.Println("IGNORED: Clipboard does not contain a URL")
			} else {
				Notify("mpv clipboard", "Clipboard does not contain a URL", "low", true, "", false, nil)
			}
			return 0
		}

		canonicalURL, startSec = NormalizeURL(u)
		explicitStart = startSec != nil && *startSec > 0
		if !dryRun {
			if playback.PauseExisting {
				PauseRunningInstances()
			}
			if IsResumableURL(canonicalURL) {
				SaveLastYouTubeURL(canonicalURL)
			}
		}
	}

	sockDir := IPCDir()
	logFile := MpvLogPath()
	notifyID := ""
	if !dryRun {
		_ = os.MkdirAll(sockDir, 0o755)
		CleanupStaleHeroIcons(sockDir, 60*time.Second)
		_ = os.MkdirAll(filepath.Dir(logFile), 0o755)
		if notificationsEnabled {
			notifyID = Notify("Omatube", loadingMessage, "low", true, "", true, nil)
		}
	}
	ipcSock := filepath.Join(sockDir, fmt.Sprintf("mpv-%d.sock", os.Getpid()))

	resolvedBrowser := ResolveBrowser(playback.Browser)
	notifVal := "no"
	if notificationsEnabled {
		notifVal = "yes"
	}

	mpvCmd := []string{
		"mpv",
		"--wayland-app-id=" + AppID,
		"--input-ipc-server=" + ipcSock,
		"--force-window=immediate",
		"--log-file=" + logFile,
		"--script-opts-append=omatube-active=yes",
		"--script-opts-append=omatube-log_file=" + logFile,
		"--script-opts-append=omatube-notifications=" + notifVal,
		"--script-opts-append=omatube-workspace=" + cfg.Window.Workspace,
		"--script-opts-append=omatube-runtime_dir=" + sockDir,
		fmt.Sprintf("--script-opts-append=omatube-history_limit=%d", historyLimit),
	}
	if IsResumableURL(canonicalURL) && !strings.Contains(canonicalURL, ",") {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-history_url="+canonicalURL)
	}
	if resolvedBrowser != "" {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-browser="+resolvedBrowser)
	}
	if notifyID != "" {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-notify_id="+notifyID)
	}
	if explicitStart {
		mpvCmd = append(mpvCmd, "--script-opts-append=omatube-started_at=yes")
	}

	if IsYouTubeURL(canonicalURL) {
		if cookieSpec := CookiesFromBrowserSpec(playback, "use_cookies"); cookieSpec != "" {
			mpvCmd = append(mpvCmd, "--ytdl-raw-options-append=cookies-from-browser="+cookieSpec)
		}
		if playerClient := YouTubePlayerClient(cliPlayerClient, playback); playerClient != "" {
			mpvCmd = append(mpvCmd, "--ytdl-raw-options-append=extractor-args=youtube:player_client="+playerClient)
		}
	} else if IsXURL(canonicalURL) {
		if cookieSpec := CookiesFromBrowserSpec(playback, "x_cookies"); cookieSpec != "" {
			mpvCmd = append(mpvCmd, "--ytdl-raw-options-append=cookies-from-browser="+cookieSpec)
		}
	}

	if audioCh := ResolveAudioChannels(cliAudio, playback.Audio, canonicalURL); audioCh != "" {
		mpvCmd = append(mpvCmd, "--audio-channels="+audioCh)
	}
	if startSec != nil {
		mpvCmd = append(mpvCmd, "--start="+formatFloatCompact(*startSec))
	}
	mpvCmd = append(mpvCmd, canonicalURL)

	if dryRun {
		quoted := make([]string, len(mpvCmd))
		for i, a := range mpvCmd {
			quoted[i] = ShellQuote(a)
		}
		fmt.Println(strings.Join(quoted, " "))
		return 0
	}

	if uwsmPath, err := exec.LookPath("uwsm-app"); err == nil {
		execArgs := append([]string{"uwsm-app", "--"}, mpvCmd...)
		if err := syscall.Exec(uwsmPath, execArgs, os.Environ()); err != nil {
			fmt.Fprintf(os.Stderr, "omatube: exec uwsm-app: %v\n", err)
			return 1
		}
	}
	mpvPath, err := exec.LookPath("mpv")
	if err != nil {
		fmt.Fprintf(os.Stderr, "omatube: mpv not found: %v\n", err)
		return 127
	}
	if err := syscall.Exec(mpvPath, mpvCmd, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "omatube: exec mpv: %v\n", err)
		return 1
	}
	return 0
}
