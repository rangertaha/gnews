// SPDX-License-Identifier: MIT

package newspaper

import (
	"encoding/xml"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rangertaha/newspaper/internal/urls"
)

// Sitemaps: robots.txt lists a site's sitemaps, and news sitemaps list the
// articles it published in the last two days with their dates. A Source
// build reads them alongside the homepage and feeds.

const (
	maxSitemaps     = 12   // sitemap files read per build
	maxSitemapLinks = 1000 // article links taken from them per build
	sitemapAge      = 48 * time.Hour
)

var sitemapLine = regexp.MustCompile(`(?im)^\s*sitemap:\s*(\S+)`)

type sitemapDoc struct {
	XMLName  xml.Name
	Sitemaps []struct {
		Loc     string `xml:"loc"`
		LastMod string `xml:"lastmod"`
	} `xml:"sitemap"`
	URLs []struct {
		Loc     string `xml:"loc"`
		LastMod string `xml:"lastmod"`
		News    struct {
			Published string `xml:"publication_date"`
			Title     string `xml:"title"`
		} `xml:"news"`
	} `xml:"url"`
}

// sitemapDate parses the W3C datetime sitemaps use.
func sitemapDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// sitemapItems reads the sitemaps of the site at home (those robots.txt
// lists, and /sitemap.xml and /news-sitemap.xml) and returns the article
// links they date within maxAge (48 hours when maxAge is 0), newest first.
// News-sitemap entries count as articles; others must look like one.
func (s *Source) sitemapItems(home string, onSite func(string) bool, isArticle func(string) bool, maxAge time.Duration) []feedItem {
	if maxAge <= 0 {
		maxAge = sitemapAge
	}
	cutoff := time.Now().Add(-maxAge)
	queue := []string{}
	if r, err := newFetcher(s.cfg).fetch(urls.Resolve(home, "/robots.txt")); err == nil && r.StatusCode < 400 {
		for _, m := range sitemapLine.FindAllStringSubmatch(r.HTML, -1) {
			queue = append(queue, m[1])
		}
	}
	queue = append(queue, urls.Resolve(home, "/news-sitemap.xml"), urls.Resolve(home, "/sitemap.xml"))

	var items []feedItem
	seen := map[string]bool{}
	for read := 0; len(queue) > 0 && read < maxSitemaps; {
		u := queue[0]
		queue = queue[1:]
		if seen[u] || strings.HasSuffix(strings.ToLower(u), ".gz") || !onSite(u) {
			continue
		}
		seen[u] = true
		read++
		r, err := newFetcher(s.cfg).fetch(u)
		if err != nil || r.StatusCode >= 400 {
			continue
		}
		var doc sitemapDoc
		if xml.Unmarshal([]byte(r.HTML), &doc) != nil {
			continue
		}
		if doc.XMLName.Local == "sitemapindex" {
			queue = append(queue, pickSitemaps(doc, cutoff)...)
			continue
		}
		newsFile := false
		for _, e := range doc.URLs {
			if e.News.Published != "" {
				newsFile = true
			}
			link := strings.TrimSpace(e.Loc)
			if link == "" || !onSite(link) {
				continue
			}
			news := e.News.Published != ""
			date := sitemapDate(e.News.Published)
			if date.IsZero() {
				date = sitemapDate(e.LastMod)
			}
			if date.IsZero() || date.Before(cutoff) || (!news && !isArticle(link)) {
				continue
			}
			items = append(items, feedItem{link: link, date: date})
		}
		if newsFile {
			s.NewsSitemaps = append(s.NewsSitemaps, u)
		}
	}
	slices.SortStableFunc(items, func(a, b feedItem) int { return b.date.Compare(a.date) })
	if len(items) > maxSitemapLinks {
		items = items[:maxSitemapLinks]
	}
	return items
}

// pickSitemaps chooses the child sitemaps of an index worth reading: news
// ones and those changed since cutoff (or named for this month), newest
// first.
func pickSitemaps(doc sitemapDoc, cutoff time.Time) []string {
	now := time.Now()
	month := []string{now.Format("2006-01"), now.Format("2006/01"), now.Format("200601"),
		strings.ToLower(now.Format("January")) + "-" + strconv.Itoa(now.Year())}
	type child struct {
		loc  string
		rank int
		mod  time.Time
	}
	var kids []child
	for _, sm := range doc.Sitemaps {
		loc := strings.TrimSpace(sm.Loc)
		low := strings.ToLower(loc)
		mod := sitemapDate(sm.LastMod)
		rank := 0
		switch {
		case strings.Contains(low, "news"):
			rank = 3
		case !mod.IsZero() && !mod.Before(cutoff):
			rank = 2
		case slices.ContainsFunc(month, func(m string) bool { return strings.Contains(low, m) }):
			rank = 1
		default:
			continue
		}
		kids = append(kids, child{loc, rank, mod})
	}
	slices.SortStableFunc(kids, func(a, b child) int {
		if a.rank != b.rank {
			return b.rank - a.rank
		}
		return b.mod.Compare(a.mod)
	})
	out := make([]string, 0, min(len(kids), 6))
	for _, k := range kids[:min(len(kids), 6)] {
		out = append(out, k.loc)
	}
	return out
}
