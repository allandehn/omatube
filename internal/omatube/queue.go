package omatube

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	InsertPlayNow  = "play_now"
	InsertPlayNext = "play_next"
	InsertQueue    = "queue"
)

// QueueTrack represents one playable media item inside a playlist QueueNode.
type QueueTrack struct {
	ID       string   `json:"id"`
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	Pos      float64  `json:"pos,omitempty"`
	Duration *float64 `json:"duration,omitempty"`
	Source   string   `json:"source,omitempty"`
	AddedAt  float64  `json:"added_at,omitempty"`
	PlayedAt float64  `json:"played_at,omitempty"`
}

// QueueNode represents either a top-level single video ("video") or a 1-level playlist folder ("playlist").
type QueueNode struct {
	ID           string       `json:"id"`
	Kind         string       `json:"kind"` // "video" | "playlist"
	URL          string       `json:"url"`
	Title        string       `json:"title"`
	Source       string       `json:"source,omitempty"`
	AddedAt      float64      `json:"added_at,omitempty"`
	Pos          float64      `json:"pos,omitempty"`
	Duration     *float64     `json:"duration,omitempty"`
	PlayedAt     float64      `json:"played_at,omitempty"`
	Expanding    bool         `json:"expanding,omitempty"`
	CurrentIndex int          `json:"current_index,omitempty"`
	Items        []QueueTrack `json:"items,omitempty"`
}

// QueueState holds the persisted 2-level nested playback queue.
type QueueState struct {
	Version       int         `json:"version"`
	ActiveNodeID  string      `json:"active_node_id,omitempty"`
	ActiveTrackID string      `json:"active_track_id,omitempty"`
	Nodes         []QueueNode `json:"nodes"`
}

// QueueTarget identifies an exact playable track or top-level video to load into mpv.
type QueueTarget struct {
	NodeID       string `json:"node_id"`
	TrackID      string `json:"track_id,omitempty"`
	URL          string `json:"url"`
	Title        string `json:"title"`
	Source       string `json:"source"`
	PlaylistIdx  int    `json:"playlist_idx,omitempty"`
	PlaylistLen  int    `json:"playlist_len,omitempty"`
	PlaylistName string `json:"playlist_name,omitempty"`
	Pos          float64
	Duration     *float64
}

func newQueueID(prefix string) string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("%s_%d_%s", prefix, time.Now().UnixNano(), hex.EncodeToString(b[:]))
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

func nowUnixFloat() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

// WithQueueLock executes fn while holding an advisory exclusive flock on QueueLockPath().
func WithQueueLock(fn func() error) error {
	lockPath := QueueLockPath()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	return fn()
}

func loadQueueFromDisk() (QueueState, error) {
	state := QueueState{
		Version: 1,
		Nodes:   []QueueNode{},
	}
	data, err := os.ReadFile(QueuePath())
	if err != nil {
		if os.IsNotExist(err) {
			return state, nil
		}
		return state, err
	}
	var loaded QueueState
	if err := json.Unmarshal(data, &loaded); err != nil {
		return state, err
	}
	if loaded.Nodes == nil {
		loaded.Nodes = []QueueNode{}
	}
	loaded.Version = 1
	return loaded, nil
}

// LoadQueue reads omatube-queue.json without modifying disk on parse errors.
func LoadQueue() QueueState {
	state, err := loadQueueFromDisk()
	if err != nil {
		fmt.Fprintf(os.Stderr, "omatube: warning: invalid %s: %v\n", QueuePath(), err)
	}
	return state
}

// SaveQueue atomically writes QueueState to QueuePath().
func SaveQueue(q QueueState) error {
	path := QueuePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	q.Version = 1
	if q.Nodes == nil {
		q.Nodes = []QueueNode{}
	}
	encoded, err := json.MarshalIndent(q, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmpPath, append(encoded, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// UpdateQueueLocked runs fn under WithQueueLock, backing up corrupt queue JSON before persisting changes.
func UpdateQueueLocked(fn func(q *QueueState) error) (QueueState, error) {
	var state QueueState
	err := WithQueueLock(func() error {
		var loadErr error
		state, loadErr = loadQueueFromDisk()
		if loadErr != nil {
			qPath := QueuePath()
			backupPath := fmt.Sprintf("%s.corrupt-%d", qPath, time.Now().UnixNano())
			if renErr := os.Rename(qPath, backupPath); renErr == nil {
				fmt.Fprintf(os.Stderr, "omatube: warning: backed up corrupt queue %s -> %s (%v)\n", qPath, backupPath, loadErr)
			} else {
				fmt.Fprintf(os.Stderr, "omatube: warning: invalid %s: %v\n", qPath, loadErr)
			}
		}
		if err := fn(&state); err != nil {
			return err
		}
		return SaveQueue(state)
	})
	return state, err
}

// EnrichQueueFromWatchLater updates stored positions from live mpv watch_later files for display.
func EnrichQueueFromWatchLater(q *QueueState) {
	for i := range q.Nodes {
		n := &q.Nodes[i]
		if n.Kind == "playlist" {
			for j := range n.Items {
				if wl := WatchLaterStart(n.Items[j].URL); wl != nil {
					n.Items[j].Pos = *wl
				}
			}
		} else {
			if wl := WatchLaterStart(n.URL); wl != nil {
				n.Pos = *wl
			}
		}
	}
}

func findNodeIndex(q *QueueState, nodeID string) int {
	if nodeID == "" {
		return -1
	}
	for i, n := range q.Nodes {
		if n.ID == nodeID {
			return i
		}
	}
	return -1
}

func findNodeIndexByURL(q *QueueState, kind string, canonicalURL string) int {
	for i, n := range q.Nodes {
		if n.Kind == kind && n.URL == canonicalURL {
			return i
		}
	}
	return -1
}

func moveOrInsertNode(q *QueueState, node QueueNode, mode string) int {
	existing := findNodeIndexByURL(q, node.Kind, node.URL)
	if existing >= 0 {
		// Preserve ID and existing items/progress unless caller supplied richer playlist items.
		old := q.Nodes[existing]
		node.ID = old.ID
		if node.Kind == "playlist" && len(old.Items) > len(node.Items) {
			node.Items = old.Items
			node.CurrentIndex = old.CurrentIndex
			node.Expanding = old.Expanding
		}
		if node.Title == "" || node.Title == node.URL {
			node.Title = old.Title
		}
		if node.Pos == 0 && old.Pos > 0 {
			node.Pos = old.Pos
		}
		if node.Duration == nil && old.Duration != nil {
			node.Duration = old.Duration
		}
	}

	switch mode {
	case InsertPlayNow:
		if existing >= 0 {
			q.Nodes = append(q.Nodes[:existing], q.Nodes[existing+1:]...)
		}
		q.Nodes = append([]QueueNode{node}, q.Nodes...)
		return 0

	case InsertPlayNext:
		if existing >= 0 && q.Nodes[existing].ID == q.ActiveNodeID {
			q.Nodes[existing] = node
			return existing
		}
		if existing >= 0 {
			q.Nodes = append(q.Nodes[:existing], q.Nodes[existing+1:]...)
		}
		activeIdx := findNodeIndex(q, q.ActiveNodeID)
		insertIdx := 0
		if activeIdx >= 0 {
			insertIdx = activeIdx + 1
		}
		if insertIdx > len(q.Nodes) {
			insertIdx = len(q.Nodes)
		}
		q.Nodes = append(q.Nodes, QueueNode{})
		copy(q.Nodes[insertIdx+1:], q.Nodes[insertIdx:])
		q.Nodes[insertIdx] = node
		return insertIdx

	default: // InsertQueue
		if existing >= 0 {
			q.Nodes[existing] = node
			return existing
		}
		q.Nodes = append(q.Nodes, node)
		return len(q.Nodes) - 1
	}
}

func targetForNode(n QueueNode) (QueueTarget, bool) {
	if n.Kind == "playlist" {
		if len(n.Items) == 0 {
			return QueueTarget{}, false
		}
		idx := n.CurrentIndex
		if idx < 0 || idx >= len(n.Items) {
			idx = 0
		}
		tr := n.Items[idx]
		src := tr.Source
		if src == "" {
			src = n.Source
		}
		return QueueTarget{
			NodeID:       n.ID,
			TrackID:      tr.ID,
			URL:          tr.URL,
			Title:        tr.Title,
			Source:       src,
			PlaylistIdx:  idx + 1,
			PlaylistLen:  len(n.Items),
			PlaylistName: n.Title,
			Pos:          tr.Pos,
			Duration:     tr.Duration,
		}, true
	}
	return QueueTarget{
		NodeID:   n.ID,
		URL:      n.URL,
		Title:    n.Title,
		Source:   n.Source,
		Pos:      n.Pos,
		Duration: n.Duration,
	}, true
}

// IngestVideo inserts or moves a single video into the queue according to mode.
func IngestVideo(q *QueueState, mode string, parsed ParsedMediaURL, title string) (QueueTarget, bool) {
	canonURL := parsed.VideoURL
	if canonURL == "" {
		canonURL = parsed.CanonicalURL
	}
	cleanTitle := SanitizeTitle(title, canonURL)
	var pos float64
	if parsed.StartSeconds != nil && *parsed.StartSeconds > 0 {
		pos = *parsed.StartSeconds
	}
	node := QueueNode{
		ID:      newQueueID("v"),
		Kind:    "video",
		URL:     canonURL,
		Title:   cleanTitle,
		Source:  parsed.Provider,
		AddedAt: nowUnixFloat(),
		Pos:     pos,
	}
	idx := moveOrInsertNode(q, node, mode)
	if parsed.StartSeconds != nil {
		q.Nodes[idx].Pos = *parsed.StartSeconds
	}
	if mode == InsertPlayNow || q.ActiveNodeID == "" {
		q.ActiveNodeID = q.Nodes[idx].ID
		q.ActiveTrackID = ""
	}
	return targetForNode(q.Nodes[idx])
}

// PlaylistMeta holds fetched playlist title, source, and flat track items.
type PlaylistMeta struct {
	URL    string
	Title  string
	Source string
	Tracks []QueueTrack
}

// IngestPlaylist inserts or moves a playlist node into the queue and returns its active QueueTarget.
func IngestPlaylist(q *QueueState, mode string, meta PlaylistMeta, initialVideoID string, expanding bool) (QueueTarget, bool) {
	tracks := make([]QueueTrack, len(meta.Tracks))
	copy(tracks, meta.Tracks)
	now := nowUnixFloat()
	for i := range tracks {
		if tracks[i].ID == "" {
			tracks[i].ID = newQueueID("t")
		}
		if tracks[i].AddedAt == 0 {
			tracks[i].AddedAt = now
		}
		if tracks[i].Source == "" {
			tracks[i].Source = meta.Source
		}
		tracks[i].Title = SanitizeTitle(tracks[i].Title, tracks[i].URL)
	}

	curIdx := 0
	if initialVideoID != "" {
		for i, tr := range tracks {
			if ClassifyURL(tr.URL).VideoID == initialVideoID {
				curIdx = i
				break
			}
		}
	}

	node := QueueNode{
		ID:           newQueueID("pl"),
		Kind:         "playlist",
		URL:          meta.URL,
		Title:        SanitizeTitle(meta.Title, "Playlist"),
		Source:       meta.Source,
		AddedAt:      now,
		Expanding:    expanding,
		CurrentIndex: curIdx,
		Items:        tracks,
	}
	idx := moveOrInsertNode(q, node, mode)
	if mode == InsertPlayNow && len(q.Nodes[idx].Items) > 0 {
		q.ActiveNodeID = q.Nodes[idx].ID
		q.ActiveTrackID = q.Nodes[idx].Items[q.Nodes[idx].CurrentIndex].ID
	} else if q.ActiveNodeID == "" && len(q.Nodes[idx].Items) > 0 {
		q.ActiveNodeID = q.Nodes[idx].ID
		q.ActiveTrackID = q.Nodes[idx].Items[q.Nodes[idx].CurrentIndex].ID
	}
	return targetForNode(q.Nodes[idx])
}

// MergePlaylistTracks replaces an expanding playlist node's items while preserving active track identity/progress.
func MergePlaylistTracks(q *QueueState, nodeID string, meta PlaylistMeta, initialVideoID string) bool {
	idx := findNodeIndex(q, nodeID)
	if idx < 0 || q.Nodes[idx].Kind != "playlist" {
		return false
	}
	node := &q.Nodes[idx]
	if meta.Title != "" {
		node.Title = SanitizeTitle(meta.Title, node.Title)
	}
	node.Expanding = false

	existingByURL := map[string]QueueTrack{}
	for _, tr := range node.Items {
		existingByURL[tr.URL] = tr
	}

	merged := make([]QueueTrack, 0, len(meta.Tracks)+len(node.Items))
	seen := map[string]bool{}
	now := nowUnixFloat()
	for _, tr := range meta.Tracks {
		if tr.URL == "" || seen[tr.URL] {
			continue
		}
		seen[tr.URL] = true
		if prev, ok := existingByURL[tr.URL]; ok {
			if prev.Title == "" || prev.Title == prev.URL {
				prev.Title = SanitizeTitle(tr.Title, prev.URL)
			}
			if tr.Duration != nil && prev.Duration == nil {
				prev.Duration = tr.Duration
			}
			merged = append(merged, prev)
		} else {
			if tr.ID == "" {
				tr.ID = newQueueID("t")
			}
			if tr.AddedAt == 0 {
				tr.AddedAt = now
			}
			if tr.Source == "" {
				tr.Source = meta.Source
			}
			tr.Title = SanitizeTitle(tr.Title, tr.URL)
			merged = append(merged, tr)
		}
	}
	// Preserve any existing active track not returned by --flat-playlist.
	for _, prev := range node.Items {
		if !seen[prev.URL] && prev.ID == q.ActiveTrackID {
			merged = append([]QueueTrack{prev}, merged...)
			seen[prev.URL] = true
		}
	}
	if len(merged) == 0 {
		return true
	}

	newCur := 0
	if q.ActiveNodeID == node.ID && q.ActiveTrackID != "" {
		for i, tr := range merged {
			if tr.ID == q.ActiveTrackID {
				newCur = i
				break
			}
		}
	} else if initialVideoID != "" {
		for i, tr := range merged {
			if ClassifyURL(tr.URL).VideoID == initialVideoID {
				newCur = i
				break
			}
		}
	}
	node.Items = merged
	node.CurrentIndex = newCur
	return true
}

// UpdateProgress updates stored title, position, and duration for an active queue item.
func UpdateProgress(q *QueueState, nodeID, trackID, rawURL, title string, pos float64, duration *float64) bool {
	now := nowUnixFloat()
	canonURL, _ := ValidateHistoryURL(rawURL)
	cleanTitle := ""
	if strings.TrimSpace(title) != "" {
		cleanTitle = SanitizeTitle(title, "")
	}

	updateTrack := func(tr *QueueTrack) {
		if cleanTitle != "" && tr.Title != cleanTitle {
			tr.Title = cleanTitle
		}
		if pos >= 0 {
			tr.Pos = pos
		}
		if duration != nil && *duration > 0 {
			d := *duration
			tr.Duration = &d
		}
		tr.PlayedAt = now
	}

	if idx := findNodeIndex(q, nodeID); idx >= 0 {
		n := &q.Nodes[idx]
		if n.Kind == "playlist" {
			for j := range n.Items {
				if (trackID != "" && n.Items[j].ID == trackID) || (canonURL != "" && n.Items[j].URL == canonURL) {
					updateTrack(&n.Items[j])
					n.CurrentIndex = j
					n.PlayedAt = now
					return true
				}
			}
		} else if canonURL == "" || n.URL == canonURL {
			if cleanTitle != "" {
				n.Title = cleanTitle
			}
			if pos >= 0 {
				n.Pos = pos
			}
			if duration != nil && *duration > 0 {
				d := *duration
				n.Duration = &d
			}
			n.PlayedAt = now
			return true
		}
	}

	// Fallback scan by URL across nodes if IDs were not passed.
	if canonURL != "" {
		for i := range q.Nodes {
			n := &q.Nodes[i]
			if n.Kind == "playlist" {
				for j := range n.Items {
					if n.Items[j].URL == canonURL {
						updateTrack(&n.Items[j])
						return true
					}
				}
			} else if n.URL == canonURL {
				if cleanTitle != "" {
					n.Title = cleanTitle
				}
				if pos >= 0 {
					n.Pos = pos
				}
				if duration != nil && *duration > 0 {
					d := *duration
					n.Duration = &d
				}
				n.PlayedAt = now
				return true
			}
		}
	}
	return false
}

// CompleteTrack removes a finished track/video from the queue and returns the next QueueTarget if any.
func CompleteTrack(q *QueueState, nodeID, trackID, rawURL string) (removed bool, next *QueueTarget) {
	canonURL, _ := ValidateHistoryURL(rawURL)

	locate := func() (int, int) {
		if idx := findNodeIndex(q, nodeID); idx >= 0 {
			n := q.Nodes[idx]
			if n.Kind != "playlist" {
				return idx, -1
			}
			for j, tr := range n.Items {
				if (trackID != "" && tr.ID == trackID) || (canonURL != "" && tr.URL == canonURL) {
					return idx, j
				}
			}
		}
		if canonURL != "" {
			for i, n := range q.Nodes {
				if n.Kind == "playlist" {
					for j, tr := range n.Items {
						if tr.URL == canonURL {
							return i, j
						}
					}
				} else if n.URL == canonURL {
					return i, -1
				}
			}
		}
		return -1, -1
	}

	nIdx, tIdx := locate()
	if nIdx < 0 {
		return false, nil
	}

	n := &q.Nodes[nIdx]
	if n.Kind == "playlist" && tIdx >= 0 {
		n.Items = append(n.Items[:tIdx], n.Items[tIdx+1:]...)
		if len(n.Items) == 0 {
			q.Nodes = append(q.Nodes[:nIdx], q.Nodes[nIdx+1:]...)
			if nIdx < len(q.Nodes) {
				if t, ok := targetForNode(q.Nodes[nIdx]); ok {
					q.ActiveNodeID = t.NodeID
					q.ActiveTrackID = t.TrackID
					return true, &t
				}
			}
			if len(q.Nodes) > 0 {
				if t, ok := targetForNode(q.Nodes[0]); ok {
					q.ActiveNodeID = t.NodeID
					q.ActiveTrackID = t.TrackID
					return true, &t
				}
			}
			q.ActiveNodeID = ""
			q.ActiveTrackID = ""
			return true, nil
		}
		if tIdx < len(n.Items) {
			n.CurrentIndex = tIdx
		} else {
			// Finished tail of a playlist started mid-way while earlier tracks remain; wrap to index 0.
			n.CurrentIndex = 0
		}
		if t, ok := targetForNode(*n); ok {
			q.ActiveNodeID = t.NodeID
			q.ActiveTrackID = t.TrackID
			return true, &t
		}
		q.ActiveNodeID = ""
		q.ActiveTrackID = ""
		return true, nil
	}

	// Top-level video finished.
	q.Nodes = append(q.Nodes[:nIdx], q.Nodes[nIdx+1:]...)
	if nIdx < len(q.Nodes) {
		if t, ok := targetForNode(q.Nodes[nIdx]); ok {
			q.ActiveNodeID = t.NodeID
			q.ActiveTrackID = t.TrackID
			return true, &t
		}
	}
	if len(q.Nodes) > 0 {
		if t, ok := targetForNode(q.Nodes[0]); ok {
			q.ActiveNodeID = t.NodeID
			q.ActiveTrackID = t.TrackID
			return true, &t
		}
	}
	q.ActiveNodeID = ""
	q.ActiveTrackID = ""
	return true, nil
}

// SelectTarget activates nodeID (and optional trackID inside a playlist) and returns its QueueTarget.
func SelectTarget(q *QueueState, nodeID, trackID string) (QueueTarget, bool) {
	idx := findNodeIndex(q, nodeID)
	if idx < 0 {
		return QueueTarget{}, false
	}
	n := &q.Nodes[idx]
	if n.Kind == "playlist" && trackID != "" {
		found := -1
		for j, tr := range n.Items {
			if tr.ID == trackID {
				found = j
				break
			}
		}
		if found < 0 {
			return QueueTarget{}, false
		}
		n.CurrentIndex = found
	}
	t, ok := targetForNode(*n)
	if !ok {
		return QueueTarget{}, false
	}
	q.ActiveNodeID = t.NodeID
	q.ActiveTrackID = t.TrackID
	return t, true
}

// NextTarget advances to the next playable item in the queue.
func NextTarget(q *QueueState) (QueueTarget, bool) {
	if len(q.Nodes) == 0 {
		return QueueTarget{}, false
	}
	idx := findNodeIndex(q, q.ActiveNodeID)
	if idx < 0 {
		return SelectTarget(q, q.Nodes[0].ID, "")
	}
	n := &q.Nodes[idx]
	if n.Kind == "playlist" && n.CurrentIndex+1 < len(n.Items) {
		n.CurrentIndex++
		return SelectTarget(q, n.ID, n.Items[n.CurrentIndex].ID)
	}
	if idx+1 < len(q.Nodes) {
		nextNode := &q.Nodes[idx+1]
		if nextNode.Kind == "playlist" {
			nextNode.CurrentIndex = 0
		}
		return SelectTarget(q, nextNode.ID, "")
	}
	return QueueTarget{}, false
}

// PrevTarget moves to the previous playable item in the queue.
func PrevTarget(q *QueueState) (QueueTarget, bool) {
	if len(q.Nodes) == 0 {
		return QueueTarget{}, false
	}
	idx := findNodeIndex(q, q.ActiveNodeID)
	if idx < 0 {
		return SelectTarget(q, q.Nodes[0].ID, "")
	}
	n := &q.Nodes[idx]
	if n.Kind == "playlist" && n.CurrentIndex > 0 {
		n.CurrentIndex--
		return SelectTarget(q, n.ID, n.Items[n.CurrentIndex].ID)
	}
	if idx > 0 {
		prevNode := &q.Nodes[idx-1]
		if prevNode.Kind == "playlist" && len(prevNode.Items) > 0 {
			prevNode.CurrentIndex = len(prevNode.Items) - 1
		}
		return SelectTarget(q, prevNode.ID, "")
	}
	return QueueTarget{}, false
}

// DeleteQueueItem removes either a whole node (when trackID == "") or one track inside a playlist node.
func DeleteQueueItem(q *QueueState, nodeID, trackID string) bool {
	idx := findNodeIndex(q, nodeID)
	if idx < 0 {
		return false
	}
	n := &q.Nodes[idx]
	if trackID == "" || n.Kind != "playlist" {
		q.Nodes = append(q.Nodes[:idx], q.Nodes[idx+1:]...)
		if q.ActiveNodeID == nodeID {
			q.ActiveNodeID = ""
			q.ActiveTrackID = ""
		}
		return true
	}
	tIdx := -1
	for j, tr := range n.Items {
		if tr.ID == trackID {
			tIdx = j
			break
		}
	}
	if tIdx < 0 {
		return false
	}
	n.Items = append(n.Items[:tIdx], n.Items[tIdx+1:]...)
	if len(n.Items) == 0 {
		q.Nodes = append(q.Nodes[:idx], q.Nodes[idx+1:]...)
		if q.ActiveNodeID == nodeID {
			q.ActiveNodeID = ""
			q.ActiveTrackID = ""
		}
		return true
	}
	if n.CurrentIndex >= len(n.Items) {
		n.CurrentIndex = len(n.Items) - 1
	} else if tIdx < n.CurrentIndex && n.CurrentIndex > 0 {
		n.CurrentIndex--
	}
	if q.ActiveNodeID == nodeID && q.ActiveTrackID == trackID {
		q.ActiveTrackID = n.Items[n.CurrentIndex].ID
	}
	return true
}
