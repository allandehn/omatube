package omatube

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNotifyHelperAndStaleHeroCleanup(t *testing.T) {
	tmp := t.TempDir()
	stubBin := filepath.Join(tmp, "stub-bin")
	if err := os.MkdirAll(stubBin, 0o755); err != nil {
		t.Fatal(err)
	}
	recordFile := filepath.Join(tmp, "notify-calls.jsonl")
	stub := filepath.Join(stubBin, "omarchy-notification-send")
	script := "#!/usr/bin/python3\n" +
		"import json, pathlib, sys\n" +
		"p = pathlib.Path(" + `"` + recordFile + `"` + ")\n" +
		"with p.open('a', encoding='utf-8') as f:\n" +
		"    f.write(json.dumps(sys.argv[1:]) + '\\n')\n" +
		"if '-p' in sys.argv[1:]:\n" +
		"    print('42')\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stubBin+":"+os.Getenv("PATH"))

	nid := Notify("Omatube", "Loading video…", "low", true, "", true, nil)
	if nid != "42" {
		t.Fatalf("Notify nid = %q, want 42", nid)
	}
	data, err := os.ReadFile(recordFile)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"--app-name", "omatube", "-i", "omatube-symbolic", "-u", "low", "--transient", "-p", "Omatube", "Loading video…"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("notify args = %v, want %v", got, want)
	}

	// Stale hero icon cleanup
	stale := filepath.Join(tmp, "hero-old.svg")
	fresh := filepath.Join(tmp, "hero-new.svg")
	_ = os.WriteFile(stale, []byte("<svg/>"), 0o644)
	_ = os.WriteFile(fresh, []byte("<svg/>"), 0o644)
	oldTS := time.Now().Add(-120 * time.Second)
	_ = os.Chtimes(stale, oldTS, oldTS)
	CleanupStaleHeroIcons(tmp, 60*time.Second)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale hero icon was not removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh hero icon was removed unexpectedly")
	}
}

func TestPauseRunningInstancesWithMpv(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed")
	}
	luaPath, err := filepath.Abs(filepath.Join("..", "..", "share", "youtube-progress-sync.lua"))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	sockDir := filepath.Join(tmp, "mpv-youtube")
	if err := os.MkdirAll(sockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(sockDir, "test.sock")
	stalePath := filepath.Join(sockDir, "stale.sock")

	l, err := net.Listen("unix", stalePath)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()

	cmd := exec.Command(
		"mpv",
		"--vo=null",
		"--ao=null",
		"--no-terminal",
		"--script="+luaPath,
		"--input-ipc-server="+sockPath,
		"av://lavfi:color=c=black:s=16x16:d=30",
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}()

	appeared := false
	for range 30 {
		if _, err := os.Stat(sockPath); err == nil {
			appeared = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !appeared {
		t.Fatal("mpv IPC socket did not appear")
	}

	getPause := func() bool {
		conn, err := net.DialTimeout("unix", sockPath, time.Second)
		if err != nil {
			t.Fatalf("dial mpv socket: %v", err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		_, _ = conn.Write([]byte(`{"command": ["get_property", "pause"]}` + "\n"))
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("read pause reply: %v", err)
		}
		var reply struct {
			Data bool `json:"data"`
		}
		firstLine := strings.SplitN(string(buf[:n]), "\n", 2)[0]
		if err := json.Unmarshal([]byte(firstLine), &reply); err != nil {
			t.Fatalf("parse reply %q: %v", firstLine, err)
		}
		return reply.Data
	}

	if getPause() {
		t.Fatal("expected mpv to start unpaused")
	}

	t.Setenv("XDG_RUNTIME_DIR", tmp)
	if paused := PauseRunningInstances(); paused != 1 {
		t.Fatalf("PauseRunningInstances() = %d, want 1", paused)
	}

	isPaused := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if getPause() {
			isPaused = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !isPaused {
		t.Fatal("mpv did not enter paused state within 2s")
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatal("stale socket was not cleaned up")
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	cmd.Process = nil
	if strings.Contains(stderr.String(), "youtube-progress-sync") {
		t.Errorf("unexpected script error in mpv stderr:\n%s", stderr.String())
	}
}

func TestBrowserDetectionCookiesClientAndShellQuote(t *testing.T) {
	if got := MapDesktopToBrowser("google-chrome.desktop"); got != "chrome" {
		t.Errorf("google-chrome.desktop -> %q", got)
	}
	if got := MapDesktopToBrowser("omarchy-browser.desktop"); got != "" {
		t.Errorf("omarchy-browser.desktop -> %q, want empty", got)
	}
	if got := ShellQuote("hello world"); got != "'hello world'" {
		t.Errorf("ShellQuote space = %q", got)
	}
	if got := ShellQuote("a'b"); got != `'a'"'"'b'` {
		t.Errorf("ShellQuote apostrophe = %q", got)
	}

	pb := DefaultConfig().Playback
	pb.Browser = "firefox"
	if got := CookiesFromBrowserSpec(pb, "use_cookies"); got != "firefox" {
		t.Errorf("firefox cookies = %q, want firefox", got)
	}
	if got := CookiesFromBrowserSpec(pb, "x_cookies"); got != "" {
		t.Errorf("default x_cookies = %q, want empty", got)
	}
	pb.XCookies = true
	pb.Browser = "chrome"
	if got := CookiesFromBrowserSpec(pb, "x_cookies"); got != "chrome+gnomekeyring" {
		t.Errorf("chrome x_cookies = %q", got)
	}
	pb.PlayerClient = "visionos, tv_simply"
	if got := YouTubePlayerClient(nil, pb); got != "visionos,tv_simply" {
		t.Errorf("YouTubePlayerClient = %q", got)
	}
	def := "default"
	if got := YouTubePlayerClient(&def, pb); got != "" {
		t.Errorf("YouTubePlayerClient(default) = %q, want empty", got)
	}
}
