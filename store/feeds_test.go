// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestFeeds(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	n, err := st.SaveFeeds("daily.example", []string{"https://daily.example/rss.xml", "https://daily.example/world/rss.xml", "ftp://x"}, "", "crawl", now)
	if err != nil || n != 2 {
		t.Fatalf("SaveFeeds = %d, %v", n, err)
	}
	if n, _ := st.SaveFeeds("daily.example", []string{"https://daily.example/rss.xml"}, "", "crawl", now); n != 0 {
		t.Errorf("a known feed was added again")
	}
	if n, _ := st.SaveFeeds("daily.example", []string{"https://daily.example/news-sitemap.xml"}, "sitemap", "crawl", now); n != 1 {
		t.Errorf("gnews sitemap not saved")
	}
	f, err := st.AddFeed("https://www.herald.example/feed", "@hourly", now)
	if err != nil || f.Domain != "herald.example" || f.Origin != "user" || f.Schedule != "@hourly" || f.Status != FeedActive {
		t.Fatalf("AddFeed = %+v, %v", f, err)
	}
	if _, err := st.AddFeed("herald.example/feed", "", now); err == nil {
		t.Error("a feed URL without a scheme was accepted")
	}

	due, err := st.DueFeeds(now, 10)
	if err != nil || len(due) != 4 {
		t.Fatalf("DueFeeds = %d, %v", len(due), err)
	}
	f = &due[0]
	f.Title, f.Kind, f.Interval, f.NextCheck, f.Seen, f.Checks = "Daily", "rss", time.Hour, now.Add(time.Hour), []string{"https://daily.example/a"}, 1
	if err := st.SaveFeedCheck(f); err != nil {
		t.Fatal(err)
	}
	if due, _ := st.DueFeeds(now, 10); len(due) != 3 {
		t.Errorf("after a check, %d due, want 3", len(due))
	}
	got, err := st.GetFeed(f.URL)
	if err != nil || got.Title != "Daily" || got.Kind != "rss" || got.Interval != time.Hour || len(got.Seen) != 1 {
		t.Errorf("GetFeed = %+v, %v", got, err)
	}
	if byID, err := st.GetFeed(strconv.FormatUint(uint64(got.ID), 10)); err != nil || byID.URL != got.URL {
		t.Errorf("GetFeed by id: %v", err)
	}

	urls, _ := st.FeedURLs("www.Daily.example")
	if len(urls) != 3 {
		t.Errorf("FeedURLs = %q", urls)
	}
	paused := FeedPaused
	if g, err := st.UpdateFeed(got.URL, &paused, nil, now); err != nil || g.Status != FeedPaused {
		t.Errorf("pause: %+v, %v", g, err)
	}
	if due, _ := st.DueFeeds(now.Add(2*time.Hour), 10); len(due) != 3 {
		t.Errorf("a paused feed is due")
	}
	bad := "gone"
	if _, err := st.UpdateFeed(got.URL, &bad, nil, now); err == nil {
		t.Error("an unknown status was accepted")
	}
	if list, _ := st.ListFeeds("daily.example", FeedPaused); len(list) != 1 {
		t.Errorf("ListFeeds paused = %d", len(list))
	}
	if err := st.DeleteFeed(got.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetFeed(got.URL); !errors.Is(err, ErrFeedNotFound) {
		t.Errorf("deleted feed: %v", err)
	}
}
