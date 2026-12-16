// SPDX-License-Identifier: MIT

// Package urls contains small URL utilities shared by extraction and crawling:
// resolving relative links to absolute, comparing hosts, and the heuristic that
// decides whether a link points at an article.
//
// The article heuristic is deliberately a per-URL classifier (not a sequence
// model): the links discovered on a page have no meaningful order, so we judge
// each on its own shape: a date in the path, a long hyphenated slug, and the
// absence of section/tag/pagination markers.
package urls

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Resolve turns a possibly-relative ref into an absolute URL against base. If
// either cannot be parsed it returns ref unchanged.
func Resolve(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// Host returns the lowercase host of rawURL (without port), or "".
func Host(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// SameHost reports whether a and b share a registrable host, treating a leading
// "www." as insignificant.
func SameHost(a, b string) bool {
	ha := strings.TrimPrefix(Host(a), "www.")
	hb := strings.TrimPrefix(Host(b), "www.")
	return ha != "" && ha == hb
}

// datePathRe matches a /YYYY/MM/ or /YYYY/MM/DD/ segment, a strong article cue.
var datePathRe = regexp.MustCompile(`/(19|20)\d{2}/\d{1,2}(/\d{1,2})?/`)

// nonArticleSegments are path segments that indicate a listing/section page
// rather than a single article.
var nonArticleSegments = map[string]struct{}{
	"tag": {}, "tags": {}, "category": {}, "categories": {}, "topic": {},
	"topics": {}, "author": {}, "authors": {}, "section": {}, "sections": {},
	"page": {}, "search": {}, "about": {}, "contact": {}, "privacy": {},
	"terms": {}, "login": {}, "register": {}, "subscribe": {}, "feed": {},
	"rss": {}, "sitemap": {},
}

// IsArticle applies a shape heuristic to decide whether rawURL is a single
// article. It errs toward precision: a clear article cue (date path or a long
// slug) is required, and any listing-page marker disqualifies the URL.
func IsArticle(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	path := strings.Trim(u.Path, "/")
	if path == "" {
		return false // homepage
	}

	segments := strings.Split(path, "/")
	last := segments[len(segments)-1]

	// Disqualify obvious listing/utility pages.
	for _, seg := range segments {
		if _, bad := nonArticleSegments[strings.ToLower(seg)]; bad {
			return false
		}
	}
	// A bare file like sitemap.xml / feed.xml is not an article.
	if strings.HasSuffix(last, ".xml") || strings.HasSuffix(last, ".json") {
		return false
	}

	// Strong cue: a date in the path.
	if datePathRe.MatchString(u.Path) {
		return true
	}

	// Heuristic cue: a long, hyphenated slug (a human-readable headline).
	slug := strings.TrimSuffix(last, ".html")
	if strings.Count(slug, "-") >= 2 && len(slug) >= 12 {
		return true
	}
	// Or a trailing numeric story id of reasonable length.
	if isNumericID(last) {
		return true
	}
	return false
}

// IsSection reports whether rawURL looks like a top-level site section/category
// page: a single short alphabetic path segment (e.g. /world, /sports).
func IsSection(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	path := strings.Trim(u.Path, "/")
	if path == "" {
		return false
	}
	segments := strings.Split(path, "/")
	if len(segments) != 1 {
		return false
	}
	seg := segments[0]
	if _, bad := nonArticleSegments[strings.ToLower(seg)]; bad {
		return false
	}
	if len(seg) < 2 || len(seg) > 20 {
		return false
	}
	for _, r := range seg {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// StripFragment removes the #fragment from a URL, leaving scheme/host/path/query.
func StripFragment(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.Fragment = ""
	return u.String()
}

func isNumericID(s string) bool {
	s = strings.TrimSuffix(s, ".html")
	if len(s) < 5 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

var (
	urlDateSlash = regexp.MustCompile(`/((?:19|20)\d{2})/(\d{1,2}|jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)/(\d{1,2})(?:/|$|[-_.])`)
	urlDateDash  = regexp.MustCompile(`(?:^|[/_.-])((?:19|20)\d{2})-(\d{2})-(\d{2})(?:$|[/_.-])`)
	urlDateRun   = regexp.MustCompile(`(?:^|[/_-])((?:19|20)\d{2})(\d{2})(\d{2})(?:$|[/_.-])`)
	monthNames   = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
		"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
)

// Date returns the publication date a news URL's path carries, such as
// /2026/12/15/, /2026/dec/15/, 2026-12-15 or 20261215, or the zero time.
func Date(rawURL string) time.Time {
	u, err := url.Parse(rawURL)
	if err != nil {
		return time.Time{}
	}
	path := strings.ToLower(u.Path)
	for _, re := range []*regexp.Regexp{urlDateSlash, urlDateDash, urlDateRun} {
		m := re.FindStringSubmatch(path)
		if m == nil {
			continue
		}
		y, _ := strconv.Atoi(m[1])
		mo, ok := monthNames[m[2]]
		if !ok {
			mo, _ = strconv.Atoi(m[2])
		}
		d, _ := strconv.Atoi(m[3])
		if mo < 1 || mo > 12 || d < 1 || d > 31 {
			continue
		}
		t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
		if t.Day() != d || t.After(time.Now().AddDate(0, 0, 2)) {
			continue
		}
		return t
	}
	return time.Time{}
}
