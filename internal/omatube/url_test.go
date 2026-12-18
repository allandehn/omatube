package omatube

import "testing"

func TestClassifyURL(t *testing.T) {
	t.Run("single YouTube video", func(t *testing.T) {
		got := ClassifyURL("https://youtu.be/dQw4w9WgXcQ?t=1m30s")
		if got.Kind != URLKindVideo || got.Provider != "youtube" {
			t.Fatalf("unexpected classification: %+v", got)
		}
		if got.VideoID != "dQw4w9WgXcQ" || got.CanonicalURL != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
			t.Fatalf("unexpected video URL: %+v", got)
		}
		if got.StartSeconds == nil || *got.StartSeconds != 90 {
			t.Fatalf("unexpected start seconds: %v", got.StartSeconds)
		}
	})

	t.Run("pure YouTube playlist", func(t *testing.T) {
		got := ClassifyURL("https://www.youtube.com/playlist?list=PL1234567890abcdef")
		if got.Kind != URLKindPlaylist || got.Provider != "youtube" {
			t.Fatalf("unexpected classification: %+v", got)
		}
		if got.PlaylistID != "PL1234567890abcdef" || got.PlaylistURL != "https://www.youtube.com/playlist?list=PL1234567890abcdef" {
			t.Fatalf("unexpected playlist fields: %+v", got)
		}
		if got.VideoID != "" {
			t.Fatalf("expected empty VideoID, got %q", got.VideoID)
		}
	})

	t.Run("YouTube Music playlist", func(t *testing.T) {
		got := ClassifyURL("https://music.youtube.com/playlist?list=OLAK5uy_abc123XYZ")
		if got.Kind != URLKindPlaylist || got.Provider != "youtube_music" {
			t.Fatalf("unexpected classification: %+v", got)
		}
		if got.PlaylistURL != "https://music.youtube.com/playlist?list=OLAK5uy_abc123XYZ" {
			t.Fatalf("unexpected YT Music playlist URL: %+v", got)
		}
	})

	t.Run("YouTube Music track in playlist", func(t *testing.T) {
		got := ClassifyURL("https://music.youtube.com/watch?v=dQw4w9WgXcQ&list=RDAMVMdQw4w9WgXcQ&t=42")
		if got.Kind != URLKindVideoInPlaylist || got.Provider != "youtube_music" {
			t.Fatalf("unexpected classification: %+v", got)
		}
		if got.VideoURL != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
			t.Fatalf("unexpected VideoURL: %q", got.VideoURL)
		}
		if got.PlaylistURL != "https://music.youtube.com/playlist?list=RDAMVMdQw4w9WgXcQ" {
			t.Fatalf("unexpected PlaylistURL: %q", got.PlaylistURL)
		}
		if got.StartSeconds == nil || *got.StartSeconds != 42 {
			t.Fatalf("unexpected start seconds: %v", got.StartSeconds)
		}
	})

	t.Run("X video URL", func(t *testing.T) {
		got := ClassifyURL("https://twitter.com/MattWalshBlog/status/2130674609909616844?s=20")
		if got.Kind != URLKindX || got.Provider != "x" {
			t.Fatalf("unexpected classification: %+v", got)
		}
		if got.CanonicalURL != "https://x.com/mattwalshblog/status/2130674609909616844" {
			t.Fatalf("unexpected canonical URL: %q", got.CanonicalURL)
		}
	})
}
