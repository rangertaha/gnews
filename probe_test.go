// SPDX-License-Identifier: MIT

package newspaper

import (
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestProbeSite(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>News</title>
<link rel="alternate" type="application/rss+xml" href="/feed.xml"></head><body>
<a href="/2026/12/16/storm-hits-the-coast-overnight">Storm</a>
<a href="/2026/12/16/storm-hits-the-coast-overnight#comments">Comments</a>
<a href="/2026/12/15/council-votes-on-the-new-budget-plan">Budget</a>
<a href="/about">About</a><a href="https://other.example/2026/12/16/elsewhere-story-here">Off site</a>
</body></html>`))
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	p, err := ProbeSite(srv.URL, cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{srv.URL + "/2026/12/16/storm-hits-the-coast-overnight", srv.URL + "/2026/12/15/council-votes-on-the-new-budget-plan"}
	if !slices.Equal(p.Articles, want) {
		t.Errorf("articles = %v, want %v (on the site, once each)", p.Articles, want)
	}
	if !slices.Equal(p.Feeds, []string{srv.URL + "/feed.xml"}) {
		t.Errorf("feeds = %v", p.Feeds)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + l.Addr().String() + "/"
	_ = l.Close()
	if _, err := ProbeSite(dead, cfg); err == nil {
		t.Error("a site that does not answer: no error")
	}
}
