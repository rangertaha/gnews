// SPDX-License-Identifier: MIT

package newspaper

import (
	"slices"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/rangertaha/newspaper/internal/urls"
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
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(toUTF8(r.HTML)))
	if err != nil {
		return nil, err
	}
	p := &SiteProbe{FinalURL: r.FinalURL, Feeds: feedLinks(doc, r.FinalURL)}
	classifier := cfg.urlClassifier()
	seen := map[string]bool{}
	doc.Find("a[href]").Each(func(_ int, e *goquery.Selection) {
		href := urls.Resolve(r.FinalURL, e.AttrOr("href", ""))
		if href == "" || !urls.SameHost(href, siteURL) && !urls.SameHost(href, r.FinalURL) {
			return
		}
		href = urls.Clean(href)
		if !seen[href] && classifier.IsArticle(href) {
			seen[href] = true
			p.Articles = append(p.Articles, href)
		}
	})
	slices.Sort(p.Feeds)
	return p, nil
}
