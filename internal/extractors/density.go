// SPDX-License-Identifier: MIT

package extractors

import (
	"math"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// Density implements the newspaper3k/goose content-extraction heuristic.
//
// The idea (see docs/extraction.md): score every text node by its stopword
// count, then bubble each node's score up to its parent and (half) to its
// grandparent. The container that accumulates the most "prose weight" from its
// children is the article body. We then clean that subtree and emit its text.
//
// This is faithful to the original algorithm, including its positional boost
// (rewarding early paragraphs) and end-of-article penalty.
func Density(doc *goquery.Document, set *stopwords.Set, opts Options) Result {
	// 1+2. Gather candidate nodes and keep those that look like prose: more than
	// two stopwords and not dominated by links.
	var texty []*goquery.Selection
	doc.Find("p, pre, td").Each(func(_ int, s *goquery.Selection) {
		if set.Stats(s.Text()).StopwordCount > 2 && !highLinkDensity(s, set) {
			texty = append(texty, s)
		}
	})
	if len(texty) == 0 {
		return Result{}
	}

	// Scores and child-counts are keyed by the underlying DOM node for identity;
	// selByNode lets us recover a goquery.Selection for the winner.
	scoreByNode := map[*html.Node]float64{}
	countByNode := map[*html.Node]int{}
	selByNode := map[*html.Node]*goquery.Selection{}
	var parents []*html.Node

	n := len(texty)
	bottomNegThreshold := float64(n) * 0.25
	startingBoost := 1.0
	var negativeScoring float64

	for i, node := range texty {
		var boost float64

		// Positional boost: reward early prose paragraphs, decaying each time.
		if isBoostable(node, set) {
			boost = (1.0 / startingBoost) * 50.0
			startingBoost++
		}

		// End-of-article penalty: the last ~25% of candidates get pushed down,
		// where "read more"/related filler tends to cluster.
		if n > 15 && float64(n-i) <= bottomNegThreshold {
			booster := bottomNegThreshold - float64(n-i)
			boost = -(booster * booster)
			if math.Abs(boost)+negativeScoring > 40 {
				boost = 5
			}
		}

		upscore := float64(set.Stats(node.Text()).StopwordCount) + boost

		parent := node.Parent()
		pn := nodeOf(parent)
		if pn == nil {
			continue
		}
		if _, seen := scoreByNode[pn]; !seen {
			parents = append(parents, pn)
			selByNode[pn] = parent
		}
		scoreByNode[pn] += upscore
		countByNode[pn]++

		grand := parent.Parent()
		if gn := nodeOf(grand); gn != nil {
			if _, seen := scoreByNode[gn]; !seen {
				parents = append(parents, gn)
				selByNode[gn] = grand
			}
			scoreByNode[gn] += upscore / 2
			countByNode[gn]++
		}
	}

	// 5. The highest-scoring container is the article body.
	var top *html.Node
	best := math.Inf(-1)
	for _, p := range parents {
		if s := scoreByNode[p]; s > best {
			best = s
			top = p
		}
	}
	if top == nil {
		return Result{}
	}

	topSel := selByNode[top]
	cleanBody(topSel, set, opts)
	return Result{Text: nodeText(topSel, opts), TopNode: topSel}
}

// highLinkDensity reports whether sel is dominated by link text, using the
// original goose score: (linkWords/totalWords) * numberOfLinks >= 1.
func highLinkDensity(sel *goquery.Selection, _ *stopwords.Set) bool {
	links := sel.Find("a")
	if links.Length() == 0 {
		return false
	}
	words := wordCount(sel.Text())
	if words == 0 {
		return false
	}
	linkWords := 0
	links.Each(func(_ int, a *goquery.Selection) {
		linkWords += wordCount(a.Text())
	})
	score := (float64(linkWords) / float64(words)) * float64(links.Length())
	return score >= 1.0
}

// isBoostable reports whether a node deserves the positional boost: it qualifies
// when a nearby (within 3) preceding <p> sibling is itself stopword-dense
// (>5), i.e. we are inside a run of real paragraphs.
func isBoostable(sel *goquery.Selection, set *stopwords.Set) bool {
	const maxStepsAway = 3
	stepsAway := 0
	for prev := sel.Prev(); prev.Length() > 0; prev = prev.Prev() {
		if goquery.NodeName(prev) == "p" {
			if stepsAway >= maxStepsAway {
				return false
			}
			if set.Stats(prev.Text()).StopwordCount > 5 {
				return true
			}
			stepsAway++
		}
	}
	return false
}

// nodeOf returns the single underlying DOM node of a selection, or nil.
func nodeOf(sel *goquery.Selection) *html.Node {
	if sel == nil || sel.Length() == 0 {
		return nil
	}
	return sel.Get(0)
}
