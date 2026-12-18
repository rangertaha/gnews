// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
)

// A rejected site stays rejected: no import, feed found or add brings it
// back, its feeds are not checked, and approving it undoes all of that.
func TestRejectNewsSource(t *testing.T) {
	s := open(t)
	now := time.Now()
	if _, err := s.AddNewsSource("https://spam.example/", "Spam", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveFeeds("spam.example", []string{"https://spam.example/rss", "https://news.spam.example/feed"}, "rss", "crawl", now); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"https://spam.example/2026/a", "https://news.spam.example/2026/b", "https://other.example/2026/c"} {
		if _, err := s.SaveArticle(&newspaper.Article{URL: u, Title: "A story", Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}

	site, n, err := s.RejectNewsSource("www.spam.example", "not news", true, now)
	if err != nil || site.Status != SourceRejected || site.Reason != "not news" || n != 2 {
		t.Fatalf("reject: %+v, %d, %v", site, n, err)
	}
	if _, err := s.GetArticle("https://other.example/2026/c"); err != nil {
		t.Errorf("another site's article was purged: %v", err)
	}
	if due, _ := s.DueFeeds(now.Add(time.Hour), 10); len(due) != 0 {
		t.Errorf("a rejected site's feeds are due: %+v", due)
	}
	if !s.Rejected("spam.example") || !s.Rejected("www.news.spam.example") || s.Rejected("other.example") {
		t.Error("Rejected() wrong")
	}

	// Nothing adds it back.
	if _, _, _, err := s.ImportNewsSources([]SourceSeed{{URL: "spam.example"}}, now, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetNewsSource("spam.example"); got.Status != SourceRejected {
		t.Errorf("import --approve reactivated it: %s", got.Status)
	}
	if _, err := s.AddNewsSource("spam.example", "", now); !errors.Is(err, ErrRejected) {
		t.Errorf("add: %v", err)
	}
	if _, err := s.AddFeed("https://spam.example/atom", "", now); !errors.Is(err, ErrRejected) {
		t.Errorf("add feed: %v", err)
	}
	if n, _ := s.SaveFeeds("", []string{"https://spam.example/new.xml"}, "rss", "crawl", now); n != 0 {
		t.Errorf("a crawl saved %d feeds of a rejected site", n)
	}
	sites, _, err := s.RecordSightings("q", []Sighting{{Domain: "spam.example", Articles: []string{"https://spam.example/x"}}}, now)
	if err != nil || sites[0].Status != SourceRejected {
		t.Errorf("articles sent: %+v, %v", sites, err)
	}

	// An unknown site is added rejected.
	if site, _, err := s.RejectNewsSource("https://junk.example/page", "", false, now); err != nil || site.Status != SourceRejected {
		t.Errorf("unknown site: %+v, %v", site, err)
	}

	// Approving undoes it.
	site, err = s.SetNewsSourceStatus("spam.example", SourceActive)
	if err != nil || site.Status != SourceActive || site.Reason != "" || s.Rejected("spam.example") {
		t.Fatalf("approve: %+v, %v", site, err)
	}
	if due, _ := s.DueFeeds(now.Add(time.Hour), 10); len(due) != 2 {
		t.Errorf("feeds due after approving: %d, want 2", len(due))
	}
}
