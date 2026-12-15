// SPDX-License-Identifier: MIT

// Package testsite serves a small fake news site over HTTP for end-to-end
// tests: a homepage with sections and a feed, several articles, redirects, a
// meta refresh, a read-more teaser, an anti-bot error page, and a PDF.
package testsite

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Article paths served by the site.
const (
	TransitPath = "/2026/03/14/city-council-transit-plan"
	HarborPath  = "/2026/03/10/a-long-hyphenated-headline-story"
	SummitPath  = "/2026/03/12/global-summit-concludes-with-agreement"
	WirePath    = "/2026/03/15/feed-only-story-from-the-wire"
)

// New starts the site. testdata is the repository's testdata directory.
func New(t testing.TB, testdata string) *httptest.Server {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(testdata, name))
		if err != nil {
			t.Fatalf("testsite: %v", err)
		}
		return string(b)
	}
	article := read("article.html")
	variant := func(title, lead string) string {
		s := strings.ReplaceAll(article, "City Council Approves New Transit Plan", title)
		return strings.Replace(s, "The city council voted on Tuesday", lead, 1)
	}
	pages := map[string]string{
		"/":         read(filepath.Join("site", "index.html")),
		"/world":    read(filepath.Join("site", "world.html")),
		TransitPath: article,
		HarborPath:  variant("Harbor Cleanup Wins Federal Grant", "The harbor commission announced on Monday"),
		SummitPath:  variant("Global Summit Concludes With Agreement", "Delegates from forty nations agreed on Friday"),
		WirePath:    variant("Wire Story Arrives Through The Feed", "A wire report published on Sunday said"),
		"/refresh":  `<html><head><meta http-equiv="refresh" content="0; url=` + TransitPath + `"></head><body>Moved.</body></html>`,
		"/teaser": `<html><head><title>Teaser</title></head><body><p>Only the first lines of the story are here.</p>` +
			`<a class="read-more" href="` + TransitPath + `">Read the full story</a></body></html>`,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = fmt.Fprint(w, "User-agent: *\nDisallow: /private\n")
			return
		case "/feed.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>Example</title>`+
				`<item><title>Wire</title><link>http://%s%s</link></item>`+
				`<item><title>Transit</title><link>http://%s%s</link></item>`+
				`</channel></rss>`, r.Host, WirePath, r.Host, TransitPath)
			return
		case "/moved":
			http.Redirect(w, r, TransitPath, http.StatusMovedPermanently)
			return
		case "/blocked":
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `<html><body>Attention Required! | cloudflare</body></html>`)
			return
		case "/report.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = fmt.Fprint(w, "%PDF-1.4 binary")
			return
		case "/echo-headers":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<html><head><title>Headers</title></head><body><p>The server saw that the request came from the agent %s and that it carried the cookie %s and also the test header %s in it.</p></body></html>`,
				r.UserAgent(), r.Header.Get("Cookie"), r.Header.Get("X-Test"))
			return
		}
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
