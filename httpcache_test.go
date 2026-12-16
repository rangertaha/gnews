// SPDX-License-Identifier: MIT

package newspaper

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPCache(t *testing.T) {
	var full, notModified atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fresh":
			w.Header().Set("Cache-Control", "max-age=60")
		case "/secret":
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("If-None-Match") == `"v1"` {
			notModified.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full.Add(1)
		_, _ = io.WriteString(w, "body of "+r.URL.Path)
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.HTTPCacheDir = t.TempDir()
	now := time.Now()
	tr := newCacheTransport(http.DefaultTransport, cfg).(*cacheTransport)
	tr.now = func() time.Time { return now }
	c := &http.Client{Transport: tr}
	get := func(path string) (string, string) {
		t.Helper()
		resp, err := c.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return string(b), resp.Header.Get("X-Newspaper-Cache")
	}

	// A page without max-age is revalidated every time: one full body,
	// then 304s served from disk.
	if b, how := get("/page"); b != "body of /page" || how != "" {
		t.Fatalf("first fetch: %q %q", b, how)
	}
	if b, how := get("/page"); b != "body of /page" || how != "REVALIDATED" || notModified.Load() != 1 {
		t.Fatalf("second fetch: %q %q (304s %d)", b, how, notModified.Load())
	}
	// max-age=60: served without a request within the minute, revalidated
	// after it.
	get("/fresh")
	before := full.Load() + notModified.Load()
	if b, how := get("/fresh"); b != "body of /fresh" || how != "HIT" || full.Load()+notModified.Load() != before {
		t.Fatalf("fresh fetch: %q %q", b, how)
	}
	now = now.Add(2 * time.Minute)
	if _, how := get("/fresh"); how != "REVALIDATED" {
		t.Errorf("stale fetch: %q", how)
	}
	// no-store is never kept.
	get("/secret")
	if b, how := get("/secret"); b != "body of /secret" || how != "" {
		t.Errorf("no-store fetch: %q %q", b, how)
	}
	// Off: requests go straight through.
	cfg.HTTPCache = new(false)
	if _, ok := newCacheTransport(http.DefaultTransport, cfg).(*cacheTransport); ok {
		t.Error("cache on with HTTPCache false")
	}
}

// A body over the size limit is passed through whole and not cached.
func TestHTTPCacheOversized(t *testing.T) {
	big := strings.Repeat("x", 3000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, big)
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.HTTPCacheDir = t.TempDir()
	cfg.MaxBytes = 1000
	tr := newCacheTransport(http.DefaultTransport, cfg).(*cacheTransport)
	resp, err := (&http.Client{Transport: tr}).Get(srv.URL + "/big")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if len(b) != len(big) {
		t.Errorf("got %d bytes, want %d", len(b), len(big))
	}
	if _, _, ok := tr.load(srv.URL + "/big"); ok {
		t.Error("an oversized body was cached")
	}
}

// A 404 is remembered for notFoundTTL, past the cap on pages' freshness.
func TestHTTPCacheRemembersNotFound(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.HTTPCacheDir = t.TempDir()
	now := time.Now()
	tr := newCacheTransport(http.DefaultTransport, cfg).(*cacheTransport)
	tr.now = func() time.Time { return now }
	c := &http.Client{Transport: tr}
	status := func() (int, string) {
		t.Helper()
		resp, err := c.Get(srv.URL + "/feed")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("X-Newspaper-Cache")
	}
	if code, how := status(); code != http.StatusNotFound || how != "" {
		t.Fatalf("first: %d %q", code, how)
	}
	now = now.Add(2 * time.Hour) // past HTTPCacheMaxTTL (an hour)
	if code, how := status(); code != http.StatusNotFound || how != "HIT" || asked.Load() != 1 {
		t.Fatalf("second: %d %q, asked %d", code, how, asked.Load())
	}
	now = now.Add(notFoundTTL)
	if status(); asked.Load() != 2 {
		t.Errorf("after notFoundTTL, asked %d", asked.Load())
	}
}

// A site's start page that once answered 404 (an outage, a rate limit
// dressed as a 404) is asked again on the next build, not served from the
// remembered 404.
func TestHomepageSkipsRememberedNotFound(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		if down.Load() {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`<html><body><a href="/2026/12/16/story-one">Story one</a></body></html>`))
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.HTTPCacheDir = t.TempDir()
	if err := NewSourceWithConfig(srv.URL, cfg).BuildWith(BuildOptions{OnlyHomepage: true}); err == nil {
		t.Fatal("first build: want the 404")
	}
	down.Store(false)
	if err := NewSourceWithConfig(srv.URL, cfg).BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
		t.Fatalf("second build: %v", err)
	}
	if asked.Load() != 2 {
		t.Errorf("homepage asked %d times, want 2", asked.Load())
	}
}
