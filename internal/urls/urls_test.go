// SPDX-License-Identifier: MIT

package urls

import "testing"

func TestIsArticle(t *testing.T) {
	cases := map[string]bool{
		"https://example.com/2026/03/14/city-council-transit-plan": true,
		"https://example.com/news/a-very-long-hyphenated-headline": true,
		"https://example.com/story/1234567":                        true,
		"https://example.com/":                                     false,
		"https://example.com/world":                                false,
		"https://example.com/tag/transit":                          false,
		"https://example.com/author/jane":                          false,
		"https://example.com/feed.xml":                             false,
		"ftp://example.com/2026/03/14/x":                           false,
		// A slug and then a prefixed id (DW), or a generic page with an id in
		// the query (ABC News).
		"https://www.dw.com/en/germany-afd-rise-democracy-test/a-80229498":                       true,
		"https://abcnews.com/GMA/Culture/avengers-doomsday-post-credit-scene/story?id=138941551": true,
		"https://www.dw.com/en/top-stories/s-9097":                                               false, // section: short slug
		"https://abcnews.com/GMA/Culture/avengers-doomsday-post-credit-scene/story":              false, // no id
		"https://example.com/2026/01/02/eu-privacy-law-passes":                                   true,
		"https://example.com/news/terms-of-use":                                                  false,
		"https://www.dw.com/en/data-privacy-settings/privacy-settings-en":                        false,
	}
	for in, want := range cases {
		if got := IsArticle(in); got != want {
			t.Errorf("IsArticle(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestIsSection(t *testing.T) {
	cases := map[string]bool{
		"https://example.com/world":        true,
		"https://example.com/sports":       true,
		"https://example.com/":             false,
		"https://example.com/world/europe": false,
		"https://example.com/tag":          false, // listing keyword
		"https://example.com/a":            false, // too short
	}
	for in, want := range cases {
		if got := IsSection(in); got != want {
			t.Errorf("IsSection(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestResolveAndHost(t *testing.T) {
	if got := Resolve("https://example.com/a/b", "../c"); got != "https://example.com/c" {
		t.Errorf("Resolve = %q", got)
	}
	if got := Resolve("https://example.com", "/img.png"); got != "https://example.com/img.png" {
		t.Errorf("Resolve abs path = %q", got)
	}
	if !SameHost("https://www.example.com/x", "https://example.com/y") {
		t.Error("SameHost should ignore www.")
	}
	if SameHost("https://a.com", "https://b.com") {
		t.Error("different hosts should not match")
	}
}

func TestStripFragment(t *testing.T) {
	if got := StripFragment("https://example.com/a?b=1#frag"); got != "https://example.com/a?b=1" {
		t.Errorf("StripFragment = %q", got)
	}
}

func TestDate(t *testing.T) {
	for u, want := range map[string]string{
		"https://x.example/2026/12/15/story":                 "2026-12-15",
		"https://www.theguardian.com/world/2026/dec/15/slug": "2026-12-15",
		"https://x.example/nyheter/2026-12-01/ny-simhall":    "2026-12-01",
		"https://x.example/local/20260603-kyukeijo":          "2026-06-03",
		"https://x.example/news/2026/3/7/x":                  "2026-03-07",
		"https://x.example/news/world-us-canada-12345678":    "",
		"https://x.example/2026/02/30/not-a-day":             "",
		"https://x.example/2099/01/01/future":                "",
		"https://x.example/story?date=2026-12-15":            "",
	} {
		got := Date(u)
		if s := got.Format("2006-01-02"); (want == "" && !got.IsZero()) || (want != "" && s != want) {
			t.Errorf("Date(%s) = %v, want %q", u, got, want)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.20minutes.fr/societe/4270549-x?at_medium=display&at_campaign=149": "https://www.20minutes.fr/societe/4270549-x",
		"https://Example.COM:443/a/b?utm_source=x&id=7#top":                            "https://example.com/a/b?id=7",
		"http://example.com:80/a?fbclid=abc":                                           "http://example.com/a",
		"https://example.com:8443/a?page=2":                                            "https://example.com:8443/a?page=2",
		"/relative#frag":                                                               "/relative",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}
