// SPDX-License-Identifier: MIT

package newspaper

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/rangertaha/newspaper/internal/urls"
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

// probePageDOM is probePage on a parsed document, as Source.BuildWith reads
// pages: the reference the streaming reader is checked against.
func probePageDOM(page, pageURL, siteURL string, cfg *Config) *SiteProbe {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		return &SiteProbe{FinalURL: pageURL}
	}
	p := &SiteProbe{FinalURL: pageURL, Feeds: feedLinks(doc, pageURL)}
	classifier := cfg.urlClassifier()
	seen := map[string]bool{}
	doc.Find("a[href]").Each(func(_ int, e *goquery.Selection) {
		href := urls.Resolve(pageURL, e.AttrOr("href", ""))
		if href == "" || !urls.SameHost(href, siteURL) && !urls.SameHost(href, pageURL) {
			return
		}
		href = urls.Clean(href)
		if !seen[href] && classifier.IsArticle(href) {
			seen[href] = true
			p.Articles = append(p.Articles, href)
		}
	})
	slices.Sort(p.Feeds)
	p.Feeds = slices.Compact(p.Feeds)
	return p
}

// The streaming reader finds what a parsed document gives, including
// feeds declared in the head and linked from the page, relative links and
// links that differ only in a fragment.
func TestProbePageMatchesDOM(t *testing.T) {
	page := `<html><head><base href="/ignored/"><link rel="alternate" type="application/atom+xml" href="/atom.xml" title="News">
<link rel="alternate" type="application/rss+xml" href="https://site.example/podcast.rss" title="Podcast"></head><body>
<a href="/2026/12/16/storm-hits-the-coast-overnight">Storm</a><a href="2026/12/15/council-votes-on-the-new-budget-plan">Budget</a>
<a href="/2026/12/16/storm-hits-the-coast-overnight#top">Again</a><a href="/rss">RSS</a>
<A HREF="/2026/12/14/schools-reopen-after-the-winter-storm">Schools</A><a>no href</a>
<a href="https://other.example/2026/12/16/elsewhere-story-here">Off site</a></body></html>`
	cfg := DefaultConfig()
	got := probePage(page, "https://site.example/", "https://site.example/", cfg)
	want := probePageDOM(page, "https://site.example/", "https://site.example/", cfg)
	if !slices.Equal(got.Articles, want.Articles) || !slices.Equal(got.Feeds, want.Feeds) {
		t.Errorf("streaming %+v\ndocument  %+v", got, want)
	}
	if len(got.Articles) != 3 || len(got.Feeds) == 0 {
		t.Errorf("found %+v", got)
	}
}

// A site whose https fails its TLS handshake is probed over plain http,
// as a browser told the bare domain would find it.
func TestProbeSiteFallsBackToHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><a href="/2026/12/16/storm-hits-the-coast-overnight">Storm</a></body></html>`))
	}))
	defer srv.Close()
	// https:// to a plain HTTP server: the handshake fails.
	p, err := ProbeSite("https://"+strings.TrimPrefix(srv.URL, "http://"), DefaultConfig())
	if err != nil || len(p.Articles) != 1 || !strings.HasPrefix(p.FinalURL, "http://") {
		t.Fatalf("probe = %+v, %v; want the http homepage", p, err)
	}
}

func TestProbeErrorKinds(t *testing.T) {
	servfail := &net.DNSError{Err: "server misbehaving", Name: "a.example", IsTemporary: true}
	nx := &net.DNSError{Err: "no such host", Name: "a.example", IsNotFound: true}
	if !dnsTemporary(fmt.Errorf("get: %w", servfail)) || dnsTemporary(nx) {
		t.Error("dnsTemporary: SERVFAIL is temporary, NXDOMAIN is not")
	}
	if !tlsFailed(errors.New(`Get "https://a.example/": tls: first record does not look like a TLS handshake`)) ||
		!tlsFailed(errors.New("x509: certificate signed by unknown authority")) || tlsFailed(errors.New("connection refused")) {
		t.Error("tlsFailed")
	}
}
