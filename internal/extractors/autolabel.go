// SPDX-License-Identifier: MIT

package extractors

import (
	"html"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Auto-labelling: many news pages carry their full text in JSON-LD
// articleBody. Where that text is on the page, the blocks holding it are a
// label for the body model that nobody has to write.

var labelWord = regexp.MustCompile(`[\p{L}\p{N}]+`)

func labelTokens(s string) []string {
	return labelWord.FindAllString(strings.ToLower(s), -1)
}

// The rules for trusting articleBody as a label.
const (
	autoMinWords    = 150 // articleBody is the whole text, not a teaser
	autoBlockShare  = 0.8 // of a block's words in articleBody, to count it as body
	autoBodyCovered = 0.8 // of articleBody's words found in the chosen blocks
)

// JSONLDBody returns the page's JSON-LD articleBody, if it has one.
func JSONLDBody(doc *goquery.Document) string {
	ld, ok := jsonLDArticle(doc)
	if !ok {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(ld.Body))
}

// AutoLabel returns the blocks that hold the page's JSON-LD articleBody,
// joined as a label, when articleBody is long and nearly all of it is in
// the blocks. ok is false when the page gives no trustworthy label.
func AutoLabel(c BodyContext, body string) (label string, blocks []int, ok bool) {
	bt := labelTokens(body)
	if len(bt) < autoMinWords {
		return "", nil, false
	}
	in := make(map[string]int, len(bt))
	for _, t := range bt {
		in[t]++
	}
	covered := make(map[string]int)
	var parts []string
	for i, b := range c.Blocks {
		toks := labelTokens(b.Text)
		if len(toks) == 0 {
			continue
		}
		hit := 0
		for _, t := range toks {
			if in[t] > 0 {
				hit++
			}
		}
		if float64(hit) < autoBlockShare*float64(len(toks)) {
			continue
		}
		// Short blocks of common words (a "Share" button, a date) match
		// by chance: they must be a run of articleBody, not scattered words.
		if len(toks) < 8 && !strings.Contains(strings.ToLower(body), strings.ToLower(strings.TrimSpace(b.Text))) {
			continue
		}
		blocks = append(blocks, i)
		parts = append(parts, b.Text)
		for _, t := range toks {
			covered[t]++
		}
	}
	got := 0
	for t, n := range in {
		got += min(n, covered[t])
	}
	if float64(got) < autoBodyCovered*float64(len(bt)) {
		return "", nil, false
	}
	return strings.Join(parts, "\n\n"), blocks, true
}
