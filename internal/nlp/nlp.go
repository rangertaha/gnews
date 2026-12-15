// SPDX-License-Identifier: MIT

// Package nlp implements the light, train-free natural-language stage of the
// pipeline: keyword extraction, extractive summarization, and named-entity
// recognition. All three are classic frequency/heuristic methods driven by the
// per-language stopword sets, with no models or training data. See docs/internals/nlp.md.
package nlp

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// Keywords returns up to max content-bearing terms, ranked by frequency with a
// bonus for words that also appear in the title. Stopwords, very short tokens,
// and pure numbers are excluded. See docs/nlp.md.
func Keywords(title, text, lang string, max int) []string {
	scored := ScoredKeywords(title, text, lang, max)
	if len(scored) == 0 {
		return nil
	}
	out := make([]string, len(scored))
	for i, s := range scored {
		out[i] = s.Word
	}
	return out
}

// Scored is a keyword with its relevance score, normalised so the scores of one
// call sum to 1.
type Scored struct {
	Word  string
	Score float64
}

// ScoredKeywords is Keywords with the scores kept.
func ScoredKeywords(title, text, lang string, max int) []Scored {
	set := stopwords.For(lang)

	freq := map[string]int{}
	total := 0
	for _, w := range terms(set, text) {
		if n := utf8.RuneCountInString(w); set.Has(w) || n < minKeywordRunes(w) || n > maxKeywordRunes || isNumeric(w) {
			continue
		}
		if _, cal := calendarWords[w]; cal {
			continue // "monday", "dec": dates, not topics
		}
		freq[w]++
		total++
	}
	if len(freq) == 0 {
		return nil
	}

	titleWords := map[string]struct{}{}
	for _, w := range terms(set, title) {
		titleWords[w] = struct{}{}
	}

	ranked := make([]Scored, 0, len(freq))
	for w, c := range freq {
		score := float64(c)
		if _, inTitle := titleWords[w]; inTitle {
			score *= 1.5 // a headline word is a strong topic signal
		}
		ranked = append(ranked, Scored{w, score / float64(total)})
	}
	// Sort by score desc, then word asc for deterministic output.
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Score != ranked[j].Score {
			return ranked[i].Score > ranked[j].Score
		}
		return ranked[i].Word < ranked[j].Word
	})

	if max > 0 && max < len(ranked) {
		ranked = ranked[:max]
	}
	return ranked
}

// terms are the keyword candidates in text: its tokens, except that in
// scripts written without spaces, where the segmenter leaves runs of single
// characters, each run contributes its character bigrams instead. Most
// Chinese and Japanese words are two characters long, so bigram frequency is
// the usual dictionary-free stand-in for word frequency.
func terms(set *stopwords.Set, text string) []string {
	var out, run []string
	flush := func() {
		for i := 0; i+1 < len(run); i++ {
			out = append(out, run[i]+run[i+1])
		}
		run = run[:0]
	}
	for _, tok := range set.Tokenize(text) {
		if r := []rune(tok); len(r) == 1 && r[0] > 0x2E80 && !set.Has(tok) {
			run = append(run, tok)
			continue
		}
		flush()
		out = append(out, tok)
	}
	flush()
	return out
}

// maxKeywordRunes bounds keyword length. Real words, long German compounds
// included, stay well under it; longer tokens are URLs, hashes or runs of
// text with no spaces.
const maxKeywordRunes = 40

// minKeywordRunes is the shortest keyword kept: three letters for alphabetic
// scripts, but two for ideographic ones, where a single character already
// carries a morpheme.
func minKeywordRunes(w string) int {
	for _, r := range w {
		if r > 0x2E80 {
			return 2
		}
	}
	return 3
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

// sentenceBoundary matches a candidate sentence end: ., !, or ? (optionally
// followed by closing quotes or brackets) and then whitespace, or a CJK
// full-width terminator, which needs no trailing space. isBoundary then rules
// out periods that end abbreviations.
var sentenceBoundary = regexp.MustCompile(`[.!?]+["'”’)\]]*\s+|[。！？]+["'”’」』)]*\s*`)

// SplitSentences breaks text into trimmed, non-empty sentences. Paragraph breaks
// are treated as hard boundaries first.
func SplitSentences(text string) []string {
	var sentences []string
	for _, para := range strings.Split(text, "\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		// Split after each boundary so sentences keep their terminator.
		start := 0
		for _, loc := range sentenceBoundary.FindAllStringIndex(para, -1) {
			if !isBoundary(para, loc) {
				continue
			}
			if s := strings.TrimSpace(para[start:loc[1]]); s != "" {
				sentences = append(sentences, s)
			}
			start = loc[1]
		}
		if s := strings.TrimSpace(para[start:]); s != "" {
			sentences = append(sentences, s)
		}
	}
	return sentences
}

// isBoundary decides whether the candidate end at loc really ends a sentence.
// Only periods are in doubt: "Dr. Smith", "3 p.m. on Jan. 5" and "the U.S.
// Senate" do not end sentences, "at 5 p.m. The next day" does.
func isBoundary(para string, loc []int) bool {
	mark := strings.TrimRight(para[loc[0]:loc[1]], " \t\n\"'”’)]")
	if mark != "." {
		return true // !, ?, ellipses, CJK terminators
	}
	prev := lastWord(para[:loc[0]])
	next := firstWord(para[loc[1]:])
	if next == "" {
		return true
	}
	if r, _ := utf8.DecodeRuneInString(next); unicode.IsLower(r) || unicode.IsDigit(r) {
		return false // "p.m. on", "Jan. 5", "approx. 40"
	}
	lp := strings.ToLower(prev)
	if _, ok := titleAbbrevs[lp]; ok {
		return false // a title or similar always precedes a name or number
	}
	dotted := strings.Contains(prev, ".") // p.m, U.S, e.g
	initial := utf8.RuneCountInString(prev) == 1 && unicode.IsUpper([]rune(prev)[0])
	if _, month := monthAbbrevs[lp]; dotted || initial || month {
		// Ambiguous: an abbreviation can also end a sentence. Split only
		// when the next word typically opens one.
		_, opener := sentenceOpeners[strings.ToLower(next)]
		return opener
	}
	return true
}

// lastWord returns the word, dots included, just before the end of s.
func lastWord(s string) string {
	i := strings.LastIndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && r != '.' })
	return strings.Trim(s[i+1:], ".")
}

// firstWord returns the first word of s, skipping opening quotes.
func firstWord(s string) string {
	s = strings.TrimLeft(s, " \t\"'“‘([")
	if i := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }); i >= 0 {
		return s[:i]
	}
	return s
}

var titleAbbrevs = setOf("mr", "mrs", "ms", "dr", "prof", "sr", "jr", "st", "mt", "gen", "sen", "rep", "gov",
	"pres", "lt", "col", "sgt", "capt", "cmdr", "adm", "maj", "rev", "hon", "fr", "messrs", "no", "nos", "vs",
	"fig", "figs", "approx", "dept", "univ", "est", "ave", "blvd", "ft", "inc", "corp", "co", "ltd", "bros",
	"sra", "srta", "hr", "fr", "mme", "mlle", "nr", "ca", "bzw", "vgl", "z", "bsp")

var monthAbbrevs = setOf("jan", "feb", "mar", "apr", "jun", "jul", "aug", "sep", "sept", "oct", "nov", "dec")

var sentenceOpeners = setOf("the", "a", "an", "it", "he", "she", "they", "we", "i", "you", "this", "that",
	"these", "those", "there", "but", "and", "so", "yet", "in", "on", "at", "after", "before", "when", "while",
	"his", "her", "their", "its", "our", "my", "if", "as", "for", "of", "to", "by", "with", "however",
	"meanwhile", "still", "then", "now", "officials", "police")

func setOf(words ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

func isNumeric(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
