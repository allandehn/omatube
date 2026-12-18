package omatube

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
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
