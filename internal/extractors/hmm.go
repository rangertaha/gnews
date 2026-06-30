// SPDX-License-Identifier: MIT

package extractors

import (
	"math"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// The HMM body extractor. See docs/hmm.md for the full derivation.
//
// We model the page's blocks (in document order) as a sequence of observations
// emitted by a 2-state hidden process: each block is either Content or
// Boilerplate. The transition probabilities make "content" sticky, encoding the
// fact that an article body is a single contiguous run — a prior the per-block
// density heuristic lacks. We decode the most likely state sequence with
// Viterbi and join the Content blocks.
//
// The parameters are hand-set (train-free), keeping faith with the library's
// zero-data philosophy. They live in HMMParams so a future version could learn
// them or swap in a CRF without touching the decoder.

const (
	stateBoiler  = 0
	stateContent = 1
	numStates    = 2
)

// HMMParams holds the (hand-tuned) probabilities and emission weights.
type HMMParams struct {
	// InitContent is the prior probability the first block is content. Pages
	// typically open with nav/boilerplate, so this is low.
	InitContent float64
	// TransCC / TransBB are the self-transition probabilities. High values make
	// each state sticky, which is what enforces a contiguous content run.
	TransCC float64
	TransBB float64

	// Emission weights map a block's features to a "contentness" score.
	StopwordPivot  float64 // stopword ratio considered neutral
	StopwordWeight float64 // pull from stopword density
	LengthWeight   float64 // pull from block length
	LinkWeight     float64 // push from link density
}

// DefaultHMMParams returns sensible, hand-tuned defaults.
func DefaultHMMParams() HMMParams {
	return HMMParams{
		InitContent:    0.20,
		TransCC:        0.92,
		TransBB:        0.85,
		StopwordPivot:  0.30,
		StopwordWeight: 6.0,
		LengthWeight:   1.2,
		LinkWeight:     4.0,
	}
}

// HMM extracts the article body by Viterbi-decoding the block sequence.
func HMM(doc *goquery.Document, set *stopwords.Set, params HMMParams, opts Options) Result {
	blocks := Segment(doc, set)
	if len(blocks) == 0 {
		return Result{}
	}

	labels := viterbi(blocks, params)

	var content []Block
	for i, b := range blocks {
		if labels[i] == stateContent {
			content = append(content, b)
		}
	}
	if len(content) == 0 {
		return Result{}
	}
	return Result{Text: joinBlocks(content, opts)}
}

// viterbi returns the most likely state (stateContent/stateBoiler) for each
// block. Computation is in log-space to avoid floating-point underflow.
func viterbi(blocks []Block, p HMMParams) []int {
	n := len(blocks)

	logInit := [numStates]float64{
		stateBoiler:  math.Log(1 - p.InitContent),
		stateContent: math.Log(p.InitContent),
	}
	// trans[from][to]
	var trans [numStates][numStates]float64
	trans[stateContent][stateContent] = math.Log(p.TransCC)
	trans[stateContent][stateBoiler] = math.Log(1 - p.TransCC)
	trans[stateBoiler][stateBoiler] = math.Log(p.TransBB)
	trans[stateBoiler][stateContent] = math.Log(1 - p.TransBB)

	emit := func(i, state int) float64 {
		x := contentness(blocks[i], p)
		if state == stateContent {
			return math.Log(x)
		}
		return math.Log(1 - x)
	}

	delta := make([][numStates]float64, n)
	psi := make([][numStates]int, n)

	for s := 0; s < numStates; s++ {
		delta[0][s] = logInit[s] + emit(0, s)
	}
	for i := 1; i < n; i++ {
		for s := 0; s < numStates; s++ {
			bestPrev, bestVal := 0, math.Inf(-1)
			for prev := 0; prev < numStates; prev++ {
				if v := delta[i-1][prev] + trans[prev][s]; v > bestVal {
					bestVal, bestPrev = v, prev
				}
			}
			delta[i][s] = bestVal + emit(i, s)
			psi[i][s] = bestPrev
		}
	}

	labels := make([]int, n)
	if delta[n-1][stateContent] >= delta[n-1][stateBoiler] {
		labels[n-1] = stateContent
	} else {
		labels[n-1] = stateBoiler
	}
	for i := n - 2; i >= 0; i-- {
		labels[i] = psi[i+1][labels[i+1]]
	}
	return labels
}

// contentness maps a block's features to a probability in (0,1) that it is
// article content. It blends stopword density (up), block length (up), link
// density (down), and a small per-tag bias through a logistic squash. The result
// is clamped away from 0/1 so its log stays finite.
func contentness(b Block, p HMMParams) float64 {
	lengthScore := math.Min(float64(b.WordCount)/25.0, 1.0)
	z := p.StopwordWeight*(b.StopwordRatio()-p.StopwordPivot) +
		p.LengthWeight*lengthScore -
		p.LinkWeight*b.LinkDensity() +
		tagBias(b.Tag)

	x := 1.0 / (1.0 + math.Exp(-z))
	const eps = 1e-6
	return math.Max(eps, math.Min(1-eps, x))
}

// tagBias nudges the contentness score by element type: paragraphs lean content,
// list/table cells lean boilerplate.
func tagBias(tag string) float64 {
	switch tag {
	case "p", "blockquote", "pre":
		return 0.5
	case "li", "td":
		return -0.5
	default:
		return 0
	}
}
