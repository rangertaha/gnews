// SPDX-License-Identifier: MIT

package newspaper

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSkipNonArticlesStopsAfterHead(t *testing.T) {
	var served, sentAll atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		og := "website"
		if strings.HasPrefix(r.URL.Path, "/news/") {
			og = "article"
		}
		fmt.Fprintf(w, `<html><head><title>T</title><meta property="og:type" content="%s"></head><body>`, og)
		w.(http.Flusher).Flush()
		// The body comes slowly: a download that is not stopped reads it all.
		for range 20 {
			if _, err := fmt.Fprintf(w, "<p>%s</p>", strings.Repeat("Paragraph of the story. ", 400)); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
		fmt.Fprint(w, "</body></html>")
		sentAll.Add(1)
	}))
	t.Cleanup(srv.Close)

	cfg := DefaultConfig()
	cfg.SkipNonArticles = true
	on := true
	cfg.HTTPCache, cfg.HTTPCacheDir = &on, t.TempDir()

	a := NewArticleWithConfig(srv.URL+"/section/world", cfg)
	err := a.Download()
	if !errors.Is(err, ErrNotArticleHead) || !strings.Contains(err.Error(), "og:type website") {
		t.Fatalf("section page: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if sentAll.Load() != 0 {
		t.Error("the section page was downloaded whole")
	}

	// The cut page was not cached: fetched again without the check, it
	// comes whole from the site.
	cfg2 := cfg.Clone()
	cfg2.SkipNonArticles = false
	b := NewArticleWithConfig(srv.URL+"/section/world", cfg2)
	if err := b.Download(); err != nil || !strings.Contains(b.HTML, "</body>") || served.Load() != 2 {
		t.Fatalf("refetch: err %v, served %d", err, served.Load())
	}

	// An article is downloaded whole.
	c := NewArticleWithConfig(srv.URL+"/news/story", cfg)
	if err := c.Download(); err != nil || !strings.Contains(c.HTML, "</body>") {
		t.Fatalf("article: %v", err)
	}
}

func TestHeadRejects(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	on := &Config{SkipNonArticles: true}
	aged := &Config{MaxArticleAge: 72 * time.Hour}
	for _, c := range []struct {
		head string
		cfg  *Config
		want bool
	}{
		{`<meta property="og:type" content="website">`, on, true},
		{`<meta content="profile" property="og:type">`, on, true},
		{`<meta property="og:type" content="article">`, on, false},
		{`<meta property="og:type" content="video.other">`, on, false},
		{`<meta name="og:type" content="NewsArticle">`, on, false},
		{`<title>no og:type</title>`, on, false},
		{`<meta property="og:type" content="website">`, aged, false}, // that rule is off
		{`<meta property="article:published_time" content="2026-12-01T08:00:00Z">`, aged, true},
		{`<meta property="article:published_time" content="2026-12-15T08:00:00Z">`, aged, false},
	} {
		if got := headRejects(c.head, c.cfg, now) != ""; got != c.want {
			t.Errorf("%s: rejected %v, want %v", c.head, got, c.want)
		}
	}
}

// A head holding bytes whose lower case is longer (invalid UTF-8, "İ")
// must not throw the </head> offset past the end of what was read.
func TestHeadReaderNonASCII(t *testing.T) {
	head := "<html><head><title>" + strings.Repeat("\xc4\xb0\xff", 300) + "</title></HEAD><body>"
	var cut atomic.Pointer[string]
	r := &headReader{r: io.NopCloser(strings.NewReader(head + strings.Repeat("x", 5000))),
		h: headCheck{cfg: DefaultConfig(), cut: &cut}}
	if _, err := io.ReadAll(r); err != nil && !errors.Is(err, errHeadCut) {
		t.Fatal(err)
	}
	if got := indexFoldASCII([]byte("ab</HeAd>"), "</head>"); got != 2 {
		t.Errorf("indexFoldASCII = %d", got)
	}
	if got := indexFoldASCII([]byte("\xc4\xb0</head"), "</head>"); got != -1 {
		t.Errorf("partial match = %d", got)
	}
}

// A site whose bare domain sends to www, which goes through an ID service
// and back to itself (setting a cookie on the way), is downloaded, not
// refused as already visited (24heures.ca).
func TestRedirectBackToSameURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/start": // the bare domain, sending to www
			http.Redirect(w, r, "/", http.StatusMovedPermanently)
		case r.URL.Path == "/id":
			http.SetCookie(w, &http.Cookie{Name: "visitor", Value: "1", Path: "/"})
			http.Redirect(w, r, r.URL.Query().Get("next"), http.StatusFound)
		case r.Header.Get("Cookie") == "":
			http.Redirect(w, r, "/id?next="+r.URL.Path, http.StatusTemporaryRedirect)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html><head><title>Home</title></head><body><p>Front page</p></body></html>")
		}
	}))
	t.Cleanup(srv.Close)
	a := NewArticleWithConfig(srv.URL+"/start", DefaultConfig())
	if err := a.Download(); err != nil || !strings.Contains(a.HTML, "Front page") {
		t.Fatalf("download: %v", err)
	}
}
