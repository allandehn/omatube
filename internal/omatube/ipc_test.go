package omatube

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildMpvFileOptionsNoCookieLeak(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Playback.UseCookies = true
	cfg.Playback.XCookies = false
	cfg.Playback.Browser = "chromium"

	ytTarget := QueueTarget{URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"}
	ytOpts := BuildMpvFileOptions(ytTarget, cfg, "", nil, nil)
	if ytOpts["ytdl-raw-options"] == "" {
		t.Fatalf("expected YouTube ytdl-raw-options to include cookies")
	}

	xTarget := QueueTarget{URL: "https://x.com/user/status/123456"}
	xOpts := BuildMpvFileOptions(xTarget, cfg, "", nil, nil)
	if val, ok := xOpts["ytdl-raw-options"]; !ok || val != "" {
		t.Fatalf("expected explicit empty ytdl-raw-options for X when x_cookies=false, got (%q, %v)", val, ok)
	}
}

func TestSendIPCAndFindActiveSocket(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", tmp)
	sockDir := IPCDir()
	if err := os.MkdirAll(sockDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a dead socket file that should be cleaned up.
	deadSock := filepath.Join(sockDir, "dead.sock")
	if err := os.WriteFile(deadSock, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	liveSock := filepath.Join(sockDir, "live.sock")
	ln, err := net.Listen("unix", liveSock)
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	// Ensure foreignSock has a newer mtime so FindActiveSocket inspects it first and rejects it.
	time.Sleep(15 * time.Millisecond)
	foreignSock := filepath.Join(sockDir, "foreign.sock")
	foreignLn, err := net.Listen("unix", foreignSock)
	if err != nil {
		t.Fatalf("listen foreign failed: %v", err)
	}
	defer foreignLn.Close()

	foreignDone := make(chan struct{})
	go func() {
		defer close(foreignDone)
		for i := 0; i < 3; i++ {
			conn, err := foreignLn.Accept()
			if err != nil {
				return
			}
			sc := bufio.NewScanner(conn)
			if sc.Scan() {
				var req map[string]any
				_ = json.Unmarshal(sc.Bytes(), &req)
				var data any = "other-mpv-window"
				if cmd, ok := req["command"].([]any); ok && len(cmd) >= 2 && cmd[1] == "script-opts" {
					data = map[string]any{}
				}
				b, _ := json.Marshal(map[string]any{"data": data, "error": "success", "request_id": req["request_id"]})
				_, _ = conn.Write(append(b, '\n'))
			}
			_ = conn.Close()
		}
	}()

	var received [][]any
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 4; i++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			sc := bufio.NewScanner(conn)
			if sc.Scan() {
				var req map[string]any
				_ = json.Unmarshal(sc.Bytes(), &req)
				var data any = 1234
				if cmd, ok := req["command"].([]any); ok {
					received = append(received, cmd)
					if len(cmd) >= 2 && cmd[1] == "wayland-app-id" {
						data = AppID
					}
				}
				resp := map[string]any{
					"data":       data,
					"error":      "success",
					"request_id": req["request_id"],
				}
				b, _ := json.Marshal(resp)
				_, _ = conn.Write(append(b, '\n'))
			}
			_ = conn.Close()
		}
	}()

	found := FindActiveSocket()
	if found != liveSock {
		t.Fatalf("FindActiveSocket() = %q, want %q (foreign socket should be skipped)", found, liveSock)
	}
	<-foreignDone

	cfg := DefaultConfig()
	cfg.Playback.UseCookies = false
	target := QueueTarget{
		NodeID:       "pl_1",
		TrackID:      "t_1",
		URL:          "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		Title:        "Rick",
		PlaylistIdx:  1,
		PlaylistLen:  3,
		PlaylistName: "Hits",
	}
	if err := LoadIntoRunningMpv(liveSock, target, cfg, "", nil, nil); err != nil {
		t.Fatalf("LoadIntoRunningMpv failed: %v", err)
	}
	<-done

	if len(received) != 4 || received[2][0] != "script-message" || received[3][0] != "loadfile" {
		t.Fatalf("unexpected IPC commands: %+v", received)
	}
}

func TestTogglePauseAndSetAudioChannelsMpv(t *testing.T) {
	tmp := t.TempDir()
	sock := filepath.Join(tmp, "player.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var cmds [][]any
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2; i++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			sc := bufio.NewScanner(conn)
			if sc.Scan() {
				var req map[string]any
				_ = json.Unmarshal(sc.Bytes(), &req)
				if c, ok := req["command"].([]any); ok {
					cmds = append(cmds, c)
				}
				b, _ := json.Marshal(map[string]any{"data": nil, "error": "success", "request_id": req["request_id"]})
				_, _ = conn.Write(append(b, '\n'))
			}
			_ = conn.Close()
		}
	}()

	if err := TogglePauseMpv(sock); err != nil {
		t.Fatalf("TogglePauseMpv failed: %v", err)
	}
	if err := SetAudioChannelsMpv(sock, "mono"); err != nil {
		t.Fatalf("SetAudioChannelsMpv failed: %v", err)
	}
	if err := SetAudioChannelsMpv(sock, "invalid"); err == nil {
		t.Fatal("expected error for invalid audio mode")
	}
	<-done

	if len(cmds) != 2 || cmds[0][0] != "cycle" || cmds[0][1] != "pause" {
		t.Fatalf("unexpected pause IPC command: %+v", cmds)
	}
	if cmds[1][0] != "set_property" || cmds[1][1] != "audio-channels" || cmds[1][2] != "mono" {
		t.Fatalf("unexpected audio IPC command: %+v", cmds)
	}
}

func TestBuildMpvFileOptionsHidePlayerVid(t *testing.T) {
	cfg := DefaultConfig()
	target := QueueTarget{URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"}

	cfg.Playback.HidePlayer = true
	hiddenOpts := BuildMpvFileOptions(target, cfg, "", nil, nil)
	if hiddenOpts["vid"] != "no" {
		t.Fatalf("expected vid=no when HidePlayer=true, got %q", hiddenOpts["vid"])
	}

	cfg.Playback.HidePlayer = false
	shownOpts := BuildMpvFileOptions(target, cfg, "", nil, nil)
	if shownOpts["vid"] != "auto" {
		t.Fatalf("expected vid=auto when HidePlayer=false, got %q", shownOpts["vid"])
	}
}

func TestHideAndShowMpvWindowWithHeadlessMpv(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed")
	}
	tmp := t.TempDir()
	sock := filepath.Join(tmp, "mpv.sock")
	cmd := exec.Command(
		"mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
		"--idle=yes", "--force-window=immediate",
		"--wayland-app-id="+AppID,
		"--input-ipc-server="+sock,
		"av://lavfi:color=c=black:s=16x16:d=30",
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start mpv: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	var ready bool
	for i := 0; i < 60; i++ {
		if resp, err := SendIPCCommand(sock, "get_property", "vo-configured"); err == nil {
			if b, ok := resp["data"].(bool); ok && b {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("headless mpv did not configure vo in time")
	}

	if err := HideMpvWindow(sock); err != nil {
		t.Fatalf("HideMpvWindow failed: %v", err)
	}
	var hidOK bool
	for i := 0; i < 30; i++ {
		st := QueryMpvStatus(sock)
		if st["vid"] == false && st["vo-configured"] == false {
			hidOK = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !hidOK {
		t.Fatalf("expected vid=false and vo-configured=false after HideMpvWindow, got %+v", QueryMpvStatus(sock))
	}

	cfg := DefaultConfig()
	reloaded, err := ShowMpvWindow(sock, cfg)
	if err != nil {
		t.Fatalf("ShowMpvWindow failed: %v", err)
	}
	if reloaded {
		t.Fatalf("expected no reload when video track is already present")
	}
	var shownOK bool
	for i := 0; i < 30; i++ {
		st := QueryMpvStatus(sock)
		if st["vo-configured"] == true && st["vid"] != false {
			shownOK = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !shownOK {
		t.Fatalf("expected vo-configured=true and vid enabled after ShowMpvWindow, got %+v", QueryMpvStatus(sock))
	}
}

func TestShowMpvWindowReloadGuards(t *testing.T) {
	cases := []struct {
		name        string
		optVid      any
		curPath     string
		wantReload  bool
		wantStart   string
	}{
		{
			name:       "already shown audio-only remote stream does not reload",
			optVid:     "auto",
			curPath:    "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			wantReload: false,
		},
		{
			name:       "hidden local audio file does not reload",
			optVid:     false,
			curPath:    "/tmp/podcast.mp3",
			wantReload: false,
		},
		{
			name:       "hidden remote audio-only stream reloads with vid=auto",
			optVid:     false,
			curPath:    "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			wantReload: true,
			wantStart:  "42.5",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("HOME", tmp)
			sock := filepath.Join(tmp, "mock.sock")
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			var loadfileCmd []any
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					sc := bufio.NewScanner(conn)
					if sc.Scan() {
						var req map[string]any
						_ = json.Unmarshal(sc.Bytes(), &req)
						var data any
						if cmd, ok := req["command"].([]any); ok && len(cmd) >= 1 {
							switch cmd[0] {
							case "get_property":
								if len(cmd) >= 2 {
									switch cmd[1] {
									case "options/vid":
										data = tc.optVid
									case "track-list":
										data = []any{map[string]any{"type": "audio"}}
									case "path":
										data = tc.curPath
									case "time-pos":
										data = 42.5
									case "pause":
										data = false
									}
								}
							case "loadfile":
								loadfileCmd = cmd
							}
						}
						b, _ := json.Marshal(map[string]any{"data": data, "error": "success", "request_id": req["request_id"]})
						_, _ = conn.Write(append(b, '\n'))
					}
					_ = conn.Close()
				}
			}()

			cfg := DefaultConfig()
			cfg.Playback.UseCookies = false
			reloaded, err := ShowMpvWindow(sock, cfg)
			_ = ln.Close()
			<-done

			if err != nil {
				t.Fatalf("ShowMpvWindow failed: %v", err)
			}
			if reloaded != tc.wantReload {
				t.Fatalf("reloaded=%v, want %v", reloaded, tc.wantReload)
			}
			if tc.wantReload {
				if loadfileCmd == nil || len(loadfileCmd) < 5 {
					t.Fatalf("expected loadfile IPC command with options, got %+v", loadfileCmd)
				}
				opts, ok := loadfileCmd[4].(map[string]any)
				if !ok {
					t.Fatalf("expected loadfile options map, got %T", loadfileCmd[4])
				}
				if opts["vid"] != "auto" {
					t.Fatalf("expected loadfile vid=auto, got %v", opts["vid"])
				}
				if opts["start"] != tc.wantStart {
					t.Fatalf("expected loadfile start=%q, got %v", tc.wantStart, opts["start"])
				}
			} else if loadfileCmd != nil {
				t.Fatalf("unexpected loadfile IPC command: %+v", loadfileCmd)
			}
		})
	}
}
