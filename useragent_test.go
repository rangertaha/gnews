// SPDX-License-Identifier: MIT

package newspaper

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gocolly/colly/v2"

	"github.com/rangertaha/newspaper/internal/uagent"
)

func TestUserAgentFor(t *testing.T) {
	a := userAgentFor(UserAgentRandom, "www.example.com")
	if !slices.Contains(BrowserUserAgents, a) {
		t.Fatalf("random gave %q", a)
	}
	if b := userAgentFor("", "example.com"); b != a {
		t.Errorf("one host got two User-Agents: %q, %q", a, b)
	}
	seen := map[string]bool{}
	for _, h := range []string{"a.com", "b.com", "c.com", "d.com", "e.com", "f.com", "g.com", "h.com"} {
		seen[userAgentFor(UserAgentRandom, h)] = true
	}
	if len(seen) < 2 {
		t.Error("every host got the same User-Agent")
	}
	if got := userAgentFor(UserAgentNamed, "x.com"); !strings.HasPrefix(got, "newspaper-go/") {
		t.Errorf("named = %q", got)
	}
	if got := userAgentFor("my-bot/1", "x.com"); got != "my-bot/1" {
		t.Errorf("custom = %q", got)
	}
	if got := robotsAgent(UserAgentRandom, "example.com"); got != userAgentFor(UserAgentRandom, "example.com") {
		t.Errorf("robots agent for random = %q, want the host's browser User-Agent", got)
	}
	if got := robotsAgent("my-bot/1", "x.com"); got != "my-bot/1" {
		t.Errorf("robots agent for custom = %q", got)
	}
}

// The default sends a browser User-Agent, robots.txt included, and crawls
// obey the rules a browser gets: the * group.
func TestRandomUserAgentObeysRobots(t *testing.T) {
	var mu sync.Mutex
	var agents []string
	var robotsUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			mu.Lock()
			robotsUA = r.UserAgent()
			mu.Unlock()
			_, _ = w.Write([]byte("User-agent: newspaper-go\nDisallow: /\n\nUser-agent: *\nDisallow: /blocked\n"))
			return
		}
		mu.Lock()
		agents = append(agents, r.UserAgent())
		mu.Unlock()
		_, _ = w.Write([]byte("<html><head><title>T</title></head><body><p>Hello.</p></body></html>"))
	}))
	defer srv.Close()

	a := NewArticle(srv.URL + "/open")
	if err := a.Download(); err != nil {
		t.Fatal(err)
	}
	// Crawls check robots.txt as the browser they claim to be: the *
	// group's rules apply, not newspaper-go's.
	cfg := DefaultConfig()
	cfg.IgnoreRobotsTxt = false
	if err := newCollector(cfg, "127.0.0.1").Visit(srv.URL + "/blocked"); !errors.Is(err, colly.ErrRobotsTxtBlocked) {
		t.Errorf("crawling a page robots.txt disallows for *: %v", err)
	}
	if err := newCollector(cfg, "127.0.0.1").Visit(srv.URL + "/open2"); err != nil {
		t.Errorf("newspaper-go's rules applied: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(agents) != 2 || agents[0] != agents[1] || !slices.Contains(BrowserUserAgents, agents[0]) {
		t.Errorf("page requests sent %q", agents)
	}
	// Some sites stall robots.txt requests without a browser's User-Agent.
	if robotsUA != agents[0] {
		t.Errorf("robots.txt request sent %q, pages %q", robotsUA, agents[0])
	}
}

func TestIsHTTP2Reset(t *testing.T) {
	for msg, want := range map[string]bool{
		`Get "https://x/robots.txt": stream error: stream ID 1; INTERNAL_ERROR; received from peer`: true,
		"http2: server sent GOAWAY and closed the connection":                                       true,
		"dial tcp: connection refused":                                                              false,
	} {
		if got := isHTTP2Reset(errors.New(msg)); got != want {
			t.Errorf("%q: %v", msg, got)
		}
	}
}

// A site whose homepage redirects to another host keeps the links on it.
func TestBuildFollowsRedirectedHost(t *testing.T) {
	var target *httptest.Server
	target = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			return
		}
		base := strings.Replace(target.URL, "127.0.0.1", "localhost", 1)
		_, _ = w.Write([]byte(`<html><body><a href="` + base + `/2026/01/02/council-passes-transit-plan">story</a></body></html>`))
	}))
	defer target.Close()
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1)+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer old.Close()

	s := NewSource(old.URL)
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
		t.Fatal(err)
	}
	if len(s.Articles) != 1 || !strings.Contains(s.Articles[0].URL, "council-passes-transit-plan") {
		t.Errorf("articles = %d", len(s.Articles))
	}
}

func TestRefusedBrowserAgentRetriesNamed(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.UserAgent())
		mu.Unlock()
		if r.UserAgent() != NamedUserAgent() || r.URL.Path == "/never" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	host := "127.0.0.1"
	defer namedHosts.Delete(host)
	defer namedTried.Delete(host)

	c := &http.Client{Transport: newFallbackTransport(false, UserAgentRandom)}
	get := func(path string) int {
		t.Helper()
		resp, err := c.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := get("/a"); code != http.StatusOK {
		t.Fatalf("first request: %d, want 200 after the named retry", code)
	}
	if code := get("/b"); code != http.StatusOK {
		t.Fatalf("second request: %d", code)
	}
	if seen[0] == NamedUserAgent() || seen[1] != NamedUserAgent() || seen[2] != NamedUserAgent() || len(seen) != 3 {
		t.Errorf("User-Agents sent: %q", seen)
	}
	// Once tried, a 403 under the name isn't retried.
	if code := get("/never"); code != http.StatusForbidden || len(seen) != 4 {
		t.Errorf("got %d after %d requests", code, len(seen))
	}
}

func TestUserAgentPools(t *testing.T) {
	if !slices.Equal(BrowserUserAgents, currentBrowsers) {
		t.Fatalf("random pool has %d strings, want the %d current browsers", len(BrowserUserAgents), len(currentBrowsers))
	}
	if ua := userAgentFor(UserAgentLegacy, "example.com"); !slices.Contains(uagent.Browsers(), ua) {
		t.Errorf("legacy picked %q", ua)
	}
	if userAgentFor(UserAgentLegacy, "example.com") != userAgentFor(UserAgentLegacy, "www.example.com") {
		t.Error("legacy changes per call for one host")
	}
}
