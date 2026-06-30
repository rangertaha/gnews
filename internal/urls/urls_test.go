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
