package omatube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const playlistFetchTimeout = 45 * time.Second

type ytdlpFlatPlaylist struct {
	Title   string `json:"title"`
	Entries []struct {
		ID         string   `json:"id"`
		URL        string   `json:"url"`
		WebpageURL string   `json:"webpage_url"`
		Title      string   `json:"title"`
		Duration   *float64 `json:"duration"`
	} `json:"entries"`
}

// FetchPlaylist expands a YouTube or YouTube Music playlist URL using yt-dlp --flat-playlist -J.
func FetchPlaylist(parsed ParsedMediaURL, cfg Config) (PlaylistMeta, error) {
	targetURL := parsed.PlaylistURL
	if targetURL == "" {
		targetURL = parsed.CanonicalURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), playlistFetchTimeout)
	defer cancel()

	args := []string{
		"--flat-playlist",
		"--no-warnings",
		"-J",
	}
	if spec := CookiesFromBrowserSpec(cfg.Playback, "use_cookies"); spec != "" {
		args = append(args, "--cookies-from-browser", spec)
	}
	args = append(args, targetURL)

	cmd := exec.CommandContext(ctx, "yt-dlp", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return PlaylistMeta{}, fmt.Errorf("yt-dlp playlist fetch failed: %s", msg)
	}

	var raw ytdlpFlatPlaylist
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		return PlaylistMeta{}, fmt.Errorf("invalid yt-dlp playlist json: %w", err)
	}

	source := parsed.Provider
	if source == "" {
		source = "youtube"
	}

	tracks := make([]QueueTrack, 0, len(raw.Entries))
	seen := map[string]bool{}
	now := nowUnixFloat()
	for _, entry := range raw.Entries {
		candURL := strings.TrimSpace(entry.WebpageURL)
		if candURL == "" {
			candURL = strings.TrimSpace(entry.URL)
		}
		if candURL == "" && VideoIDRe.MatchString(strings.TrimSpace(entry.ID)) {
			candURL = "https://www.youtube.com/watch?v=" + strings.TrimSpace(entry.ID)
		} else if VideoIDRe.MatchString(candURL) {
			candURL = "https://www.youtube.com/watch?v=" + candURL
		}
		canon, ok := ValidateHistoryURL(candURL)
		if !ok || seen[canon] {
			continue
		}
		seen[canon] = true
		var dur *float64
		if entry.Duration != nil && *entry.Duration > 0 {
			d := *entry.Duration
			dur = &d
		}
		tracks = append(tracks, QueueTrack{
			ID:       newQueueID("t"),
			URL:      canon,
			Title:    SanitizeTitle(entry.Title, canon),
			Duration: dur,
			Source:   source,
			AddedAt:  now,
		})
	}

	if len(tracks) == 0 {
		return PlaylistMeta{}, fmt.Errorf("playlist contains no playable tracks")
	}

	title := SanitizeTitle(raw.Title, "Playlist")
	return PlaylistMeta{
		URL:    targetURL,
		Title:  title,
		Source: source,
		Tracks: tracks,
	}, nil
}

// ExpandPlaylistNode fetches a playlist and merges its tracks into an already-queued playlist node.
func ExpandPlaylistNode(nodeID string, parsed ParsedMediaURL, initialVideoID string, cfg Config) error {
	meta, err := FetchPlaylist(parsed, cfg)
	_, lockErr := UpdateQueueLocked(func(q *QueueState) error {
		if err != nil {
			idx := findNodeIndex(q, nodeID)
			if idx >= 0 {
				q.Nodes[idx].Expanding = false
			}
			return nil
		}
		MergePlaylistTracks(q, nodeID, meta, initialVideoID)
		return nil
	})
	if err != nil {
		return err
	}
	return lockErr
}
