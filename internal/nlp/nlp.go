// SPDX-License-Identifier: MIT

// Package nlp implements the light, train-free natural-language stage of the
// pipeline: keyword extraction, extractive summarization, and named-entity
// recognition. All three are classic frequency/heuristic methods driven by the
// per-language stopword sets — no models, no training data. See docs/nlp.md.
package nlp

import (
	"regexp"
	"sort"
	"strings"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// Keywords returns up to max content-bearing terms, ranked by frequency with a
// bonus for words that also appear in the title. Stopwords, very short tokens,
// and pure numbers are excluded. See docs/nlp.md.
func Keywords(title, text, lang string, max int) []string {
	set := stopwords.For(lang)

	freq := map[string]int{}
	for _, w := range set.Tokenize(text) {
		if set.Has(w) || len(w) < 3 || isNumeric(w) {
			continue
		}
		freq[w]++
	}
	if len(freq) == 0 {
		return nil
	}

	titleWords := map[string]struct{}{}
	for _, w := range set.Tokenize(title) {
		titleWords[w] = struct{}{}
	}

	type scored struct {
		word  string
		score float64
	}
	ranked := make([]scored, 0, len(freq))
	for w, c := range freq {
		score := float64(c)
		if _, inTitle := titleWords[w]; inTitle {
			score *= 1.5 // a headline word is a strong topic signal
		}
		ranked = append(ranked, scored{w, score})
	}
	// Sort by score desc, then word asc for deterministic output.
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].word < ranked[j].word
	})

	if max > len(ranked) {
		max = len(ranked)
	}
	out := make([]string, max)
	for i := 0; i < max; i++ {
		out[i] = ranked[i].word
	}
	return out
}

// Summarize returns an extractive summary: the n highest-scoring sentences, in
// their original order. A sentence scores on the frequency of the content words
// it contains (Luhn), with bonuses for overlapping the title and for appearing
// early in the article. See docs/nlp.md.
func Summarize(title, text, lang string, n int) string {
	set := stopwords.For(lang)

	sentences := SplitSentences(text)
	if len(sentences) <= n {
		return strings.Join(sentences, " ")
	}

	// Content-word frequencies across the whole article.
	freq := map[string]int{}
	for _, w := range set.Tokenize(text) {
		if !set.Has(w) {
			freq[w]++
		}
	}
	titleWords := map[string]struct{}{}
	for _, w := range set.Tokenize(title) {
		titleWords[w] = struct{}{}
	}

	type scored struct {
		idx   int
		score float64
	}
	total := len(sentences)
	ranked := make([]scored, 0, total)
	for i, s := range sentences {
		words := set.Tokenize(s)
		if len(words) == 0 {
			continue
		}
		var sum float64
		overlap := 0
		for _, w := range words {
			if set.Has(w) {
				continue
			}
			sum += float64(freq[w])
			if _, ok := titleWords[w]; ok {
				overlap++
			}
		}
		// Luhn density: significance per word, so long sentences are not
		// unfairly favoured.
		score := sum / float64(len(words))
		score *= 1 + 0.1*float64(overlap)              // title overlap
		score *= 1 + 0.5*(1-float64(i)/float64(total)) // earlier is better
		ranked = append(ranked, scored{i, score})
	}

	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].idx < ranked[j].idx
	})
	if n > len(ranked) {
		n = len(ranked)
	}
	picked := ranked[:n]

	// Restore document order so the summary reads naturally.
	sort.Slice(picked, func(i, j int) bool { return picked[i].idx < picked[j].idx })
	parts := make([]string, len(picked))
	for i, p := range picked {
		parts[i] = sentences[p.idx]
	}
	return strings.Join(parts, " ")
}

// sentenceBoundary splits on ., !, or ? followed by whitespace. It is
// intentionally simple; abbreviations may cause occasional over-splitting.
var sentenceBoundary = regexp.MustCompile(`(?:[.!?]+)\s+`)

// SplitSentences breaks text into trimmed, non-empty sentences. Paragraph breaks
// are treated as hard boundaries first.
func SplitSentences(text string) []string {
	var sentences []string
	for _, para := range strings.Split(text, "\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		for _, s := range sentenceBoundary.Split(para, -1) {
			if s = strings.TrimSpace(s); s != "" {
				sentences = append(sentences, s)
			}
		}
	}
	return sentences
}

func isNumeric(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
