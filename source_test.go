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

// A site whose first sections all fail is not asked for the rest.
func TestSectionsStopAfterFailures(t *testing.T) {
	var mu sync.Mutex
	asked := 0
	var home strings.Builder
	home.WriteString("<html><body>")
	for _, c := range []string{"world", "politics", "business", "sport", "culture", "science", "health", "travel", "opinion", "tech"} {
		fmt.Fprintf(&home, `<a href="/%s">%s</a>`, c, c)
	}
	home.WriteString("</body></html>")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte(home.String()))
			return
		}
		mu.Lock()
		if !strings.Contains(r.URL.Path, ".") && r.URL.Path != "/feed" && r.URL.Path != "/feeds" && r.URL.Path != "/rss" {
			asked++
		}
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	// The 403s use up 127.0.0.1's one retry under the library's name.
	t.Cleanup(func() { namedTried.Delete("127.0.0.1"); namedHosts.Delete("127.0.0.1") })
	cfg := DefaultConfig()
	cfg.MaxConcurrency = 1
	s := NewSourceWithConfig(srv.URL, cfg)
	_ = s.BuildWith(BuildOptions{})
	if asked > maxSectionFailures {
		t.Errorf("asked for %d sections of a site refusing them all", asked)
	}
}
