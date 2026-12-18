package omatube

import (
	"sync"
	"testing"
)

func TestQueueIngestAndNavigation(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	// 1. Ingest a video as play_now, then queue a second video, then play_next a third.
	q := LoadQueue()
	t1, ok := IngestVideo(&q, InsertPlayNow, ClassifyURL("https://youtu.be/aaaaaaaaaaa?t=15"), "First Video")
	if !ok || t1.URL != "https://www.youtube.com/watch?v=aaaaaaaaaaa" || t1.Pos != 15 {
		t.Fatalf("unexpected target1: %+v ok=%v", t1, ok)
	}
	_, ok = IngestVideo(&q, InsertQueue, ClassifyURL("https://www.youtube.com/watch?v=bbbbbbbbbbb"), "Third Video")
	if !ok {
		t.Fatal("failed queueing third video")
	}
	_, ok = IngestVideo(&q, InsertPlayNext, ClassifyURL("https://www.youtube.com/watch?v=ccccccccccc"), "Second Video")
	if !ok {
		t.Fatal("failed play-next second video")
	}

	if len(q.Nodes) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(q.Nodes))
	}
	if q.Nodes[0].URL != "https://www.youtube.com/watch?v=aaaaaaaaaaa" ||
		q.Nodes[1].URL != "https://www.youtube.com/watch?v=ccccccccccc" ||
		q.Nodes[2].URL != "https://www.youtube.com/watch?v=bbbbbbbbbbb" {
		t.Fatalf("unexpected node order: %+v", q.Nodes)
	}

	// Next / Prev navigation
	next, ok := NextTarget(&q)
	if !ok || next.URL != "https://www.youtube.com/watch?v=ccccccccccc" {
		t.Fatalf("expected Second Video on Next, got %+v ok=%v", next, ok)
	}
	prev, ok := PrevTarget(&q)
	if !ok || prev.URL != "https://www.youtube.com/watch?v=aaaaaaaaaaa" {
		t.Fatalf("expected First Video on Prev, got %+v ok=%v", prev, ok)
	}
}

func TestQueuePlaylistMergeAndInboxZeroEOF(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	q := LoadQueue()
	// Start playing middle track immediately while expanding
	initTrack := QueueTrack{
		ID:     "t_init",
		URL:    "https://www.youtube.com/watch?v=vid22222222",
		Title:  "Track Two",
		Pos:    20,
		Source: "youtube_music",
	}
	t0, ok := IngestPlaylist(&q, InsertPlayNow, PlaylistMeta{
		URL:    "https://music.youtube.com/playlist?list=PLxyz",
		Title:  "Loading playlist…",
		Source: "youtube_music",
		Tracks: []QueueTrack{initTrack},
	}, "vid22222222", true)
	if !ok || t0.NodeID == "" {
		t.Fatalf("expected playlist target, got %+v ok=%v", t0, ok)
	}

	// Merge expanded tracks: keep initTrack progress & active track ID, place tracks in order.
	merged := MergePlaylistTracks(&q, t0.NodeID, PlaylistMeta{
		URL:    "https://music.youtube.com/playlist?list=PLxyz",
		Title:  "My Album",
		Source: "youtube_music",
		Tracks: []QueueTrack{
			{URL: "https://www.youtube.com/watch?v=vid11111111", Title: "Track One"},
			{URL: "https://www.youtube.com/watch?v=vid22222222", Title: "Track Two Full"},
			{URL: "https://www.youtube.com/watch?v=vid33333333", Title: "Track Three"},
		},
	}, "")
	if !merged {
		t.Fatal("MergePlaylistTracks returned false")
	}
	node := q.Nodes[0]
	if node.Expanding || node.Title != "My Album" || node.CurrentIndex != 1 || len(node.Items) != 3 {
		t.Fatalf("unexpected merged playlist node: %+v", node)
	}
	if node.Items[1].ID != "t_init" || node.Items[1].Pos != 20 {
		t.Fatalf("expected preserved track ID and pos, got %+v", node.Items[1])
	}

	// Complete Track Two -> should advance to Track Three and remove Track Two
	removed, next := CompleteTrack(&q, node.ID, "t_init", "")
	if !removed || next == nil || next.URL != "https://www.youtube.com/watch?v=vid33333333" {
		t.Fatalf("expected advance to Track Three, got removed=%v next=%+v", removed, next)
	}
	if len(q.Nodes[0].Items) != 2 {
		t.Fatalf("expected 2 tracks left, got %d", len(q.Nodes[0].Items))
	}

	// Delete Track One -> now only Track Three remains; completing Track Three prunes empty folder
	if !DeleteQueueItem(&q, node.ID, q.Nodes[0].Items[0].ID) {
		t.Fatal("expected DeleteQueueItem to remove Track One")
	}
	removed, next = CompleteTrack(&q, node.ID, q.ActiveTrackID, "")
	if !removed || next != nil || len(q.Nodes) != 0 {
		t.Fatalf("expected empty queue on final EOF, removed=%v next=%+v nodes=%d", removed, next, len(q.Nodes))
	}
}

func TestQueueConcurrentFlock(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	var wg sync.WaitGroup
	urls := []string{
		"https://www.youtube.com/watch?v=aaaaaaaaaaa",
		"https://www.youtube.com/watch?v=bbbbbbbbbbb",
		"https://www.youtube.com/watch?v=ccccccccccc",
		"https://www.youtube.com/watch?v=ddddddddddd",
	}
	for _, u := range urls {
		u := u
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := UpdateQueueLocked(func(q *QueueState) error {
				IngestVideo(q, InsertQueue, ClassifyURL(u), u)
				return nil
			})
			if err != nil {
				t.Errorf("UpdateQueueLocked failed: %v", err)
			}
		}()
	}
	wg.Wait()

	final := LoadQueue()
	if len(final.Nodes) != len(urls) {
		t.Fatalf("expected %d nodes after concurrent lock updates, got %d", len(urls), len(final.Nodes))
	}
}
