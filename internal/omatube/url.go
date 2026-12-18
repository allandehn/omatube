package omatube

import (
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	VideoIDRe      = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	PlaylistIDRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{2,}$`)
	YTResumableRe  = regexp.MustCompile(`^https://www\.youtube\.com/watch\?v=[A-Za-z0-9_-]{11}$`)
	XUserRe        = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	XStatusIDRe    = regexp.MustCompile(`^[0-9]+$`)
	XVideoIndexRe  = regexp.MustCompile(`^[0-9]+$`)
	XBroadcastIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	XResumableRe   = regexp.MustCompile(`^https://x\.com/(?:[A-Za-z0-9_]+/status/[0-9]+(?:/video/[0-9]+)?|i/broadcasts/[A-Za-z0-9_-]+)$`)
	HMSRe          = regexp.MustCompile(`(?i)^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+(?:\.\d+)?)s?)?$`)
)

// URLKind classifies an input URL for queue/playlist handling.
type URLKind string

const (
	URLKindVideo           URLKind = "video"
	URLKindPlaylist        URLKind = "playlist"
	URLKindVideoInPlaylist URLKind = "video_in_playlist"
	URLKindX               URLKind = "x"
	URLKindOther           URLKind = "other"
)

// ParsedMediaURL holds classification and canonical URLs for an input media URL.
type ParsedMediaURL struct {
	Raw          string
	CanonicalURL string
	VideoURL     string
	PlaylistURL  string
	VideoID      string
	PlaylistID   string
	Provider     string
	StartSeconds *float64
	Kind         URLKind
}

var youtubeHosts = map[string]bool{
	"youtu.be":             true,
	"youtube.com":          true,
	"youtube-nocookie.com": true,
}

var xHosts = map[string]bool{
	"x.com":         true,
	"twitter.com":   true,
	"fxtwitter.com": true,
	"vxtwitter.com": true,
	"fixupx.com":    true,
	"fixvx.com":     true,
}

func trimHostPrefixes(host string, prefixes ...string) string {
	host = strings.ToLower(host)
	for _, p := range prefixes {
		if strings.HasPrefix(host, p) {
			return host[len(p):]
		}
	}
	return host
}

func nonEmptySegments(p string) []string {
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// IsYouTubeURL reports whether rawURL has a known YouTube hostname.
func IsYouTubeURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return youtubeHosts[trimHostPrefixes(u.Hostname(), "www.", "m.", "music.")]
}

// IsXURL reports whether rawURL has a known X/Twitter (or mirror) hostname.
func IsXURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return xHosts[trimHostPrefixes(u.Hostname(), "www.", "m.", "mobile.")]
}

// ParseTimestamp parses YouTube t/start query values (e.g. "2053", "123.5", "34m13s", "1h2m3s").
func ParseTimestamp(raw string) *float64 {
	val := strings.TrimSpace(raw)
	if val == "" {
		return nil
	}
	m := HMSRe.FindStringSubmatch(val)
	if m == nil || (m[1] == "" && m[2] == "" && m[3] == "") {
		return nil
	}
	var hours, minutes int
	var seconds float64
	if m[1] != "" {
		var err error
		hours, err = strconv.Atoi(m[1])
		if err != nil {
			return nil
		}
	}
	if m[2] != "" {
		var err error
		minutes, err = strconv.Atoi(m[2])
		if err != nil {
			return nil
		}
	}
	if m[3] != "" {
		var err error
		seconds, err = strconv.ParseFloat(m[3], 64)
		if err != nil {
			return nil
		}
	}
	total := float64(hours*3600+minutes*60) + seconds
	if math.IsNaN(total) || math.IsInf(total, 0) || total < 0 {
		return nil
	}
	return &total
}

// NormalizeYouTubeURL returns (canonical_url, start_seconds) for single YouTube videos, else (rawURL, nil).
func NormalizeYouTubeURL(rawURL string) (string, *float64) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL, nil
	}
	host := trimHostPrefixes(u.Hostname(), "www.", "m.", "music.")
	if !youtubeHosts[host] {
		return rawURL, nil
	}

	segments := nonEmptySegments(u.Path)
	qs, _ := url.ParseQuery(u.RawQuery)
	videoID := ""

	if host == "youtu.be" {
		if len(segments) > 0 && VideoIDRe.MatchString(segments[0]) {
			videoID = segments[0]
		}
	} else {
		if u.Path == "/watch" || (len(segments) == 0 && qs.Has("v")) {
			cand := qs.Get("v")
			if cand != "" && VideoIDRe.MatchString(cand) {
				videoID = cand
			}
		} else if len(segments) >= 2 {
			switch segments[0] {
			case "shorts", "live", "embed", "v":
				if VideoIDRe.MatchString(segments[1]) {
					videoID = segments[1]
				}
			}
		}
	}

	if videoID == "" {
		return rawURL, nil
	}

	fragQS, _ := url.ParseQuery(u.Fragment)
	rawTS := qs.Get("t")
	if rawTS == "" {
		rawTS = qs.Get("start")
	}
	if rawTS == "" {
		rawTS = fragQS.Get("t")
	}
	return "https://www.youtube.com/watch?v=" + videoID, ParseTimestamp(rawTS)
}

// NormalizeXURL canonicalizes X/Twitter status, broadcast, and space URLs, stripping tracking params.
func NormalizeXURL(rawURL string) string {
	if !IsXURL(rawURL) {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	segments := nonEmptySegments(u.Path)

	var user, statusID string
	var rest []string

	switch {
	case len(segments) >= 4 &&
		strings.EqualFold(segments[0], "i") &&
		strings.EqualFold(segments[1], "web") &&
		(strings.EqualFold(segments[2], "status") || strings.EqualFold(segments[2], "statuses")) &&
		XStatusIDRe.MatchString(segments[3]):
		user = "i"
		statusID = segments[3]
		rest = segments[4:]
	case len(segments) >= 3 &&
		XUserRe.MatchString(segments[0]) &&
		(strings.EqualFold(segments[1], "status") || strings.EqualFold(segments[1], "statuses")) &&
		XStatusIDRe.MatchString(segments[2]):
		user = strings.ToLower(segments[0])
		statusID = segments[2]
		rest = segments[3:]
	case len(segments) >= 3 &&
		strings.EqualFold(segments[0], "i") &&
		(strings.EqualFold(segments[1], "broadcasts") || strings.EqualFold(segments[1], "spaces")) &&
		XBroadcastIDRe.MatchString(segments[2]):
		return "https://x.com/i/" + strings.ToLower(segments[1]) + "/" + segments[2]
	default:
		return rawURL
	}

	videoSuffix := ""
	if len(rest) >= 2 && strings.EqualFold(rest[0], "video") && XVideoIndexRe.MatchString(rest[1]) {
		if idx, err := strconv.Atoi(rest[1]); err == nil && idx > 1 {
			videoSuffix = "/video/" + strconv.Itoa(idx)
		}
	}
	return "https://x.com/" + user + "/status/" + statusID + videoSuffix
}

// NormalizeURL returns (canonical_url, start_seconds) for YouTube and X URLs, else (rawURL, nil).
func NormalizeURL(rawURL string) (string, *float64) {
	if IsYouTubeURL(rawURL) {
		return NormalizeYouTubeURL(rawURL)
	}
	if IsXURL(rawURL) {
		return NormalizeXURL(rawURL), nil
	}
	return rawURL, nil
}

// IsResumableURL reports whether u is a canonical resumable YouTube watch or X status/broadcast URL.
func IsResumableURL(u string) bool {
	return YTResumableRe.MatchString(u) || XResumableRe.MatchString(u)
}

func hasInvalidURLRune(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || r < 0x20 || (r >= 0x7F && r <= 0x9F) {
			return true
		}
	}
	return false
}

// ValidateHistoryURL validates and canonicalizes a history URL, returning ("", false) on invalid/unsafe URLs.
func ValidateHistoryURL(raw string) (string, bool) {
	u := strings.TrimSpace(raw)
	if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || hasInvalidURLRune(u) {
		return "", false
	}
	canon, _ := NormalizeURL(u)
	if (!strings.HasPrefix(canon, "http://") && !strings.HasPrefix(canon, "https://")) ||
		hasInvalidURLRune(canon) ||
		(!IsYouTubeURL(canon) && !IsXURL(canon)) ||
		strings.Contains(canon, ",") {
		return "", false
	}
	return canon, true
}

// ClassifyURL inspects rawURL and identifies video, playlist, mixed video+list, YouTube Music, or X URLs.
func ClassifyURL(rawURL string) ParsedMediaURL {
	out := ParsedMediaURL{
		Raw:          rawURL,
		CanonicalURL: rawURL,
		VideoURL:     rawURL,
		Provider:     "other",
		Kind:         URLKindOther,
	}

	if IsYouTubeURL(rawURL) {
		out.Provider = "youtube"
		u, err := url.Parse(rawURL)
		if err != nil {
			return out
		}
		rawHost := strings.ToLower(u.Hostname())
		if strings.HasPrefix(rawHost, "music.") {
			out.Provider = "youtube_music"
		}
		host := trimHostPrefixes(rawHost, "www.", "m.", "music.")
		segments := nonEmptySegments(u.Path)
		qs, _ := url.ParseQuery(u.RawQuery)

		var videoID string
		if host == "youtu.be" {
			if len(segments) > 0 && VideoIDRe.MatchString(segments[0]) {
				videoID = segments[0]
			}
		} else {
			if u.Path == "/watch" || (len(segments) == 0 && qs.Has("v")) {
				cand := qs.Get("v")
				if cand != "" && VideoIDRe.MatchString(cand) {
					videoID = cand
				}
			} else if len(segments) >= 2 {
				switch segments[0] {
				case "shorts", "live", "embed", "v":
					if VideoIDRe.MatchString(segments[1]) {
						videoID = segments[1]
					}
				}
			}
		}

		var playlistID string
		if cand := qs.Get("list"); cand != "" && PlaylistIDRe.MatchString(cand) {
			playlistID = cand
		}

		if videoID != "" {
			fragQS, _ := url.ParseQuery(u.Fragment)
			rawTS := qs.Get("t")
			if rawTS == "" {
				rawTS = qs.Get("start")
			}
			if rawTS == "" {
				rawTS = fragQS.Get("t")
			}
			out.VideoID = videoID
			out.StartSeconds = ParseTimestamp(rawTS)
			out.VideoURL = "https://www.youtube.com/watch?v=" + videoID
			out.CanonicalURL = out.VideoURL
		}
		if playlistID != "" {
			out.PlaylistID = playlistID
			playlistHost := "www.youtube.com"
			if out.Provider == "youtube_music" {
				playlistHost = "music.youtube.com"
			}
			out.PlaylistURL = "https://" + playlistHost + "/playlist?list=" + playlistID
		}

		switch {
		case videoID != "" && playlistID != "":
			out.Kind = URLKindVideoInPlaylist
		case playlistID != "":
			out.Kind = URLKindPlaylist
			out.CanonicalURL = out.PlaylistURL
			out.VideoURL = ""
		case videoID != "":
			out.Kind = URLKindVideo
		}
		return out
	}

	if IsXURL(rawURL) {
		out.Provider = "x"
		out.Kind = URLKindX
		out.CanonicalURL = NormalizeXURL(rawURL)
		out.VideoURL = out.CanonicalURL
		return out
	}

	return out
}
