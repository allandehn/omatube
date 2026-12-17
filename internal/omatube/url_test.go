package omatube

import "testing"

func TestNormalizeYouTubeURLAndTimestamps(t *testing.T) {
	cases := []struct {
		raw      string
		wantURL  string
		wantHasT bool
		wantT    float64
	}{
		{"https://youtu.be/UIcS6PxnDnQ", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", false, 0},
		{"https://youtu.be/UIcS6PxnDnQ?si=abc&t=2053", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", true, 2053},
		{"https://www.youtube.com/watch?v=UIcS6PxnDnQ&t=34m13s&feature=shared", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", true, 2053},
		{"https://m.youtube.com/watch?v=UIcS6PxnDnQ&t=1h2m3s", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", true, 3723},
		{"https://youtube.com/shorts/UIcS6PxnDnQ?t=0", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", true, 0},
		{"https://www.youtube.com/live/UIcS6PxnDnQ?start=90", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", true, 90},
		{"https://www.youtube-nocookie.com/embed/UIcS6PxnDnQ#t=1m30s", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", true, 90},
		{"https://vimeo.com/123456", "https://vimeo.com/123456", false, 0},
	}
	for _, tc := range cases {
		gotURL, gotT := NormalizeYouTubeURL(tc.raw)
		if gotURL != tc.wantURL {
			t.Errorf("NormalizeYouTubeURL(%q) url = %q, want %q", tc.raw, gotURL, tc.wantURL)
		}
		if tc.wantHasT {
			if gotT == nil || *gotT != tc.wantT {
				t.Errorf("NormalizeYouTubeURL(%q) t = %v, want %v", tc.raw, gotT, tc.wantT)
			}
		} else if gotT != nil {
			t.Errorf("NormalizeYouTubeURL(%q) t = %v, want nil", tc.raw, *gotT)
		}
	}
}

func TestNormalizeXURLAndResumableChecks(t *testing.T) {
	resumable := []struct {
		raw  string
		want string
	}{
		{"https://x.com/MattWalshBlog/status/2130674609909616844/video/1", "https://x.com/mattwalshblog/status/2130674609909616844"},
		{"https://x.com/MattWalshBlog/status/2130674609909616844/video/2?s=20&t=abc123", "https://x.com/mattwalshblog/status/2130674609909616844/video/2"},
		{"https://twitter.com/User/statuses/1234567890?s=46&t=xyz", "https://x.com/user/status/1234567890"},
		{"https://mobile.twitter.com/i/web/status/1234567890?s=20", "https://x.com/i/status/1234567890"},
		{"https://vxtwitter.com/User/status/1234567890/video/1", "https://x.com/user/status/1234567890"},
		{"https://fxtwitter.com/User/status/1234567890", "https://x.com/user/status/1234567890"},
		{"https://fixupx.com/User/status/1234567890", "https://x.com/user/status/1234567890"},
		{"https://x.com/i/broadcasts/1OyKAWmXYZ?s=20", "https://x.com/i/broadcasts/1OyKAWmXYZ"},
		{"https://x.com/User/status/1234567890/video/²", "https://x.com/user/status/1234567890"},
	}
	for _, tc := range resumable {
		got, start := NormalizeURL(tc.raw)
		if got != tc.want || start != nil {
			t.Errorf("NormalizeURL(%q) = (%q, %v), want (%q, nil)", tc.raw, got, start, tc.want)
		}
		if !IsXURL(got) || !IsResumableURL(got) {
			t.Errorf("expected IsXURL and IsResumableURL true for %q", got)
		}
	}

	gotSpace, _ := NormalizeURL("https://x.com/i/spaces/1abcXYZ?s=20&t=foo")
	if gotSpace != "https://x.com/i/spaces/1abcXYZ" {
		t.Errorf("space url = %q, want canonical without tracking", gotSpace)
	}

	for _, nonRes := range []string{
		"https://x.com/home",
		"https://x.com/MattWalshBlog",
		"https://x.com/i/spaces/1abcXYZ",
		"https://x.com/User/status/١٢٣",
	} {
		canon, _ := NormalizeURL(nonRes)
		if IsResumableURL(canon) {
			t.Errorf("IsResumableURL(%q) should be false", canon)
		}
	}
}

func TestValidateHistoryURLSafety(t *testing.T) {
	ytValid := "https://www.youtube.com/watch?v=UIcS6PxnDnQ"
	if got, ok := ValidateHistoryURL("https://youtu.be/UIcS6PxnDnQ"); !ok || got != ytValid {
		t.Fatalf("ValidateHistoryURL valid youtu.be = (%q, %v), want (%q, true)", got, ok, ytValid)
	}
	badURLs := []string{
		"file:///etc/passwd",
		"https://evil.example.com/watch?v=UIcS6PxnDnQ",
		"https://www.youtube.com@evil.example.com/watch?v=UIcS6PxnDnQ",
		"https://www.youtube.com/watch?v=UIcS6PxnDnQ --script=/tmp/evil.lua",
		"https://x.com/user,omatube-notifications=no/status/1234567890",
		"https://www.youtube.com/watch?v=UIcS6PxnDnQ,evil=1",
		"javascript:alert(1)",
	}
	for _, bad := range badURLs {
		if got, ok := ValidateHistoryURL(bad); ok {
			t.Errorf("ValidateHistoryURL(%q) unexpectedly accepted: %q", bad, got)
		}
		if IsResumableURL(bad) {
			t.Errorf("IsResumableURL(%q) unexpectedly true", bad)
		}
	}
}
