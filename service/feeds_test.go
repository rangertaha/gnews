// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// feedServer serves a homepage declaring an RSS feed that lists the fake
// site's good article, a feed that always fails, and one that isn't a feed.
func feedServer(t *testing.T, site *fakeSite) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><head><link rel="alternate" type="application/rss+xml" href="/rss.xml"></head><body></body></html>`)
		case "/rss.xml":
			hits.Add(1)
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			fmt.Fprintf(w, `<rss version="2.0"><channel><title>Fake feed</title>`+
				`<item><link>%s%s</link></item>`+
				`<item><link>%s/2020/01/01/old-story</link><pubDate>Wed, 01 Jan 2020 10:00:00 GMT</pubDate></item>`+
				`</channel></rss>`, site.URL, goodPath, site.URL)
		case "/broken.xml":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestCheckFeeds(t *testing.T) {
	site := newFakeSite(t)
	feeds, hits := feedServer(t, site)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@hourly', only_homepage: true}", site.URL))
	cfg.Feeds.GiveUpAfter = 2
	s, st := newTestService(t, cfg)
	ctx := context.Background()
	if _, err := st.AddFeed(feeds.URL+"/rss.xml", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFeed(feeds.URL+"/broken.xml", "", time.Now()); err != nil {
		t.Fatal(err)
	}

	out, err := s.CheckFeeds(ctx)
	if err != nil || out.Checked != 2 || out.New != 1 || out.Run == nil || out.Run.Saved != 1 {
		t.Fatalf("first round: %+v, %v (run %+v)", out, err, out.Run)
	}
	if _, err := st.GetArticle(site.URL + goodPath); err != nil {
		t.Errorf("feed article not saved: %v", err)
	}
	f, _ := st.GetFeed(feeds.URL + "/rss.xml")
	wait := f.NextCheck.Sub(*f.LastCheck)
	if f.Title != "Fake feed" || f.Kind != "rss" || f.Checks != 1 || f.Items != 1 || f.Interval != firstInterval/2 ||
		wait != f.Interval || f.LastNew == nil {
		t.Errorf("after the first check: %+v", f)
	}

	// Nothing is due yet.
	if out, _ := s.CheckFeeds(ctx); out.Checked != 0 {
		t.Errorf("checked %d feeds before they were due", out.Checked)
	}

	// Due again: the server says not modified, and the feed waits longer.
	if _, err := st.UpdateFeed(f.URL, nil, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	b, _ := st.GetFeed(feeds.URL + "/broken.xml")
	if _, err := st.UpdateFeed(b.URL, nil, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if out, err := s.CheckFeeds(ctx); err != nil || out.Checked != 2 || out.New != 0 || out.Run != nil {
		t.Fatalf("second round: %+v, %v", out, err)
	}
	f, _ = st.GetFeed(f.URL)
	if f.Interval != firstInterval/2*3/2 || f.Checks != 2 || hits.Load() != 2 {
		t.Errorf("after a 304: interval %v, checks %d, hits %d", f.Interval, f.Checks, hits.Load())
	}
	b, _ = st.GetFeed(b.URL)
	// A 500 is the site being down: the feed is kept and backs off.
	if b.Status != store.FeedActive || b.Failures != 2 || b.FailingSince == nil || !strings.Contains(b.LastError, "500") {
		t.Errorf("broken feed after 2 errors: %+v", b)
	}
}

func TestCrawlSavesFeeds(t *testing.T) {
	site := newFakeSite(t)
	feeds, _ := feedServer(t, site)
	s, st := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: feeds, site: %q, schedule: '@hourly', only_homepage: true}", feeds.URL)))
	rec := s.run(context.Background(), s.conf().Jobs[0], "test")
	if rec.Error != "" {
		t.Fatal(rec.Error)
	}
	list, err := st.ListFeeds("127.0.0.1", "")
	if err != nil || len(list) != 1 || list[0].URL != feeds.URL+"/rss.xml" || list[0].Origin != "crawl" || list[0].Status != store.FeedActive {
		t.Fatalf("feeds after the crawl: %+v, %v", list, err)
	}
	// The next crawl starts from it.
	if known, _ := st.FeedURLs("127.0.0.1"); len(known) != 1 {
		t.Errorf("known feeds %q", known)
	}
}

func TestAdaptInterval(t *testing.T) {
	lo, hi := 5*time.Minute, 6*time.Hour
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	hourly := &newspaper.FeedResult{}
	for i := range 6 {
		hourly.Items = append(hourly.Items, newspaper.FeedItem{Link: fmt.Sprint(i), Published: now.Add(-time.Duration(i) * time.Hour)})
	}
	for _, c := range []struct {
		name  string
		res   *newspaper.FeedResult
		fresh int
		want  time.Duration
	}{
		{"an item an hour", hourly, 1, 30 * time.Minute},
		{"undated, new items", &newspaper.FeedResult{}, 2, 15 * time.Minute},
		{"undated, nothing new", &newspaper.FeedResult{}, 0, 45 * time.Minute},
		{"not modified", &newspaper.FeedResult{NotModified: true}, 0, 45 * time.Minute},
	} {
		if got := adaptInterval(30*time.Minute, c.res, c.fresh, lo, hi); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if got := adaptInterval(lo, &newspaper.FeedResult{}, 3, lo, hi); got != lo {
		t.Errorf("below the minimum: %v", got)
	}
	if got := adaptInterval(5*time.Hour, &newspaper.FeedResult{}, 0, lo, hi); got != hi {
		t.Errorf("above the maximum: %v", got)
	}
}

// Items a round leaves unread (over the round's limit) are offered again by
// the next check, though the feed lists nothing new.
func TestFeedBacklogOfferedAgain(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "testdata", "article.html"))
	if err != nil {
		t.Fatal(err)
	}
	article := string(b)
	paths := []string{"/2026/03/14/transit-plan-one", "/2026/03/14/transit-plan-two", "/2026/03/14/transit-plan-three"}
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rss.xml" {
			fmt.Fprint(w, `<rss version="2.0"><channel><title>Feed</title>`)
			for _, p := range paths {
				fmt.Fprintf(w, `<item><link>%s%s</link></item>`, base, p)
			}
			fmt.Fprint(w, `</channel></rss>`)
			return
		}
		for i, p := range paths {
			if r.URL.Path == p { // each its own story, so none is a duplicate
				fmt.Fprint(w, strings.ReplaceAll(strings.ReplaceAll(article, "City Council Approves New Transit Plan",
					fmt.Sprintf("Council Approves Transit Plan Number %d", i)), "The city council voted on Tuesday",
					fmt.Sprintf("The city council voted %d times on Tuesday", i+2)))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	base = srv.URL
	cfg := testConfig(t, "")
	cfg.Feeds.Limit = 1
	s, st := newTestService(t, cfg)
	ctx := context.Background()
	if _, err := st.AddFeed(srv.URL+"/rss.xml", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	saved := 0
	for round := range 3 {
		if round > 0 {
			if _, err := st.UpdateFeed(srv.URL+"/rss.xml", nil, nil, time.Now()); err != nil { // due now
				t.Fatal(err)
			}
		}
		out, err := s.CheckFeeds(ctx)
		if err != nil || out.Run == nil {
			t.Fatalf("round %d: %+v, %v", round, out, err)
		}
		saved += out.Run.Saved
	}
	if saved != 3 {
		t.Errorf("saved %d of the feed's 3 items over 3 rounds of 1", saved)
	}
}
