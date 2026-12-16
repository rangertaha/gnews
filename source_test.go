// SPDX-License-Identifier: MIT

package newspaper

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// /Politics and /politics/ are one section, visited once.
func TestSectionsDedupedByCaseAndSlash(t *testing.T) {
	home := `<html><body><a href="/Politics/">Politics</a><a href="/Politics">Politics</a>
		<a href="/politics">Politics</a><a href="/world/">World</a></body></html>`
	src := NewSource("https://example.com")
	if err := src.BuildWith(BuildOptions{InputHTML: home}); err != nil {
		t.Fatal(err)
	}
	if len(src.Categories) != 2 {
		t.Errorf("categories %v", src.Categories)
	}
}

// A site that declares no feed is tried at /rss, /feed and /feeds first; the
// static-site paths (/feed.xml...) only when those give nothing.
func TestGuessedFeedsInTiers(t *testing.T) {
	rss := `<?xml version="1.0"?><rss version="2.0"><channel><title>x</title>` +
		`<item><title>Storm hits the coast</title><link>%s/world/storm-hits-the-coast</link></item></channel></rss>`
	for _, feedAt := range []string{"/rss", "/feed.xml"} {
		var (
			mu    sync.Mutex
			asked []string
			base  string
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			asked = append(asked, r.URL.Path)
			mu.Unlock()
			switch r.URL.Path {
			case feedAt:
				w.Header().Set("Content-Type", "application/rss+xml")
				fmt.Fprintf(w, rss, base)
			case "/":
				_, _ = w.Write([]byte(`<html><body><p>Home</p></body></html>`))
			default:
				http.NotFound(w, r)
			}
		}))
		base = srv.URL
		s := NewSource(srv.URL)
		if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		if len(s.Feeds) != 1 || !strings.HasSuffix(s.Feeds[0], feedAt) {
			t.Errorf("feed at %s: found %v", feedAt, s.Feeds)
		}
		if feedAt == "/rss" && slices.Contains(asked, "/feed.xml") {
			t.Errorf("with /rss answering, asked for /feed.xml too: %v", asked)
		}
	}
}
