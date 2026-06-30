// SPDX-License-Identifier: MIT

// Package urls contains small URL utilities shared by extraction and crawling:
// resolving relative links to absolute, comparing hosts, and the heuristic that
// decides whether a link points at an article.
//
// The article heuristic is deliberately a per-URL classifier (not a sequence
// model): the links discovered on a page have no meaningful order, so we judge
// each on its own shape — a date in the path, a long hyphenated slug, and the
// absence of section/tag/pagination markers.
package urls

import (
	"net/url"
	"regexp"
	"strings"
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

// datePathRe matches a /YYYY/MM/ or /YYYY/MM/DD/ segment — a strong article cue.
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
