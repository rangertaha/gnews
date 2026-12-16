// SPDX-License-Identifier: MIT

package extractors

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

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
	// Publisher is who publishes the page: JSON-LD publisher.name, else
	// og:site_name, else the site's domain.
	Publisher  string
	OrgAuthors []string // bylines that name an organisation, from JSON-LD
	Tags       []string
	MetaImage  string            // og:image / twitter:image, resolved
	Type       string            // og:type, e.g. "article"
	Typed      bool              // declared an article by og:type or JSON-LD
	Data       map[string]string // every <meta name|property=…> on the page
}

// ExtractMetadata recovers structured fields from doc. For each field it tries
// sources from most reliable to least and takes the first hit; see
// docs/metadata.md. pageURL resolves relative links.
func ExtractMetadata(doc *goquery.Document, pageURL string) Meta {
	ld, isLD := jsonLDArticle(doc)
	m := Meta{
		Title:        extractTitle(doc, ld),
		Authors:      extractAuthors(doc, ld),
		PublishDate:  extractDate(doc, pageURL, ld),
		Description:  firstMeta(doc, "og:description", "twitter:description", "description"),
		MetaKeywords: splitCSV(firstMeta(doc, "keywords", "news_keywords")),
		Language:     extractLanguage(doc),
		Canonical:    extractCanonical(doc, pageURL),
		Favicon:      extractFavicon(doc, pageURL),
		SiteName:     firstMeta(doc, "og:site_name", "application-name"),
		Tags:         extractTags(doc),
		Type:         strings.ToLower(firstMeta(doc, "og:type")),
		Data:         allMeta(doc),
	}
	m.Title = unescapeAll(m.Title)
	for i, a := range m.Authors {
		m.Authors[i] = unescapeAll(a)
	}
	brands := siteBrands(pageURL, m.SiteName, ld.Publisher)
	m.Title = dropSiteSuffix(m.Title, brands)
	m.Authors = dropBrandAuthors(m.Authors, brands, pageURL)
	// A page declaring itself an article: og:type article, or a schema.org
	// Article (NewsArticle, BlogPosting, ...) in its JSON-LD.
	m.Typed = m.Type == "article" || isLD
	if v := firstMeta(doc, "og:image", "og:image:url", "twitter:image", "twitter:image:src"); v != "" {
		m.MetaImage = urls.Resolve(pageURL, v)
	} else if ld.Image != "" {
		m.MetaImage = urls.Resolve(pageURL, ld.Image)
	}
	if m.Description == "" {
		m.Description = ld.Description
	}
	m.Publisher = NormalizeWS(ld.Publisher)
	if m.Publisher == "" {
		m.Publisher = m.SiteName
	}
	if m.Publisher == "" {
		m.Publisher = strings.TrimPrefix(urls.Host(pageURL), "www.")
	}
	m.OrgAuthors = ld.OrgAuthors
	return m
}

// extractTitle: og:title → twitter:title → JSON-LD headline → cleaned
// <title> → first <h1>.
func extractTitle(doc *goquery.Document, ld ldArticle) string {
	if t := firstMeta(doc, "og:title", "twitter:title"); t != "" {
		return NormalizeWS(t)
	}
	if ld.Headline != "" {
		return NormalizeWS(ld.Headline)
	}
	if t := strings.TrimSpace(doc.Find("title").First().Text()); t != "" {
		return cleanTitle(t)
	}
	return NormalizeWS(doc.Find("h1").First().Text())
}

// unescapeAll undoes HTML escaping applied more than once: a feed or CMS
// that escaped "&" twice leaves "&amp;amp;" in the page, which parsing
// turns into "&amp;".
func unescapeAll(s string) string {
	for range 3 {
		if !strings.Contains(s, "&") {
			break
		}
		u := html.UnescapeString(s)
		if u == s {
			break
		}
		s = u
	}
	return s
}

// siteBrands are the normalised names a site goes by: its og:site_name,
// its publisher and its domain's name ("grupoanimal" for grupoanimal.mx).
func siteBrands(pageURL string, names ...string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		if k := brandKey(n); k != "" {
			out[k] = true
		}
	}
	if u, err := url.Parse(pageURL); err == nil {
		labels := strings.Split(strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."), ".")
		if len(labels) >= 2 {
			out[brandKey(labels[0])] = true
		}
	}
	delete(out, "")
	return out
}

// brandKey lowercases a name and keeps only its letters and digits, so
// "Grupo Animal", "grupoanimal" and "GRUPO-ANIMAL" match.
func brandKey(s string) string {
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "the ")
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, s)
}

// dropSiteSuffix drops a "| Site" (or "Site - ") half from a title when it
// names the site; og:title carries it on many sites.
func dropSiteSuffix(title string, brands map[string]bool) string {
	for _, sep := range titleSeparators {
		if i := strings.LastIndex(title, sep); i > 0 && brands[brandKey(title[i+len(sep):])] {
			return strings.TrimSpace(title[:i])
		}
		if i := strings.Index(title, sep); i > 0 && brands[brandKey(title[:i])] {
			return strings.TrimSpace(title[i+len(sep):])
		}
	}
	return title
}

// dropBrandAuthors drops authors that are the site itself (its name, its
// publisher) or one of the page's sections ("Nekrolog" on
// /nekrolog/...): the page's byline field holding no person.
func dropBrandAuthors(authors []string, brands map[string]bool, pageURL string) []string {
	sections := map[string]bool{}
	if u, err := url.Parse(pageURL); err == nil {
		for _, seg := range strings.Split(u.Path, "/") {
			if k := brandKey(seg); k != "" {
				sections[k] = true
			}
		}
	}
	out := authors[:0]
	for _, a := range authors {
		k := brandKey(a)
		if brands[k] || (sections[k] && !strings.Contains(strings.TrimSpace(a), " ")) {
			continue
		}
		out = append(out, a)
	}
	return out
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
			// Keep the longer side: the headline is usually longer than the
			// site name.
			if len(left) >= len(right) {
				return left
			}
			return right
		}
	}
	return title
}

// extractAuthors: JSON-LD authors and meta author tags first; only when the
// page declares none are byline elements read, and then strictly, because
// they often sit next to author bios and "more from" boxes. Deduplicated.
func extractAuthors(doc *goquery.Document, ld ldArticle) []string {
	seen := map[string]struct{}{}
	var authors []string
	add := func(name string, strict bool) {
		for _, a := range splitAuthors(unescapeAll(name)) {
			if strict {
				// Byline text: drop trailing role/date words, which
				// declared author fields never carry.
				if a = trimNoise(a); !looksLikeName(a) {
					continue
				}
			}
			key := strings.ToLower(a)
			if _, ok := seen[key]; ok || a == "" {
				continue
			}
			seen[key] = struct{}{}
			authors = append(authors, a)
		}
	}

	for _, name := range ld.Authors {
		add(name, false)
	}
	doc.Find(`meta[name="author"], meta[property="author"], meta[property="article:author"], meta[name="article:author"], meta[name="parsely-author"], meta[property="parsely-author"], meta[name="sailthru.author"], meta[property="sailthru.author"]`).Each(func(_ int, s *goquery.Selection) {
		if v := strings.TrimSpace(s.AttrOr("content", "")); v != "" && !strings.Contains(v, "://") {
			add(v, false)
		}
	})
	if len(authors) > 0 {
		return authors
	}

	doc.Find(`[itemprop="author"] [itemprop="name"], [rel="author"], [itemprop="author"], .byline .author, .author-name, .byline-name, .byline, .author`).Each(func(_ int, s *goquery.Selection) {
		if text := NormalizeWS(s.Text()); len(text) <= 80 {
			add(text, true)
		}
	})
	return authors
}

// bylineNoise are words that follow a name in a byline but are not part of it.
var bylineNoise = map[string]bool{
	"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true,
	"monday": true, "tuesday": true, "wednesday": true, "thursday": true, "friday": true,
	"saturday": true, "sunday": true, "updated": true, "published": true, "posted": true,
	"staff": true, "writer": true, "reporter": true, "editor": true, "correspondent": true,
}

// looksLikeName accepts 1–4 words that do not start lowercase, with no digits, after dropping
// trailing byline noise ("Jane Doe Staff Writer", "Jane Doe Mon").
func looksLikeName(s string) bool {
	words := strings.Fields(s)
	for len(words) > 0 && bylineNoise[strings.ToLower(strings.Trim(words[len(words)-1], ".,"))] {
		words = words[:len(words)-1]
	}
	if len(words) == 0 || len(words) > 4 {
		return false
	}
	for _, w := range words {
		r := []rune(w)
		// Reject lowercase starts; scripts without case (CJK, Arabic, …)
		// have no capital letters to look for.
		if unicode.IsLower(r[0]) || strings.ContainsAny(w, "0123456789@|:") {
			return false
		}
	}
	return true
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
		return r == ',' || r == ';' || r == '/' || r == '|' || r == '·'
	})
	var out []string
	for _, f := range fields {
		for _, part := range strings.Split(strings.ReplaceAll(f, " & ", " and "), " and ") {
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

// trimNoise drops trailing byline noise words from a name.
func trimNoise(name string) string {
	words := strings.Fields(name)
	for len(words) > 1 && bylineNoise[strings.ToLower(strings.Trim(words[len(words)-1], ".,"))] {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " ")
}

// extractDate: article:published_time → JSON-LD datePublished → <time
// datetime> → itemprop datePublished → date in URL. Permissively parsed.
func extractDate(doc *goquery.Document, pageURL string, ld ldArticle) time.Time {
	candidates := []string{
		firstMeta(doc, "article:published_time", "datePublished", "og:published_time",
			"parsely-pub-date", "sailthru.date", "date"),
		ld.DatePublished,
		attrOf(doc, "time[datetime]", "datetime"),
		attrOf(doc, `[itemprop="datePublished"]`, "content"),
		doc.Find(`[itemprop="datePublished"]`).First().Text(),
	}
	var naive time.Time // the first date found, written without a zone
	for _, c := range candidates {
		t, ok := parseTime(c)
		if !ok {
			continue
		}
		if hasZone(c) {
			// A zoned date of the same moment, give or take the zone,
			// beats an earlier one written without: "14:45:12" next to
			// "14:45:12-06:00".
			if naive.IsZero() || sameClock(naive, t) {
				return t
			}
			continue
		}
		if naive.IsZero() {
			naive = t
		}
	}
	if !naive.IsZero() {
		// Without a zone the time is read as UTC, hours off for most of
		// the world. A zoned modified time with the same minutes and
		// seconds a whole number of quarter-hours away is the same moment
		// (published and not changed since): it gives the zone.
		for _, c := range []string{firstMeta(doc, "article:modified_time", "og:updated_time", "dateModified"), ld.DateModified} {
			if t, ok := parseTime(c); ok && hasZone(c) && sameClock(naive, t) {
				return t
			}
		}
		return naive
	}
	// A date embedded in the URL path.
	if t, ok := parseTime(dateFromURL(pageURL)); ok {
		return t
	}
	// Last resort: a date written out in a visible dateline or byline.
	found := time.Time{}
	doc.Find(datelineSelector).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if t, ok := dateInText(s.Text()); ok {
			found = t
			return false
		}
		return true
	})
	return found
}

// zoneRe matches the zone at the end of a date: Z, +02:00, -0600, UTC, GMT.
var zoneRe = regexp.MustCompile(`(?i)(?:\dZ|[+-]\d{2}:?\d{2}|\b(?:UTC|GMT))\s*$`)

// hasZone reports whether a written date carries its time zone. A bare day
// has no time to be off.
func hasZone(s string) bool {
	s = strings.TrimSpace(s)
	return zoneRe.MatchString(s) || isDigits(s) || len(s) <= len("2006-01-02")
}

// sameClock reports whether a time read without its zone (as UTC) and a
// zoned time can be the same moment: at most 14 hours apart, by whole
// quarter-hours (every zone is), to the second.
func sameClock(naive, zoned time.Time) bool {
	d := zoned.Sub(naive)
	return d.Abs() <= 14*time.Hour && d%(15*time.Minute) == 0
}

// datelineSelector matches the elements that usually carry a visible date.
const datelineSelector = `time, [class*="date"], [class*="Date"], [id*="date"], [class*="dateline"], ` +
	`[class*="published"], [class*="timestamp"], [class*="byline"], [class*="meta"] span`

// parseTime parses a date in any of the common formats. Times without a zone
// are taken as UTC, so results do not depend on the machine's time zone, and
// dates outside a plausible range for a news article are rejected.
func parseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	// dd.mm.yyyy is day-first wherever it is used (most of Europe), but
	// dateparse reads it month-first.
	if m := dottedDateRe.FindStringSubmatch(s); m != nil {
		s = m[3] + "-" + pad2(m[2]) + "-" + pad2(m[1]) + m[4]
	}
	t, err := dateparse.ParseIn(s, time.UTC)
	if err != nil {
		return time.Time{}, false
	}
	if isDigits(s) {
		t = t.UTC() // a Unix timestamp
	}
	if t.Before(minDate) || t.After(time.Now().Add(maxFuture)) {
		return time.Time{}, false
	}
	return t, true
}

var (
	// minDate is older than any web news article.
	minDate = time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	// maxFuture allows for scheduled publication and time-zone slack, but not
	// for placeholder dates such as 2099-01-01.
	maxFuture = 48 * time.Hour

	dottedDateRe = regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})\.(\d{4})(.*)$`)
	monthNames   = `(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`
	textDateRes  = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b` + monthNames + `\.?\s+\d{1,2}(?:st|nd|rd|th)?,?\s+\d{4}\b`), // December 14, 2026
		regexp.MustCompile(`(?i)\b\d{1,2}(?:st|nd|rd|th)?\s+` + monthNames + `\.?,?\s+\d{4}\b`), // 14 December 2026
		regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`),                                             // 2026-12-14
		regexp.MustCompile(`\b\d{1,2}\.\d{1,2}\.\d{4}\b`),                                       // 14.12.2026
	}
	ordinalRe = regexp.MustCompile(`(?i)(\d)(st|nd|rd|th)\b`)
)

// dateInText finds a written-out date in a dateline such as "Published
// December 14, 2026 at 3:45 pm ET". Only the day is kept: times in prose
// come with zones ("ET", "BST") that cannot be resolved reliably.
func dateInText(text string) (time.Time, bool) {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 200 {
		return time.Time{}, false // a paragraph, not a dateline
	}
	for _, re := range textDateRes {
		if m := re.FindString(text); m != "" {
			m = ordinalRe.ReplaceAllString(m, "$1")
			if t, ok := parseTime(strings.ReplaceAll(m, ".,", ",")); ok {
				return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true
			}
		}
	}
	return time.Time{}, false
}

func pad2(s string) string {
	if len(s) == 1 {
		return "0" + s
	}
	return s
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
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
	return "" // not declared (newspaper4k reports none, too)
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

// allMeta collects every named <meta> tag. The first occurrence of a name wins.
func allMeta(doc *goquery.Document) map[string]string {
	out := map[string]string{}
	doc.Find("meta").Each(func(_ int, s *goquery.Selection) {
		name := s.AttrOr("property", "")
		if name == "" {
			name = s.AttrOr("name", "")
		}
		if name == "" {
			name = s.AttrOr("itemprop", "")
		}
		content := strings.TrimSpace(s.AttrOr("content", ""))
		if name == "" || content == "" {
			return
		}
		if _, dup := out[name]; !dup {
			out[name] = content
		}
	})
	return out
}
