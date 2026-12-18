// SPDX-License-Identifier: MIT

package newspaper

import (
	_ "embed"
	"encoding/csv"
	"strings"
	"sync"
)

//go:embed deploy/news-sources.csv
var newsSourcesCSV string

// NewsSite is one of the known news sites: the domains `gnews sources
// import` loads.
type NewsSite struct {
	Domain   string `json:"domain"`
	Name     string `json:"name,omitempty"`
	Language string `json:"language,omitempty"`
	Country  string `json:"country,omitempty"` // ISO 3166-1, lower case
	URL      string `json:"url"`               // home page
	Feeds    string `json:"feeds,omitempty"`
}

var newsSites = sync.OnceValue(func() []NewsSite {
	r := csv.NewReader(strings.NewReader(newsSourcesCSV))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	get := func(row []string, name string) string {
		if i, ok := col[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	out := make([]NewsSite, 0, len(rows)-1)
	for _, row := range rows[1:] {
		if get(row, "enabled") == "false" || get(row, "domain") == "" {
			continue
		}
		out = append(out, NewsSite{Domain: strings.ToLower(get(row, "domain")), Name: get(row, "title"),
			Language: get(row, "language"), Country: strings.ToLower(get(row, "country")), URL: get(row, "url"),
			Feeds: get(row, "feeds")})
	}
	return out
})

// NewsSites returns the known news sites (14,000+ domains with their
// country and home page).
func NewsSites() []NewsSite { return newsSites() }

// LookupNewsSite returns the known news site host belongs to: the
// domain itself or one it is a subdomain of.
func LookupNewsSite(host string) (NewsSite, bool) {
	host = strings.TrimPrefix(strings.ToLower(strings.TrimSuffix(host, ".")), "www.")
	for _, s := range newsSites() {
		if host == s.Domain || strings.HasSuffix(host, "."+s.Domain) {
			return s, true
		}
	}
	return NewsSite{}, false
}
