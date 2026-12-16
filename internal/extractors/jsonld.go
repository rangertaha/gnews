// SPDX-License-Identifier: MIT

package extractors

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// ldArticle is what we use from a schema.org Article in JSON-LD.
type ldArticle struct {
	Headline      string
	DatePublished string
	DateModified  string
	Authors       []string
	Image         string
	Description   string
	Body          string   // articleBody
	Publisher     string   // publisher.name
	OrgAuthors    []string // authors that are organisations (a wire agency, a desk)
}

// articleTypes are the schema.org types treated as an article.
var articleTypes = map[string]bool{
	"article": true, "newsarticle": true, "blogposting": true, "reportagenewsarticle": true,
	"analysisnewsarticle": true, "opinionnewsarticle": true, "reviewnewsarticle": true,
	"backgroundnewsarticle": true, "liveblogposting": true, "scholarlyarticle": true,
	"techarticle": true, "report": true, "webpage": false,
}

// jsonLDArticle returns the first schema.org Article found in the page's
// JSON-LD blocks, including inside @graph arrays.
func jsonLDArticle(doc *goquery.Document) (ldArticle, bool) {
	var found ldArticle
	ok := false
	doc.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		var v any
		if json.Unmarshal([]byte(strings.TrimSpace(s.Text())), &v) != nil {
			return true
		}
		if obj := findArticle(v, 0); obj != nil {
			found, ok = toLDArticle(obj), true
			return false
		}
		return true
	})
	return found, ok
}

func findArticle(v any, depth int) map[string]any {
	if depth > 4 {
		return nil
	}
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			if a := findArticle(it, depth+1); a != nil {
				return a
			}
		}
	case map[string]any:
		if isArticleType(x["@type"]) {
			return x
		}
		if g, ok := x["@graph"]; ok {
			return findArticle(g, depth+1)
		}
		if m, ok := x["mainEntity"]; ok {
			return findArticle(m, depth+1)
		}
	}
	return nil
}

func isArticleType(t any) bool {
	switch x := t.(type) {
	case string:
		return articleTypes[strings.ToLower(x)]
	case []any:
		for _, it := range x {
			if isArticleType(it) {
				return true
			}
		}
	}
	return false
}

func toLDArticle(m map[string]any) ldArticle {
	a := ldArticle{
		Headline:      ldString(m["headline"]),
		DatePublished: ldString(m["datePublished"]),
		Description:   ldString(m["description"]),
		Image:         ldURL(m["image"]),
		Body:          ldString(m["articleBody"]),
		DateModified:  ldString(m["dateModified"]),
	}
	if a.Headline == "" {
		a.Headline = ldString(m["name"])
	}
	a.Authors = ldNames(m["author"])
	a.OrgAuthors = ldOrgs(m["author"])
	a.Publisher = ldOrgName(m["publisher"])
	if a.Publisher == "" {
		a.Publisher = ldOrgName(m["sourceOrganization"])
	}
	return a
}

// ldOrgName reads an organisation's name given as a string, an
// Organization object, or a list of either (the first).
func ldOrgName(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case map[string]any:
		return ldString(x["name"])
	case []any:
		for _, it := range x {
			if n := ldOrgName(it); n != "" {
				return n
			}
		}
	}
	return ""
}

// ldOrgs reads the organisations among an article's authors.
func ldOrgs(v any) []string {
	var out []string
	switch x := v.(type) {
	case map[string]any:
		if t := strings.ToLower(ldString(x["@type"])); t == "organization" || t == "newsmediaorganization" {
			if n := ldString(x["name"]); n != "" {
				out = append(out, n)
			}
		}
	case []any:
		for _, it := range x {
			out = append(out, ldOrgs(it)...)
		}
	}
	return out
}

func ldString(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case []any:
		if len(x) > 0 {
			return ldString(x[0])
		}
	}
	return ""
}

// ldURL reads an image given as a URL, an ImageObject, or a list of either.
func ldURL(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case map[string]any:
		if u := ldString(x["url"]); u != "" {
			return u
		}
		return ldString(x["contentUrl"])
	case []any:
		for _, it := range x {
			if u := ldURL(it); u != "" {
				return u
			}
		}
	}
	return ""
}

// ldNames reads author names given as strings, Person objects, or lists.
// Organisations are skipped: they are publishers, not bylines.
func ldNames(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		if s := strings.TrimSpace(x); s != "" {
			out = append(out, s)
		}
	case map[string]any:
		if t := strings.ToLower(ldString(x["@type"])); t == "organization" || t == "newsmediaorganization" {
			return nil
		}
		if n := ldString(x["name"]); n != "" {
			out = append(out, n)
		}
	case []any:
		for _, it := range x {
			out = append(out, ldNames(it)...)
		}
	}
	return out
}

// notFree matches schema.org's isAccessibleForFree set to false, as a
// boolean or a string, in JSON-LD or microdata.
var notFree = regexp.MustCompile(`(?i)"isAccessibleForFree"\s*:\s*"?false"?`)

// Paywalled reports whether the page declares it is not free to read:
// isAccessibleForFree false in a JSON-LD block, or in a microdata
// <meta itemprop="isAccessibleForFree" content="false">.
func Paywalled(doc *goquery.Document) bool {
	found := false
	doc.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		found = notFree.MatchString(s.Text())
		return !found
	})
	if !found {
		doc.Find(`[itemprop="isAccessibleForFree"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
			v, _ := s.Attr("content")
			found = strings.EqualFold(strings.TrimSpace(v), "false")
			return !found
		})
	}
	return found
}
