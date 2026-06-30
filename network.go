// SPDX-License-Identifier: MIT

package newspaper

import (
	"fmt"

	"github.com/gocolly/colly/v2"
)

// fetcher performs the single network responsibility of the library: given a
// URL, return the page's raw HTML. Everything downstream (parsing, extraction,
// NLP) is pure and offline, which is what makes the library easy to unit-test —
// you can skip this stage entirely with Article.SetHTML.
//
// The implementation is built on Colly, so the same machinery powers both
// single-article downloads and whole-site crawling (see source.go), and we get
// User-Agent handling, body-size limits, timeouts, and optional robots.txt
// compliance for free.
//
// fetcher is the default Downloader. Callers can swap in their own by setting
// Config.Downloader (e.g. a cache, a fixture loader, or a headless browser).
type fetcher struct {
	cfg *Config
}

func newFetcher(cfg *Config) *fetcher { return &fetcher{cfg: cfg} }

// newCollector builds a Colly collector configured from cfg. We create a fresh
// collector per fetch so per-request response callbacks never collide across
// concurrent downloads.
func (f *fetcher) newCollector() *colly.Collector {
	c := colly.NewCollector(
		colly.UserAgent(f.cfg.UserAgent),
		colly.MaxBodySize(int(f.cfg.MaxBytes)),
	)
	c.SetRequestTimeout(f.cfg.RequestTimeout)
	c.IgnoreRobotsTxt = f.cfg.IgnoreRobotsTxt

	c.OnRequest(func(r *colly.Request) {
		r.Headers.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		r.Headers.Set("Accept-Language", "en-US,en;q=0.9")
		for k, v := range f.cfg.Headers {
			r.Headers.Set(k, v)
		}
	})
	return c
}

// Download fetches rawURL and returns the page HTML plus the final URL after any
// redirects (which matters for resolving relative links during parsing). It
// satisfies the Downloader interface.
func (f *fetcher) Download(rawURL string) (html, finalURL string, err error) {
	c := f.newCollector()

	var (
		body     string
		final    string
		fetchErr error
	)
	c.OnResponse(func(r *colly.Response) {
		body = string(r.Body)
		final = r.Request.URL.String()
	})
	c.OnError(func(_ *colly.Response, e error) {
		fetchErr = e
	})

	if err := c.Visit(rawURL); err != nil {
		return "", "", fmt.Errorf("fetch %s: %w", rawURL, err)
	}
	c.Wait()

	if fetchErr != nil {
		return "", "", fmt.Errorf("fetch %s: %w", rawURL, fetchErr)
	}
	if body == "" {
		return "", "", fmt.Errorf("fetch %s: empty response body", rawURL)
	}
	return body, final, nil
}
