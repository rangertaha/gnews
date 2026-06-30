// SPDX-License-Identifier: MIT

// Package extractors holds the pure, DOM-in/data-out functions that recover an
// article's body, metadata, and media from a parsed page. Nothing here touches
// the network or imports the root package, which keeps the algorithms unit-
// testable on fixture HTML and free of import cycles.
//
// The body extractors come in two flavours that share the block model in this
// file:
//
//   - Density (density.go): the newspaper3k/goose stopword-density heuristic.
//   - HMM (hmm.go): a train-free hidden Markov model decoded with Viterbi that
//     adds a "content is contiguous" prior.
//
// Both ultimately rank DOM text by stopword density (see the stopwords package),
// which is the cheap, language-agnostic signal that prose is dense with common
// words while boilerplate is not.
package extractors

import (
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// candidateSelector matches the elements that typically hold article prose. We
// score these rather than every node to keep the signal clean.
const candidateSelector = "p, pre, td, blockquote, h1, h2, h3, li"

// Options tunes extraction. It mirrors the relevant Config fields but keeps this
// package independent of the root package.
type Options struct {
	// MinWordCount is the caption/cruft cutoff used while cleaning the body.
	MinWordCount int
	// MinSentenceLength (in words) below which a fragment is treated as a label.
	MinSentenceLength int
}

// Result is the output of a body extractor.
type Result struct {
	// Text is the cleaned article body.
	Text string
	// TopNode is the DOM subtree the body came from, when the strategy can
	// identify one (the density heuristic can; the HMM works on a flat block
	// sequence and may leave this nil).
	TopNode *goquery.Selection
}

// Block is one text-bearing element in document order, pre-measured with the
// features every body extractor needs. The HMM treats the slice of Blocks as a
// sequence of observations; helpers here are also reused by the density
// heuristic.
type Block struct {
	Sel       *goquery.Selection
	Text      string
	Tag       string
	WordCount int
	Stopwords int
	LinkWords int
}

// StopwordRatio is the fraction of the block's words that are stopwords — the
// primary "is this prose?" signal.
func (b Block) StopwordRatio() float64 {
	if b.WordCount == 0 {
		return 0
	}
	return float64(b.Stopwords) / float64(b.WordCount)
}

// LinkDensity is the fraction of the block's words that sit inside <a> tags —
// high for navigation/link lists, low for prose.
func (b Block) LinkDensity() float64 {
	if b.WordCount == 0 {
		return 0
	}
	return float64(b.LinkWords) / float64(b.WordCount)
}

// Segment walks doc and returns the candidate text blocks in document order,
// each measured against the given stopword set. Empty blocks are skipped.
func Segment(doc *goquery.Document, set *stopwords.Set) []Block {
	var blocks []Block
	doc.Find(candidateSelector).Each(func(_ int, s *goquery.Selection) {
		text := NormalizeWS(s.Text())
		if text == "" {
			return
		}
		stats := set.Stats(text)
		blocks = append(blocks, Block{
			Sel:       s,
			Text:      text,
			Tag:       goquery.NodeName(s),
			WordCount: stats.WordCount,
			Stopwords: stats.StopwordCount,
			LinkWords: linkWordCount(s),
		})
	})
	return blocks
}

// linkWordCount counts the words contained in <a> descendants of sel.
func linkWordCount(sel *goquery.Selection) int {
	n := 0
	sel.Find("a").Each(func(_ int, a *goquery.Selection) {
		n += wordCount(a.Text())
	})
	return n
}

// wordCount counts whitespace-delimited words after normalization.
func wordCount(s string) int {
	return len(strings.Fields(s))
}

// NormalizeWS collapses runs of whitespace into single spaces and trims the
// result. Used everywhere we emit human-facing text.
func NormalizeWS(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
}
