// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testRSS = `<?xml version="1.0"?><rss version="2.0"><channel><title> Example News </title>
<item><title>One</title><link>https://example.com/world/one-story</link><pubDate>Tue, 15 Dec 2026 10:00:00 GMT</pubDate></item>
<item><title>Two</title><link>https://example.com/world/two-story</link></item>
<item><title>Relative</title><link>/world/relative</link></item>
</channel></rss>`

const testNewsSitemap = `<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:news="http://www.google.com/schemas/sitemap-news/0.9">
<url><loc>https://example.com/a/storm</loc><news:news><news:publication_date>2026-12-15T09:00:00Z</news:publication_date><news:title>Storm</news:title></news:news></url>
<url><loc>https://example.com/a/calm</loc><lastmod>2026-12-14</lastmod></url>
</urlset>`

func TestFetchFeed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(testRSS))
		case "/news-sitemap.xml":
			_, _ = w.Write([]byte(testNewsSitemap))
		case "/page":
			_, _ = w.Write([]byte("<html><body>not a feed</body></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	res, err := FetchFeed(ctx, srv.URL+"/rss.xml", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "rss" || res.Title != "Example News" || res.ETag != `"v1"` || len(res.Items) != 2 {
		t.Fatalf("got %+v", res)
	}
	if res.Items[0].Title != "One" || res.Items[0].Published.IsZero() || !res.Items[1].Published.IsZero() {
		t.Errorf("items %+v", res.Items)
	}
	again, err := FetchFeed(ctx, srv.URL+"/rss.xml", res.ETag, res.LastModified, nil)
	if err != nil || !again.NotModified || again.ETag != `"v1"` || len(again.Items) != 0 {
		t.Errorf("conditional fetch: %+v, %v", again, err)
	}

	sm, err := FetchFeed(ctx, srv.URL+"/news-sitemap.xml", "", "", nil)
	if err != nil || sm.Kind != "sitemap" || len(sm.Items) != 2 || sm.Items[0].Title != "Storm" ||
		!sm.Items[0].Published.Equal(time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)) || sm.Items[1].Published.IsZero() {
		t.Errorf("gnews sitemap: %+v, %v", sm, err)
	}

	if _, err := FetchFeed(ctx, srv.URL+"/page", "", "", nil); !errors.Is(err, ErrNotFeed) {
		t.Errorf("an HTML page: %v", err)
	}
	if res, err := FetchFeed(ctx, srv.URL+"/gone", "", "", nil); err == nil || res.Status != http.StatusNotFound {
		t.Errorf("a 404: %+v, %v", res, err)
	}
}

func TestLooksLikeFeed(t *testing.T) {
	for u, want := range map[string]bool{
		"https://example.com/rss":                    true,
		"https://example.com/feed/":                  true,
		"https://example.com/world/rss.xml":          true,
		"https://example.com/feeds/news.rss":         true,
		"https://example.com/index.atom":             true,
		"https://example.com/news-feed.xml":          true,
		"https://example.com/list?format=rss":        true,
		"https://example.com/rss-feeds-explained":    false,
		"https://example.com/world/feeding-the-city": false,
		"https://example.com/sitemap.xml":            false,
		"mailto:rss@example.com":                     false,
	} {
		if got := looksLikeFeed(u); got != want {
			t.Errorf("%s: %v, want %v", u, got, want)
		}
	}
}

func TestBuildWithKnownFeedsSkipsGuessing(t *testing.T) {
	var guessed atomic.Int32
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprintf(w, `<html><head><link rel="alternate" type="application/rss+xml" href="/declared.xml"></head>`+
				`<body><a href="/world/rss.xml">World RSS</a></body></html>`)
		case "/bare/":
			fmt.Fprintf(w, `<html><body><p>No feeds declared here.</p></body></html>`)
		case "/declared.xml", "/world/rss.xml", "/known.xml":
			_, _ = w.Write([]byte(strings.ReplaceAll(testRSS, "https://example.com", base)))
		case "/feed", "/feeds", "/rss", "/rss.xml", "/feed.xml", "/atom.xml", "/index.xml":
			guessed.Add(1)
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL

	s := NewSource(srv.URL)
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true, KnownFeeds: []string{srv.URL + "/known.xml"}}); err != nil {
		t.Fatal(err)
	}
	if n := guessed.Load(); n != 0 {
		t.Errorf("guessed %d feed paths with known feeds", n)
	}
	want := []string{srv.URL + "/declared.xml", srv.URL + "/known.xml", srv.URL + "/world/rss.xml"}
	if strings.Join(s.Feeds, " ") != strings.Join(want, " ") {
		t.Errorf("feeds = %q, want %q", s.Feeds, want)
	}

	// A site declaring feeds isn't guessed at either.
	s = NewSource(srv.URL)
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
		t.Fatal(err)
	}
	if n := guessed.Load(); n != 0 {
		t.Errorf("guessed %d feed paths on a site declaring feeds", n)
	}
	// One declaring none and with none known is.
	s = NewSource(srv.URL + "/bare/")
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
		t.Fatal(err)
	}
	if n := guessed.Load(); n != 7 {
		t.Errorf("guessed %d feed paths with none declared or known, want 7", n)
	}
}

func TestMediaFeed(t *testing.T) {
	for u, want := range map[string]bool{
		"https://x.com/world/rss":                   false,
		"https://x.com/news/rss.xml":                false,
		"https://x.com/video/rss":                   true,
		"https://x.com/podcasts/the-daily/feed":     true,
		"https://x.com/sitemaps/video-sitemap.xml":  true,
		"https://x.com/crosswords/rss":              true,
		"https://x.com/gallery/feed.xml":            true,
		"https://x.com/feed?category=photos":        true,
		"https://x.com/environment/climate/rss":     false,
		"https://x.com/sport/rss":                   false,
		"https://x.com/news/videogame-industry/rss": false,
	} {
		if got := mediaFeed(u, ""); got != want {
			t.Errorf("%s: %v", u, got)
		}
	}
	if !mediaFeed("https://x.com/feeds/123", "Podcast: Today in Focus") {
		t.Error("a feed titled as a podcast is media")
	}
}
