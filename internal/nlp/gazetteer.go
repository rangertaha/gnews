// SPDX-License-Identifier: MIT

package nlp

import (
	_ "embed"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
	"golang.org/x/text/unicode/norm"
)

// givenNamesText is the given names learned from bylines (one per line,
// folded): first words of author names seen on two or more sites. It
// names no site. Refresh it with tools/learnnames.
//
//go:embed givennames.txt
var givenNamesText string

var givenNames = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for line := range strings.Lines(givenNamesText) {
		if w := strings.TrimSpace(line); w != "" && !strings.HasPrefix(w, "#") {
			out[fold(w)] = true // looked up folded: "José" finds josé
		}
	}
	return out
})

// isGivenName reports whether w is a known given name.
func isGivenName(w string) bool { return givenNames()[fold(w)] }

// regionNames are the names of every country and territory in every
// language the CLDR data in golang.org/x/text has ("Estados Unidos",
// "Allemagne", "Vereinigte Staaten"), folded.
var regionNames = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	var regions []language.Region
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			r, err := language.ParseRegion(string([]rune{a, b}))
			if err == nil && r.IsCountry() {
				regions = append(regions, r)
			}
		}
	}
	for _, t := range display.Supported.Tags() {
		n := display.Regions(t)
		if n == nil {
			continue
		}
		for _, r := range regions {
			if s := n.Name(r); s != "" {
				out[fold(s)] = true
			}
		}
	}
	return out
})

// isRegionName reports whether the phrase is a country's name in some
// language.
func isRegionName(phrase string) bool { return regionNames()[fold(phrase)] }

// fold is s in lower case without accents, for gazetteer lookups.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
