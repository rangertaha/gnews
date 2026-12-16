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

	// A backfill reads a site's archive: many more files and links.
	maxBackfillSitemaps = 150
	maxBackfillLinks    = 50000
	maxBackfillChildren = 100 // children taken from one sitemap index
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
// links they date within opts.MaxAge (48 hours when 0), or in a backfill's
// window, newest first. News-sitemap entries count as articles; others
// must look like one.
func (s *Source) sitemapItems(home string, onSite func(string) bool, isArticle func(string) bool, opts BuildOptions) []feedItem {
	maxAge := opts.MaxAge
	if maxAge <= 0 {
		maxAge = sitemapAge
	}
	cutoff, upper := time.Now().Add(-maxAge), time.Now().Add(24*time.Hour)
	readMax, linkMax := maxSitemaps, maxSitemapLinks
	backfill := opts.backfill()
	if backfill {
		cutoff, upper = opts.window()
		readMax, linkMax = maxBackfillSitemaps, maxBackfillLinks
	}
	section := sitemapSection(s.URL)
	queue := []string{}
	if r, err := newFetcherFor(s.cfg, "robots").fetch(urls.Resolve(home, "/robots.txt")); err == nil && r.StatusCode < 400 {
		for _, m := range sitemapLine.FindAllStringSubmatch(r.HTML, -1) {
			queue = append(queue, m[1])
		}
	}
	// News sitemaps first, the crawled section's before the others': a
	// site can list dozens, and only maxSitemaps are read.
	slices.SortStableFunc(queue, func(a, b string) int { return sitemapScore(b, section) - sitemapScore(a, section) })
	if len(queue) == 0 {
		// robots.txt lists none: the usual places, news sitemaps first
		// (Yoast and Rank Math, then two common hand-made names).
		for _, p := range guessedSitemaps {
			queue = append(queue, urls.Resolve(home, p))
		}
	}

	var items []feedItem
	seen := map[string]bool{}
	for read := 0; len(queue) > 0 && read < readMax; {
		u := queue[0]
		queue = queue[1:]
		if seen[u] || strings.HasSuffix(strings.ToLower(u), ".gz") || !onSite(u) {
			continue
		}
		if low := sitemapPath(u); !strings.Contains(low, "news") && (notStories.MatchString(low) || datedBefore(low, cutoff) || datedAfter(low, upper)) {
			continue // lists authors, tags, sections, or stories outside the window
		}
		if !backfill && len(s.NewsSitemaps) > 0 && !strings.Contains(sitemapPath(u), "news") {
			// A news sitemap already dated the recent stories: the others
			// list older ones.
			continue
		}
		seen[u] = true
		read++
		r, err := newFetcherFor(s.cfg, "sitemap").fetch(u)
		if err != nil || r.StatusCode >= 400 {
			continue
		}
		var doc sitemapDoc
		if xml.Unmarshal([]byte(r.HTML), &doc) != nil {
			continue
		}
		if doc.XMLName.Local == "sitemapindex" {
			// Its chosen children next, before the other sitemaps listed.
			queue = append(pickSitemaps(doc, cutoff, upper, section, backfill), queue...)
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
			if date.IsZero() || date.Before(cutoff) || !date.Before(upper) || (!news && !isArticle(link)) {
				continue
			}
			if d, ok := urlDate(link); ok && (d.AddDate(0, 0, 1).Before(cutoff) || !d.Before(upper)) {
				// The link is dated: a lastmod in the window only means a
				// story from outside it was touched.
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
	if len(items) > linkMax {
		items = items[:linkMax]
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
	if strings.Contains(sitemapPath(u), "news") {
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

// sitemapPeriod returns the month or day a sitemap's name dates it to, as
// [start, end); ok is false when the name holds no date.
func sitemapPeriod(name string) (start, end time.Time, ok bool) {
	for _, d := range sitemapNameDates {
		m := d.re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		t, err := time.Parse(d.layout, strings.Join(m[1:], "-"))
		if err != nil {
			continue
		}
		if d.layout == "2006-01-02" || d.layout == "02-01-2006" {
			return t, t.AddDate(0, 0, 1), true
		}
		return t, t.AddDate(0, 1, 0), true
	}
	return time.Time{}, time.Time{}, false
}

// datedBefore reports whether a sitemap's name dates it to a month (or
// day) wholly before cutoff.
func datedBefore(name string, cutoff time.Time) bool {
	_, end, ok := sitemapPeriod(name)
	return ok && !end.After(cutoff) // a period ending at cutoff holds nothing after it
}

// datedAfter reports whether a sitemap's name dates it to a month (or day)
// starting at or after upper.
func datedAfter(name string, upper time.Time) bool {
	start, _, ok := sitemapPeriod(name)
	return ok && !start.Before(upper)
}

// pickSitemaps chooses the child sitemaps of an index worth reading: news
// ones and those changed since cutoff (or named for this month), newest
// first. In a backfill, the children named for a period in [cutoff, upper),
// or changed since cutoff, or undated, up to maxBackfillChildren.
func pickSitemaps(doc sitemapDoc, cutoff, upper time.Time, section string, backfill bool) []string {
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
		low := sitemapPath(loc)
		mod := sitemapDate(sm.LastMod)
		rank := 0
		switch {
		case mediaFeed(loc, ""):
			continue // video and image sitemaps list no stories
		case notStories.MatchString(low):
			continue // authors, sections, tags, elections: no new stories
		case datedBefore(low, cutoff) || datedAfter(low, upper):
			continue // named for a month or day outside the window
		case backfill:
			// The archive: a child named for the window first, then one
			// changed since its start, then an undated one, which may hold
			// anything. A child last changed before the window holds none.
			_, _, named := sitemapPeriod(low)
			switch {
			case named:
				rank = 3
			case !mod.IsZero() && mod.Before(cutoff):
				continue
			case !mod.IsZero():
				rank = 2
			default:
				rank = 1
			}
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
	take := 6
	if backfill {
		take = maxBackfillChildren
	}
	out := make([]string, 0, min(len(kids), take))
	for _, k := range kids[:min(len(kids), take)] {
		out = append(out, k.loc)
	}
	return out
}

// sitemapPath is a sitemap URL's path and query, lowercased: what its name
// says about it. The host is left out, so that a site called euronews.com
// does not make all its sitemaps look like news sitemaps.
func sitemapPath(u string) string {
	if p, err := url.Parse(strings.TrimSpace(u)); err == nil && p.Host != "" {
		return strings.ToLower(p.RequestURI())
	}
	return strings.ToLower(u)
}

// guessedSitemaps are tried, in order, on a site whose robots.txt lists no
// sitemap.
var guessedSitemaps = []string{"/news-sitemap.xml", "/sitemap-google-news.xml", "/sitemap_news.xml", "/sitemap.xml"}
