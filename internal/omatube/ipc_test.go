package omatube

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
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

	var received [][]any
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 3; i++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			sc := bufio.NewScanner(conn)
			if sc.Scan() {
				var req map[string]any
				_ = json.Unmarshal(sc.Bytes(), &req)
				if cmd, ok := req["command"].([]any); ok {
					received = append(received, cmd)
				}
				resp := map[string]any{
					"data":       1234,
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
		t.Fatalf("FindActiveSocket() = %q, want %q", found, liveSock)
	}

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

	if len(received) != 3 || received[1][0] != "script-message" || received[2][0] != "loadfile" {
		t.Fatalf("unexpected IPC commands: %+v", received)
	}
}
