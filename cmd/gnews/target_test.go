// SPDX-License-Identifier: MIT

package main

import (
	"testing"

	newspaper "github.com/rangertaha/gnews"
)

func TestIsSiteTarget(t *testing.T) {
	for in, site := range map[string]bool{
		"bbc.com":              true,
		"https://www.bbc.com/": true,
		"https://www.theguardian.com/international":                true,
		"https://example.com/2026/12/16/mayor-wins-vote-on-budget": false,
	} {
		_, got, err := isSiteTarget(in)
		if err != nil || got != site {
			t.Errorf("isSiteTarget(%q) = %v, %v; want %v", in, got, err, site)
		}
	}
	for in, want := range map[string]string{
		"192.0.2.7":            "http://192.0.2.7",
		"192.0.2.7:8080/news/": "http://192.0.2.7:8080/news/",
		"2001:db8::1":          "http://[2001:db8::1]",
		"[2001:db8::1]:8443":   "http://[2001:db8::1]:8443",
		"bbc.com":              "https://bbc.com",
		"http://bbc.com/x":     "http://bbc.com/x",
	} {
		if got := targetURL(in); got != want {
			t.Errorf("targetURL(%q) = %q, want %q", in, got, want)
		}
	}
	if _, site, err := isSiteTarget("192.0.2.7"); err != nil || !site {
		t.Errorf("an IP is a site: %v %v", site, err)
	}
	if _, _, err := isSiteTarget("ftp://x"); err == nil {
		t.Error("an ftp URL was accepted")
	}
}

func TestCountEntities(t *testing.T) {
	arts := []*newspaper.Article{
		{Entities: []newspaper.Entity{{Text: "Ada Lovelace", Type: "PERSON", Count: 2}, {Text: "London", Type: "LOCATION", Count: 1}}},
		{Entities: []newspaper.Entity{{Text: "ada lovelace", Type: "PERSON", Count: 1}, {Text: "Acme", Type: "ORG", Count: 5}}},
	}
	got := countEntities(arts, "")
	if len(got) != 3 || got[0].Text != "Ada Lovelace" || got[0].Articles != 2 || got[0].Mentions != 3 {
		t.Fatalf("countEntities = %+v", got)
	}
	if got[1].Text != "Acme" { // one article, more mentions than London
		t.Errorf("second = %+v", got[1])
	}
	if only := countEntities(arts, "ORG"); len(only) != 1 || only[0].Text != "Acme" {
		t.Errorf("--type ORG = %+v", only)
	}
}
