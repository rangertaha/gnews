// SPDX-License-Identifier: MIT

// Package stopwords loads the embedded per-language stopword sets and provides
// the tokenizer and counting primitives that the rest of the library is built
// on.
//
// Why this package is central: "stopwords" are the ultra-common words of a
// language (the, is, and). Two very different stages depend on counting them:
//
//   - Content extraction scores DOM nodes by stopword density: prose is dense
//     with stopwords, boilerplate is not.
//   - NLP keyword extraction does the inverse: it removes stopwords so that
//     only content-bearing words remain to be ranked.
//
// Because the word list is per-language, swapping the language swaps the
// behaviour of both stages. Sets are loaded once from files compiled into the
// binary with //go:embed, then cached.
package stopwords

import (
	"bufio"
	"embed"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// dataFS holds the stopword word lists, one file per language, named
// "stopwords-<iso639-1>.txt". They are embedded so the binary is self-contained.
//
//go:embed data/*.txt
var dataFS embed.FS

const defaultLang = "en"

// Set is an immutable, language-specific collection of stopwords together with
// the tokenizer used to test membership. Obtain one with For. Instances are
// cached and safe for concurrent use.
type Set struct {
	lang  string
	words map[string]struct{}
	// maxRunes is the longest stopword in runes, bounding the greedy
	// longest-match segmenter used for scripts written without spaces.
	maxRunes int
}

// WordStats summarizes a tokenized text. The content extractor scores nodes on
// StopwordCount; NLP works with the non-stopword remainder (WordCount minus the
// stopwords).
type WordStats struct {
	// WordCount is the total number of word tokens found.
	WordCount int
	// StopwordCount is how many of those tokens are stopwords.
	StopwordCount int
	// Stopwords lists the stopword tokens encountered (with repeats).
	Stopwords []string
}

// StopwordRatio is StopwordCount/WordCount, or 0 for empty text. It is the core
// "this looks like prose" signal used throughout extraction.
func (w WordStats) StopwordRatio() float64 {
	if w.WordCount == 0 {
		return 0
	}
	return float64(w.StopwordCount) / float64(w.WordCount)
}

var (
	cacheMu sync.Mutex
	cache   = map[string]*Set{}
)

// For returns the stopword Set for an ISO-639-1 language code (e.g. "en", "es",
// "pt-BR"). Region subtags are ignored ("pt-BR" → "pt"). Unknown or empty codes
// fall back to English so extraction always has something to score against.
// Results are cached.
func For(lang string) *Set {
	code := normalizeLang(lang)

	cacheMu.Lock()
	defer cacheMu.Unlock()

	if s, ok := cache[code]; ok {
		return s
	}

	s := load(code)
	if s == nil {
		// Unknown language: fall back to English, but cache under the requested
		// code too so we do not re-attempt the missing file every call.
		if code != defaultLang {
			s = cache[defaultLang]
			if s == nil {
				s = load(defaultLang)
			}
		}
		if s == nil {
			// Should never happen (English is always embedded), but stay safe.
			s = &Set{lang: defaultLang, words: map[string]struct{}{}}
		}
	}
	cache[code] = s
	return s
}

// Available returns the language codes bundled in the binary, sorted.
func Available() []string {
	entries, err := dataFS.ReadDir("data")
	if err != nil {
		return nil
	}
	var langs []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "stopwords-") || !strings.HasSuffix(name, ".txt") {
			continue
		}
		langs = append(langs, strings.TrimSuffix(strings.TrimPrefix(name, "stopwords-"), ".txt"))
	}
	sort.Strings(langs)
	return langs
}

// Lang returns the resolved language code for the set.
func (s *Set) Lang() string { return s.lang }

// Size returns the number of stopwords in the set.
func (s *Set) Size() int { return len(s.words) }

// Has reports whether word is a stopword. The comparison is case-insensitive;
// callers may pass either raw or already-lowercased tokens.
func (s *Set) Has(word string) bool {
	if word == "" {
		return false
	}
	_, ok := s.words[strings.ToLower(word)]
	return ok
}

// Tokenize splits text into lowercase word tokens. A "word" is a maximal run of
// Unicode letters or digits; everything else is a separator. This same
// tokenization is used for counting, keywords, and summaries so the notion of a
// "word" is consistent across the library.
//
// Scripts written without spaces (Chinese, Japanese, Thai, ...) have no word
// boundaries to split on. Runs of those characters are segmented greedily: at
// each position the longest stopword that matches is taken as one token,
// otherwise a single character is. That is far cruder than a dictionary
// segmenter, but it is enough for stopword density, which is all extraction
// needs.
func (s *Set) Tokenize(text string) []string {
	var out []string
	for _, tok := range tokenize(text) {
		if !hasUnspaced(tok) {
			out = append(out, tok)
			continue
		}
		out = append(out, s.segment(tok)...)
	}
	return out
}

// segment splits a token that contains unspaced-script characters.
func (s *Set) segment(tok string) []string {
	rs := []rune(tok)
	var out []string
	var latin []rune
	flush := func() {
		if len(latin) > 0 {
			out = append(out, string(latin))
			latin = latin[:0]
		}
	}
	for i := 0; i < len(rs); {
		if !isUnspaced(rs[i]) {
			latin = append(latin, rs[i])
			i++
			continue
		}
		flush()
		n := 1
		for l := min(s.maxRunes, len(rs)-i); l > 1; l-- {
			if _, ok := s.words[string(rs[i:i+l])]; ok {
				n = l
				break
			}
		}
		out = append(out, string(rs[i:i+n]))
		i += n
	}
	flush()
	return out
}

func hasUnspaced(tok string) bool {
	for _, r := range tok {
		if isUnspaced(r) {
			return true
		}
	}
	return false
}

// isUnspaced reports whether r belongs to a script normally written without
// spaces between words.
func isUnspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana,
		unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

// Stats tokenizes text and counts how many tokens are stopwords.
func (s *Set) Stats(text string) WordStats {
	tokens := s.Tokenize(text)
	stats := WordStats{WordCount: len(tokens)}
	for _, t := range tokens {
		if _, ok := s.words[t]; ok {
			stats.StopwordCount++
			stats.Stopwords = append(stats.Stopwords, t)
		}
	}
	return stats
}

// load reads and parses the embedded list for code, or returns nil if absent.
func load(code string) *Set {
	f, err := dataFS.Open("data/stopwords-" + code + ".txt")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	words := make(map[string]struct{})
	maxRunes := 1
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		w := strings.ToLower(line)
		words[w] = struct{}{}
		if n := len([]rune(w)); n > maxRunes && hasUnspaced(w) {
			maxRunes = n
		}
	}
	if scanner.Err() != nil {
		return nil
	}
	return &Set{lang: code, words: words, maxRunes: maxRunes}
}

// normalizeLang lowercases and strips any region subtag: "EN" → "en",
// "pt-BR" → "pt", "" → "en".
func normalizeLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return defaultLang
	}
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	return lang
}

// tokenize is the shared word splitter (see Set.Tokenize).
func tokenize(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

// Detect guesses the language of text from which stopword list covers most of
// its words, and returns "" when the text is too short or matches no list
// well. It is used when a page does not declare its language: extraction is
// driven by stopword density, so scoring a French page with English stopwords
// would find no article at all.
func Detect(text string) string {
	if len(text) > detectSample {
		cut := detectSample
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	tokens := tokenize(text)
	unspaced := false
	for _, t := range tokens {
		if hasUnspaced(t) {
			unspaced = true
			break
		}
	}

	counts := func(toks []string) map[string]int {
		freq := make(map[string]int, len(toks)/2)
		for _, t := range toks {
			freq[t]++
		}
		return freq
	}
	shared := counts(tokens)

	best, bestScore := "", 0.0
	for _, code := range Available() {
		set := For(code)
		toks, freq := tokens, shared
		if unspaced {
			// Segmentation depends on the list, so tokenize per language.
			toks = set.Tokenize(text)
			freq = counts(toks)
		}
		if len(toks) < detectMinWords {
			continue
		}
		// Count each distinct stopword at most 10 times: big lists that
		// happen to contain a few common foreign words should not win on
		// those words alone.
		hits := 0
		for w, n := range freq {
			if _, ok := set.words[w]; ok {
				hits += min(n, 10)
			}
		}
		if score := float64(hits) / float64(len(toks)); score > bestScore {
			best, bestScore = code, score
		}
	}
	if bestScore < detectMinScore {
		return ""
	}
	return best
}

const (
	detectSample   = 8000 // bytes of text examined
	detectMinWords = 15
	detectMinScore = 0.15
)
