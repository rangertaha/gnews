// SPDX-License-Identifier: MIT

package newspaper

import (
	"sort"
	"strings"
	"sync"

	"github.com/gocolly/colly/v2"
	"github.com/mmcdole/gofeed"

	"github.com/rangertaha/newspaper/internal/urls"
)

// Source represents a news *site* (as opposed to a single Article) and discovers
// what to read on it: its sections, its RSS/Atom feeds, and candidate article
// URLs. This mirrors newspaper3k's Source / newspaper.build. See docs/sources.md.
//
// Build crawls one level into the site using Colly (which gives concurrency,
// same-domain scoping, and optional robots.txt compliance), then enriches the
// article list from any feeds it finds.
type Source struct {
	// URL is the site's base/home URL.
	URL string `json:"url"`

	// Discovered during Build (sorted, de-duplicated).
	Categories []string `json:"categories"`
	Feeds      []string `json:"feeds"`
	Articles   []string `json:"articles"`

	cfg *Config
}

// NewSource creates a Source with the default configuration.
func NewSource(url string) *Source {
	return NewSourceWithConfig(url, DefaultConfig())
}

// NewSourceWithConfig creates a Source with a custom configuration. A nil cfg
// uses the defaults.
func NewSourceWithConfig(url string, cfg *Config) *Source {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	return &Source{URL: url, cfg: cfg}
}

// Build discovers categories, feeds, and article URLs for the site. It crawls
// the homepage and one level into each discovered section, classifying links
// with the configured URLClassifier, then parses any feeds for more articles.
func (s *Source) Build() error {
	host := strings.TrimPrefix(urls.Host(s.URL), "www.")

	c := colly.NewCollector(
		colly.UserAgent(s.cfg.UserAgent),
		colly.AllowedDomains(host, "www."+host),
		colly.MaxDepth(2),
		colly.Async(true),
	)
	c.SetRequestTimeout(s.cfg.RequestTimeout)
	c.IgnoreRobotsTxt = s.cfg.IgnoreRobotsTxt
	_ = c.Limit(&colly.LimitRule{DomainGlob: "*", Parallelism: max(1, s.cfg.MaxConcurrency)})

	var (
		mu       sync.Mutex
		feeds    = map[string]struct{}{}
		cats     = map[string]struct{}{}
		articles = map[string]struct{}{}
	)
	classifier := s.cfg.urlClassifier()

	// RSS/Atom feed declarations in the page head.
	c.OnHTML(`link[rel="alternate"]`, func(e *colly.HTMLElement) {
		typ := strings.ToLower(e.Attr("type"))
		if strings.Contains(typ, "rss") || strings.Contains(typ, "atom") || strings.Contains(typ, "xml") {
			if href := e.Request.AbsoluteURL(e.Attr("href")); href != "" {
				mu.Lock()
				feeds[href] = struct{}{}
				mu.Unlock()
			}
		}
	})

	// Anchor links: classify as article, section (crawl into), or ignore.
	c.OnHTML("a[href]", func(e *colly.HTMLElement) {
		href := e.Request.AbsoluteURL(e.Attr("href"))
		if href == "" || !urls.SameHost(href, s.URL) {
			return
		}
		href = urls.StripFragment(href)

		switch {
		case classifier.IsArticle(href):
			mu.Lock()
			articles[href] = struct{}{}
			mu.Unlock()
		case urls.IsSection(href):
			mu.Lock()
			_, seen := cats[href]
			if !seen {
				cats[href] = struct{}{}
			}
			mu.Unlock()
			if !seen {
				_ = e.Request.Visit(href) // crawl one level into the section
			}
		}
	})

	if err := c.Visit(s.URL); err != nil {
		return err
	}
	c.Wait()

	// Enrich the article list from discovered feeds.
	s.Feeds = sortedKeys(feeds)
	parser := gofeed.NewParser()
	for _, f := range s.Feeds {
		feed, err := parser.ParseURL(f)
		if err != nil {
			continue // a broken feed should not fail the whole crawl
		}
		for _, item := range feed.Items {
			if item.Link != "" {
				articles[urls.StripFragment(item.Link)] = struct{}{}
			}
		}
	}

	s.Categories = sortedKeys(cats)
	s.Articles = sortedKeys(articles)
	return nil
}

// ArticleList returns up to limit discovered article URLs (all of them when
// limit <= 0).
func (s *Source) ArticleList(limit int) []string {
	if limit <= 0 || limit >= len(s.Articles) {
		return s.Articles
	}
	return s.Articles[:limit]
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
