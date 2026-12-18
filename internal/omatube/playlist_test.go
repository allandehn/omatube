package omatube

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFetchPlaylistWithStubYtDlp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stubScript := `#!/bin/sh
cat <<'JSON'
{
  "title": "Test\u001b[31m Album\nName",
  "entries": [
    {"id": "vid11111111", "title": "First\tSong", "duration": 185.0},
    {"id": "vid22222222", "webpage_url": "https://music.youtube.com/watch?v=vid22222222&feature=share", "title": "Second Song", "duration": 240.0}
  ]
}
JSON
`
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	cfg := DefaultConfig()
	cfg.Playback.UseCookies = false
	parsed := ClassifyURL("https://music.youtube.com/playlist?list=OLAK5uy_testlist")
	meta, err := FetchPlaylist(parsed, cfg)
	if err != nil {
		t.Fatalf("FetchPlaylist failed: %v", err)
	}
	if meta.Title != "Test Album Name" || meta.Source != "youtube_music" {
		t.Fatalf("unexpected playlist meta: %+v", meta)
	}
	if len(meta.Tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(meta.Tracks))
	}
	if meta.Tracks[0].URL != "https://www.youtube.com/watch?v=vid11111111" || meta.Tracks[0].Title != "First Song" {
		t.Fatalf("unexpected track 0: %+v", meta.Tracks[0])
	}
	if meta.Tracks[1].URL != "https://www.youtube.com/watch?v=vid22222222" {
		t.Fatalf("unexpected track 1 URL: %+v", meta.Tracks[1])
	}
}
