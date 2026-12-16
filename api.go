// SPDX-License-Identifier: MIT

package newspaper

import (
	"bufio"
	_ "embed"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/mmcdole/gofeed"
)

// This file holds the one-call conveniences that mirror newspaper4k's
// module-level functions: article(), build(), fulltext(), popular_urls(),
// hot() and mthreading.fetch_news().

// FetchArticle downloads and parses url in one call (newspaper.article in
// newspaper4k). NLP is not run; call a.NLP() for keywords and a summary.
func FetchArticle(url string, cfg *Config) (*Article, error) {
	a := NewArticleWithConfig(url, cfg)
	if err := a.Download(); err != nil {
		return a, err
	}
	return a, a.Parse()
}

// ParseArticle parses html as the page at url, without any network access.
func ParseArticle(url, html string, cfg *Config) (*Article, error) {
	a := NewArticleWithConfig(url, cfg)
	a.SetHTML(html)
	return a, a.Parse()
}

// Build creates a Source for url and builds it (newspaper.build).
func Build(url string, cfg *Config, opts BuildOptions) (*Source, error) {
	s := NewSourceWithConfig(url, cfg)
	return s, s.BuildWith(opts)
}

// Fulltext extracts only the article body from html: no title, authors, date,
// or network access.
func Fulltext(html, lang string) string {
	cfg := DefaultConfig()
	cfg.Language = lang
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return ""
	}
	if lang == "" {
		lang = cfg.metadataExtractor().Extract(doc, "").Language
	}
	r, err := cfg.contentExtractor().Extract(doc, lang, cfg)
	if err != nil {
		return ""
	}
	return r.Text
}

//go:embed resources/popular_sources.txt
var popularSources string

// PopularURLs returns the home pages of well-known news sites.
func PopularURLs() []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(popularSources))
	for sc.Scan() {
		if d := strings.TrimSpace(sc.Text()); d != "" && !strings.HasPrefix(d, "#") {
			out = append(out, "http://"+d)
		}
	}
	return out
}

// TrendingURL is the Google Trends feed Hot reads.
var TrendingURL = "https://trends.google.com/trending/rss?geo=US"

// Hot returns the currently trending Google search terms.
func Hot(cfg *Config) ([]string, error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	r, err := newFetcherFor(feedConfig(cfg), "search").fetch(TrendingURL)
	if err != nil {
		return nil, err
	}
	feed, err := gofeed.NewParser().ParseString(r.HTML)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(feed.Items))
	for _, it := range feed.Items {
		out = append(out, it.Title)
	}
	return out, nil
}

// FetchArticles downloads and parses urls concurrently, threads at a time, and
// returns one Article per URL in input order (mthreading.fetch_news). Articles
// that failed have DownloadState Failed and an empty body.
func FetchArticles(urls []string, cfg *Config, threads int) []*Article {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	out := make([]*Article, len(urls))
	idx := make([]int, len(urls))
	for i := range idx {
		idx[i] = i
	}
	parallel(threads, idx, func(i int) {
		out[i], _ = FetchArticle(urls[i], cfg)
	})
	return out
}

// BuildSources builds a Source for each URL concurrently, threads at a time.
// The second result holds each build's error (nil on success).
func BuildSources(urls []string, cfg *Config, threads int) ([]*Source, []error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	out := make([]*Source, len(urls))
	errs := make([]error, len(urls))
	idx := make([]int, len(urls))
	for i := range idx {
		idx[i] = i
	}
	parallel(threads, idx, func(i int) {
		out[i], errs[i] = Build(urls[i], cfg, BuildOptions{})
	})
	return out, errs
}

// feedConfig is cfg for reading a feed: feeds are meant for machines, so
// robots.txt rules do not apply to them.
func feedConfig(cfg *Config) *Config {
	c := cfg.Clone()
	c.IgnoreRobotsTxt = true
	return c
}
