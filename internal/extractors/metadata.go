// SPDX-License-Identifier: MIT

package extractors

import (
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/araddon/dateparse"

	"github.com/rangertaha/newspaper/internal/urls"
)

// Meta is the structured, non-body information recovered from a page. The root
// package translates this into its public Metadata type.
type Meta struct {
	Title        string
	Authors      []string
	PublishDate  time.Time
	Description  string
	MetaKeywords []string
	Language     string
	Canonical    string
	Favicon      string
	SiteName     string
	Tags         []string
}

// ExtractMetadata recovers structured fields from doc. For each field it tries
// sources from most reliable to least and takes the first hit — see
// docs/metadata.md. pageURL resolves relative links.
func ExtractMetadata(doc *goquery.Document, pageURL string) Meta {
	m := Meta{
		Title:        extractTitle(doc),
		Authors:      extractAuthors(doc),
		PublishDate:  extractDate(doc, pageURL),
		Description:  firstMeta(doc, "og:description", "twitter:description", "description"),
		MetaKeywords: splitCSV(firstMeta(doc, "keywords", "news_keywords")),
		Language:     extractLanguage(doc),
		Canonical:    extractCanonical(doc, pageURL),
		Favicon:      extractFavicon(doc, pageURL),
		SiteName:     firstMeta(doc, "og:site_name", "application-name"),
		Tags:         extractTags(doc),
	}
	return m
}

// extractTitle: og:title → twitter:title → cleaned <title> → first <h1>.
func extractTitle(doc *goquery.Document) string {
	if t := firstMeta(doc, "og:title", "twitter:title"); t != "" {
		return NormalizeWS(t)
	}
	if t := strings.TrimSpace(doc.Find("title").First().Text()); t != "" {
		return cleanTitle(t)
	}
	return NormalizeWS(doc.Find("h1").First().Text())
}

// titleSeparators split a "<headline> <sep> <site>" page title.
var titleSeparators = []string{" | ", " - ", " — ", " – ", " :: ", " » ", " • "}

// cleanTitle drops the site-name half of a "Story | Site" style <title>.
func cleanTitle(title string) string {
	title = NormalizeWS(title)
	for _, sep := range titleSeparators {
		if i := strings.LastIndex(title, sep); i > 0 {
			left := strings.TrimSpace(title[:i])
			right := strings.TrimSpace(title[i+len(sep):])
			// Keep the longer side — the headline is usually longer than the
			// site name.
			if len(left) >= len(right) {
				return left
			}
			return right
		}
	}
	return title
}

// extractAuthors: meta author tags → rel/byline elements. Deduplicated.
func extractAuthors(doc *goquery.Document) []string {
	seen := map[string]struct{}{}
	var authors []string
	add := func(name string) {
		for _, a := range splitAuthors(name) {
			key := strings.ToLower(a)
			if _, ok := seen[key]; ok || a == "" {
				continue
			}
			seen[key] = struct{}{}
			authors = append(authors, a)
		}
	}

	if v := firstMeta(doc, "author", "article:author", "parsely-author", "sailthru.author"); v != "" {
		add(v)
	}
	doc.Find(`[rel="author"], .author, .byline, [itemprop="author"]`).Each(func(_ int, s *goquery.Selection) {
		add(s.Text())
	})
	return authors
}

// splitAuthors normalizes a byline into individual names.
func splitAuthors(s string) []string {
	s = NormalizeWS(s)
	// Strip a leading "By ".
	if len(s) >= 3 && strings.EqualFold(s[:3], "by ") {
		s = s[3:]
	}
	// Split on common conjunctions/separators.
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == '/'
	})
	var out []string
	for _, f := range fields {
		for _, part := range strings.Split(f, " and ") {
			part = strings.TrimSpace(part)
			// Reject obviously non-name noise (too long, digits).
			if part == "" || len(part) > 60 || strings.ContainsAny(part, "0123456789@") {
				continue
			}
			out = append(out, part)
		}
	}
	return out
}

// extractDate: article:published_time → <time datetime> → itemprop datePublished
// → date in URL. Permissively parsed.
func extractDate(doc *goquery.Document, pageURL string) time.Time {
	candidates := []string{
		firstMeta(doc, "article:published_time", "datePublished", "og:published_time",
			"parsely-pub-date", "sailthru.date", "date"),
		attrOf(doc, "time[datetime]", "datetime"),
		attrOf(doc, `[itemprop="datePublished"]`, "content"),
		doc.Find(`[itemprop="datePublished"]`).First().Text(),
	}
	for _, c := range candidates {
		if t, ok := parseTime(c); ok {
			return t
		}
	}
	// Last resort: a date embedded in the URL path.
	if t, ok := parseTime(dateFromURL(pageURL)); ok {
		return t
	}
	return time.Time{}
}

func parseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := dateparse.ParseAny(s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func dateFromURL(pageURL string) string {
	if m := urlDateRe.FindStringSubmatch(pageURL); m != nil {
		return m[1] + "-" + m[2] + "-" + m[3]
	}
	return ""
}

func extractLanguage(doc *goquery.Document) string {
	if v, ok := doc.Find("html").First().Attr("lang"); ok && v != "" {
		return normalizeLangAttr(v)
	}
	if v := firstMeta(doc, "og:locale", "content-language"); v != "" {
		return normalizeLangAttr(v)
	}
	return ""
}

func normalizeLangAttr(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if i := strings.IndexAny(v, "-_"); i > 0 {
		v = v[:i]
	}
	return v
}

func extractCanonical(doc *goquery.Document, pageURL string) string {
	if href, ok := doc.Find(`link[rel="canonical"]`).First().Attr("href"); ok {
		return urls.Resolve(pageURL, href)
	}
	if v := firstMeta(doc, "og:url"); v != "" {
		return urls.Resolve(pageURL, v)
	}
	return pageURL
}

func extractFavicon(doc *goquery.Document, pageURL string) string {
	var href string
	doc.Find(`link[rel~="icon"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if h, ok := s.Attr("href"); ok && h != "" {
			href = h
			return false
		}
		return true
	})
	if href == "" {
		return ""
	}
	return urls.Resolve(pageURL, href)
}

func extractTags(doc *goquery.Document) []string {
	seen := map[string]struct{}{}
	var tags []string
	doc.Find(`meta[property="article:tag"]`).Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("content"); ok {
			v = strings.TrimSpace(v)
			key := strings.ToLower(v)
			if _, dup := seen[key]; v != "" && !dup {
				seen[key] = struct{}{}
				tags = append(tags, v)
			}
		}
	})
	return tags
}
