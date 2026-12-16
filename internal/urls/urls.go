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
	// A segment made only of site-furniture words is a utility page:
	// /data-privacy-settings/privacy-settings-en, /terms-of-use.
	for _, seg := range segments {
		if utilitySegment(seg) {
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
	if isSlug(last) {
		return true
	}
	// Or a trailing numeric story id of reasonable length.
	if isNumericID(last) {
		return true
	}
	if len(segments) >= 2 {
		prev := segments[len(segments)-2]
		// A headline slug followed by a prefixed story id:
		// /en/germany-votes/a-80229498 (DW).
		if prefixedIDRe.MatchString(last) && isSlug(prev) {
			return true
		}
		// A headline slug followed by a generic page name and an id in the
		// query: /US/storm-hits-coast/story?id=138941551 (ABC News).
		if _, generic := genericPages[strings.ToLower(last)]; generic && isSlug(prev) && queryID(u.Query()) {
			return true
		}
	}
	return false
}

// prefixedIDRe matches a story id with a short prefix: a-80229498, ar-123456.
var prefixedIDRe = regexp.MustCompile(`(?i)^[a-z]{1,10}[-_]\d{5,}$`)

// genericPages are last segments that name the page type, not the story.
var genericPages = map[string]struct{}{
	"story": {}, "article": {}, "index.html": {}, "index": {}, "content": {}, "news": {},
}

// utilityWords make up the names of pages every site has.
var utilityWords = map[string]struct{}{
	"privacy": {}, "cookie": {}, "cookies": {}, "settings": {}, "policy": {}, "data": {}, "terms": {},
	"of": {}, "use": {}, "service": {}, "conditions": {}, "and": {}, "legal": {}, "notice": {},
	"imprint": {}, "impressum": {}, "accessibility": {}, "help": {}, "faq": {}, "contact": {},
	"us": {}, "about": {}, "newsletter": {}, "newsletters": {}, "subscribe": {}, "subscription": {},
	"account": {}, "login": {}, "sign": {}, "in": {}, "up": {}, "manage": {}, "preferences": {},
	"consent": {}, "en": {}, "de": {}, "fr": {}, "es": {}, "html": {}, "htm": {},
}

// utilitySegment reports whether a path segment is made only of
// utilityWords, with at least one that is not a stop word or language.
func utilitySegment(seg string) bool {
	words := strings.FieldsFunc(strings.ToLower(seg), func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	if len(words) < 2 {
		return false
	}
	for _, w := range words {
		if _, ok := utilityWords[w]; !ok {
			return false
		}
	}
	return true
}

// isSlug reports whether a path segment looks like a headline: long and
// hyphenated.
func isSlug(seg string) bool {
	slug := strings.TrimSuffix(strings.TrimSuffix(seg, ".html"), ".htm")
	return strings.Count(slug, "-") >= 2 && len(slug) >= 12
}

// queryID reports whether the query carries a numeric story id.
func queryID(q url.Values) bool {
	for _, k := range []string{"id", "storyId", "articleId", "story_id", "article_id"} {
		if isNumericID(q.Get(k)) {
			return true
		}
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

// Clean gives a link the form an article is stored under, so the same
// page reached by different links is fetched once: no #fragment, a
// lowercase host without its default port, and no tracking parameters
// (utm_*, at_*, fbclid, ...). Other parameters stay: they may name the
// page.
func Clean(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return StripFragment(rawURL)
	}
	u.Fragment, u.RawFragment = "", ""
	u.Host = strings.ToLower(u.Host)
	if p := u.Port(); p == "443" && u.Scheme == "https" || p == "80" && u.Scheme == "http" {
		u.Host = u.Hostname()
	}
	if u.RawQuery != "" {
		q := u.Query()
		changed := false
		for k := range q {
			if trackingParam(k) {
				q.Del(k)
				changed = true
			}
		}
		if changed {
			u.RawQuery = q.Encode()
		}
	}
	return u.String()
}

// trackingParam reports whether a query parameter only tracks the visit.
func trackingParam(k string) bool {
	k = strings.ToLower(k)
	for _, p := range []string{"utm_", "at_", "itm_", "mc_", "pk_", "ns_", "hsa_", "_hs", "ga_", "oly_"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	switch k {
	case "fbclid", "gclid", "dclid", "msclkid", "yclid", "twclid", "igshid", "mkt_tok", "_ga", "_gl",
		"ocid", "cmpid", "xtor", "ref_src", "ref_url", "smid", "smtyp", "sr_share",
		"traffic_source", "ito", "int_source", "int_medium", "int_campaign", "intcmp",
		"wt.mc_id", "s_cid", "s_kwcid", "mbid", "spm":
		return true
	}
	return false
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
