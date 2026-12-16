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
	if got := robotsAgent(UserAgentRandom); !strings.HasPrefix(got, "newspaper-go/") {
		t.Errorf("robots agent for random = %q", got)
	}
	if got := robotsAgent("my-bot/1"); got != "my-bot/1" {
		t.Errorf("robots agent for custom = %q", got)
	}
}

// The default sends a browser User-Agent, and crawls obey robots.txt rules
// written for newspaper-go.
func TestRandomUserAgentObeysRobots(t *testing.T) {
	var mu sync.Mutex
	var agents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = w.Write([]byte("User-agent: newspaper-go\nDisallow: /blocked\n\nUser-agent: *\nDisallow:\n"))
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
	// Crawls check robots.txt, under newspaper-go.
	cfg := DefaultConfig()
	cfg.IgnoreRobotsTxt = false
	if err := newCollector(cfg).Visit(srv.URL + "/blocked"); !errors.Is(err, colly.ErrRobotsTxtBlocked) {
		t.Errorf("crawling a page robots.txt disallows for newspaper-go: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(agents) != 1 || !slices.Contains(BrowserUserAgents, agents[0]) {
		t.Errorf("page requests sent %q", agents)
	}
}
