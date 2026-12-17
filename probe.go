// SPDX-License-Identifier: MIT

package newspaper

import (
	"slices"
	"strings"

	"github.com/rangertaha/newspaper/internal/urls"
	"golang.org/x/net/html"
)

// SiteProbe is what one look at a site's homepage says about it: that it
// answers, where it ends up after redirects, and what it links to.
type SiteProbe struct {
	FinalURL string   // the homepage after redirects
	Articles []string // links on it to articles on the site, as a crawl would take them
	Feeds    []string // feeds it declares
}

// ProbeSite fetches a site's homepage once, the way a crawl starts, and
// reads its article links and feeds without following any of them: a cheap
// first look to tell a live site from a dead one and to rank it before
// crawling it. An error means the site did not answer with a page.
func ProbeSite(siteURL string, cfg *Config) (*SiteProbe, error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	f := newFetcherFor(cfg, "homepage")
	r, err := f.fetch(siteURL)
	if err != nil {
		return nil, err
	}
	return probePage(toUTF8(r.HTML), r.FinalURL, siteURL, cfg), nil
}

// probePage reads a homepage's article links and feeds the way a crawl
// would (Source.BuildWith), streaming its tokens instead of building a
// document: a probe reads thousands of homepages, so only what it needs.
func probePage(page, pageURL, siteURL string, cfg *Config) *SiteProbe {
	p := &SiteProbe{FinalURL: pageURL}
	classifier := cfg.urlClassifier()
	seen := map[string]bool{}
	feedAnchors := 0
	z := html.NewTokenizer(strings.NewReader(page))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, more := z.TagName()
		isA, isLink := len(name) == 1 && name[0] == 'a', string(name) == "link"
		if !more || !isA && !isLink {
			continue
		}
		var href, rel, typ, title string
		for more {
			var k, v []byte
			k, v, more = z.TagAttr()
			switch string(k) {
			case "href":
				href = string(v)
			case "rel":
				rel = string(v)
			case "type":
				typ = strings.ToLower(string(v))
			case "title":
				title = string(v)
			}
		}
		u := urls.Resolve(pageURL, href)
		if u == "" {
			continue
		}
		if isLink {
			if rel == "alternate" && (strings.Contains(typ, "rss") || strings.Contains(typ, "atom") ||
				strings.Contains(typ, "xml") || strings.Contains(typ, "feed+json")) && !mediaFeed(u, title) {
				p.Feeds = append(p.Feeds, u)
			}
			continue
		}
		if feedAnchors < maxFeedAnchors && looksLikeFeed(u) && !mediaFeed(u, "") {
			p.Feeds = append(p.Feeds, urls.Clean(u))
			feedAnchors++
		}
		if !urls.SameHost(u, siteURL) && !urls.SameHost(u, pageURL) {
			continue
		}
		u = urls.Clean(u)
		if !seen[u] && classifier.IsArticle(u) {
			seen[u] = true
			p.Articles = append(p.Articles, u)
		}
	}
	slices.Sort(p.Feeds)
	p.Feeds = slices.Compact(p.Feeds)
	return p
}
