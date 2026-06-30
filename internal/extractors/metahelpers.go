// SPDX-License-Identifier: MIT

package extractors

import (
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// urlDateRe captures a /YYYY/MM/DD/ date embedded in a URL path.
var urlDateRe = regexp.MustCompile(`/(\d{4})/(\d{1,2})/(\d{1,2})(?:/|$)`)

// firstMeta returns the content of the first present <meta> tag among names,
// matching either property= (OpenGraph) or name= (standard) attributes.
func firstMeta(doc *goquery.Document, names ...string) string {
	for _, name := range names {
		selector := `meta[property="` + name + `"], meta[name="` + name + `"]`
		var content string
		doc.Find(selector).EachWithBreak(func(_ int, s *goquery.Selection) bool {
			if c, ok := s.Attr("content"); ok && strings.TrimSpace(c) != "" {
				content = strings.TrimSpace(c)
				return false
			}
			return true
		})
		if content != "" {
			return content
		}
	}
	return ""
}

// attrOf returns the given attribute of the first element matching selector.
func attrOf(doc *goquery.Document, selector, attr string) string {
	if v, ok := doc.Find(selector).First().Attr(attr); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// splitCSV splits a comma-separated string into trimmed, non-empty values.
func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
