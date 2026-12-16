// SPDX-License-Identifier: MIT

package newspaper

import (
	"encoding/xml"
	"net/url"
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
	section := sitemapSection(s.URL)
	queue := []string{}
	if r, err := newFetcher(s.cfg).fetch(urls.Resolve(home, "/robots.txt")); err == nil && r.StatusCode < 400 {
		for _, m := range sitemapLine.FindAllStringSubmatch(r.HTML, -1) {
			queue = append(queue, m[1])
		}
	}
	// News sitemaps first, the crawled section's before the others': a
	// site can list dozens, and only maxSitemaps are read.
	slices.SortStableFunc(queue, func(a, b string) int { return sitemapScore(b, section) - sitemapScore(a, section) })
	if len(queue) == 0 {
		// robots.txt lists none: the usual places.
		queue = append(queue, urls.Resolve(home, "/news-sitemap.xml"), urls.Resolve(home, "/sitemap.xml"))
	}

	var items []feedItem
	seen := map[string]bool{}
	for read := 0; len(queue) > 0 && read < maxSitemaps; {
		u := queue[0]
		queue = queue[1:]
		if seen[u] || strings.HasSuffix(strings.ToLower(u), ".gz") || !onSite(u) {
			continue
		}
		if low := strings.ToLower(u); !strings.Contains(low, "news") && (notStories.MatchString(low) || datedBefore(low, cutoff)) {
			continue // lists authors, tags, sections, or an earlier month's stories
		}
		if len(s.NewsSitemaps) > 0 && !strings.Contains(strings.ToLower(u), "news") {
			// A news sitemap already dated the recent stories: the others
			// list older ones.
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
			// Its chosen children next, before the other sitemaps listed.
			queue = append(pickSitemaps(doc, cutoff, section), queue...)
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
			if d, ok := urlDate(link); ok && d.AddDate(0, 0, 1).Before(cutoff) {
				// The link is dated: a recent lastmod only means an old story
				// was touched.
				continue
			}
			items = append(items, feedItem{link: link, date: date, title: strings.TrimSpace(e.News.Title)})
		}
		if newsFile {
			s.NewsSitemaps = append(s.NewsSitemaps, u)
		}
	}
	if section != "" && slices.ContainsFunc(s.NewsSitemaps, func(u string) bool { return strings.Contains(strings.ToLower(u), section) }) {
		// The crawled section has its own news sitemaps: keep only those
		// (dw.com/en's, not dw.com/de's).
		s.NewsSitemaps = slices.DeleteFunc(s.NewsSitemaps, func(u string) bool { return !strings.Contains(strings.ToLower(u), section) })
	}
	slices.SortStableFunc(items, func(a, b feedItem) int { return b.date.Compare(a.date) })
	if len(items) > maxSitemapLinks {
		items = items[:maxSitemapLinks]
	}
	return items
}

// sitemapSection is the marker of the crawled section in sitemap URLs:
// "/en/" for https://www.dw.com/en; "" for a site's homepage.
func sitemapSection(siteURL string) string {
	u, err := url.Parse(siteURL)
	if err != nil {
		return ""
	}
	seg, _, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	if seg == "" {
		return ""
	}
	return "/" + strings.ToLower(seg) + "/"
}

// sitemapScore ranks a sitemap robots.txt lists: news ones first, then the
// crawled section's.
func sitemapScore(u, section string) int {
	low := strings.ToLower(u)
	n := 0
	if mediaFeed(u, "") {
		return -3 // a video or image sitemap: read last
	}
	if strings.Contains(low, "news") {
		n += 2
	}
	if section != "" && strings.Contains(low, section) {
		n++
	}
	return n
}

// notStories matches the names of sitemaps that list pages, not stories.
var notStories = regexp.MustCompile(`(^|[/_.-])(authors?|sections?|tags?|topics?|categor(y|ies)|elections?|people|pages|static|shows?|podcasts?)([/_.-]|$)`)

// sitemapNameDate finds the date a sitemap is named for: 2026-12-14,
// 14-12-2026, 2026-12, 202612, or 2026/12. Day is 1 when only a month is
// given; ok is false when there is none.
var sitemapNameDates = []struct {
	re     *regexp.Regexp
	layout string
}{
	{regexp.MustCompile(`(20\d\d)[-_/](\d\d)[-_/](\d\d)`), "2006-01-02"},
	{regexp.MustCompile(`(\d\d)[-_/](\d\d)[-_/](20\d\d)`), "02-01-2006"},
	{regexp.MustCompile(`(20\d\d)[-_/](\d\d)(?:[^\d]|$)`), "2006-01"},
	{regexp.MustCompile(`(?:[^\d]|^)(20\d\d)(\d\d)(?:[^\d]|$)`), "2006-01"},
}

// urlDayPath finds the publication day many sites put in story URLs:
// /2026/12/09/ or /2026-12-09/.
var urlDayPath = regexp.MustCompile(`/(20\d\d)[/-](\d\d)[/-](\d\d)(?:/|-|_|$)`)

// urlDate returns the day a story URL names, if it names one.
func urlDate(u string) (time.Time, bool) {
	m := urlDayPath.FindStringSubmatch(u)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", m[1]+"-"+m[2]+"-"+m[3])
	return t, err == nil
}

// datedBefore reports whether a sitemap's name dates it to a month (or
// day) wholly before cutoff.
func datedBefore(name string, cutoff time.Time) bool {
	for _, d := range sitemapNameDates {
		m := d.re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		t, err := time.Parse(d.layout, strings.Join(m[1:], "-"))
		if err != nil {
			continue
		}
		end := t.AddDate(0, 1, 0) // the month's end
		if d.layout == "2006-01-02" || d.layout == "02-01-2006" {
			end = t.AddDate(0, 0, 1)
		}
		return end.Before(cutoff)
	}
	return false
}

// pickSitemaps chooses the child sitemaps of an index worth reading: news
// ones and those changed since cutoff (or named for this month), newest
// first.
func pickSitemaps(doc sitemapDoc, cutoff time.Time, section string) []string {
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
		case mediaFeed(loc, ""):
			continue // video and image sitemaps list no stories
		case notStories.MatchString(low):
			continue // authors, sections, tags, elections: no new stories
		case datedBefore(low, cutoff):
			continue // named for an earlier month or day
		case strings.Contains(low, "news"):
			rank = 3
		case !mod.IsZero() && !mod.Before(cutoff):
			rank = 2
		case slices.ContainsFunc(month, func(m string) bool { return strings.Contains(low, m) }):
			rank = 1
		default:
			continue
		}
		rank *= 2
		if section != "" && strings.Contains(low, section) {
			rank++ // the crawled section's own, e.g. /en/news-sitemap.xml for dw.com/en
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
