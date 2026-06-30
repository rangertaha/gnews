// SPDX-License-Identifier: MIT

// Package topics implements Latent Dirichlet Allocation (LDA) with collapsed
// Gibbs sampling. LDA is unsupervised and corpus-level: it discovers latent
// "topics" (distributions over words) by observing how words co-occur across
// many documents. It is therefore meaningless on a single article — run it over
// a collection (e.g. the articles a Source crawl produced). See docs/nlp.md and
// docs/sources.md.
//
// Like the rest of the library, this is train-free in the sense that it needs no
// labels: the topics emerge from the corpus itself.
package topics

import (
	"math/rand"
	"sort"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// Topic is one discovered topic: its highest-probability words with weights.
type Topic struct {
	Words   []string
	Weights []float64
}

// Params configures the sampler. Defaults come from DefaultParams.
type Params struct {
	Iterations int     // Gibbs sweeps over the corpus
	Alpha      float64 // document-topic smoothing (Dirichlet prior)
	Beta       float64 // topic-word smoothing (Dirichlet prior)
	TopWords   int     // words reported per topic
	Seed       int64   // RNG seed for reproducibility
}

// DefaultParams returns reasonable defaults for news-sized corpora.
func DefaultParams() Params {
	return Params{
		Iterations: 300,
		Alpha:      0.1,
		Beta:       0.01,
		TopWords:   10,
		Seed:       1,
	}
}

// Model fits k topics over docs and returns them. Words are filtered through the
// language's stopword set (and minimum length) so topics are made of
// content-bearing terms. Returns nil if there is nothing to model.
func Model(docs []string, lang string, k int, p Params) []Topic {
	if k < 1 {
		k = 1
	}
	set := stopwords.For(lang)

	// Build the vocabulary and convert each document to a slice of word IDs.
	vocab := map[string]int{}
	var words []string
	corpus := make([][]int, 0, len(docs))
	for _, d := range docs {
		var doc []int
		for _, w := range set.Tokenize(d) {
			if set.Has(w) || len(w) < 3 || isNumeric(w) {
				continue
			}
			id, ok := vocab[w]
			if !ok {
				id = len(words)
				vocab[w] = id
				words = append(words, w)
			}
			doc = append(doc, id)
		}
		if len(doc) > 0 {
			corpus = append(corpus, doc)
		}
	}

	V := len(words)
	D := len(corpus)
	if V == 0 || D == 0 {
		return nil
	}
	if k > V {
		k = V
	}

	rng := rand.New(rand.NewSource(p.Seed))

	// Count tables for collapsed Gibbs sampling.
	nDocTopic := make([][]int, D)  // topic counts per document
	nWordTopic := make([][]int, V) // topic counts per word
	nTopic := make([]int, k)       // total tokens per topic
	for d := range nDocTopic {
		nDocTopic[d] = make([]int, k)
	}
	for w := range nWordTopic {
		nWordTopic[w] = make([]int, k)
	}

	// Random initial topic assignment for every token.
	assign := make([][]int, D)
	for d, doc := range corpus {
		assign[d] = make([]int, len(doc))
		for i, w := range doc {
			t := rng.Intn(k)
			assign[d][i] = t
			nDocTopic[d][t]++
			nWordTopic[w][t]++
			nTopic[t]++
		}
	}

	betaSum := p.Beta * float64(V)
	probs := make([]float64, k)

	// Gibbs sweeps: resample each token's topic conditioned on all others.
	for it := 0; it < p.Iterations; it++ {
		for d, doc := range corpus {
			for i, w := range doc {
				t := assign[d][i]
				// Remove the current token from the counts.
				nDocTopic[d][t]--
				nWordTopic[w][t]--
				nTopic[t]--

				// Full conditional p(topic | rest) ∝
				//   (nDocTopic+alpha) * (nWordTopic+beta) / (nTopic+beta*V)
				var cumulative float64
				for tt := 0; tt < k; tt++ {
					probs[tt] = (float64(nDocTopic[d][tt]) + p.Alpha) *
						(float64(nWordTopic[w][tt]) + p.Beta) /
						(float64(nTopic[tt]) + betaSum)
					cumulative += probs[tt]
				}

				// Sample a new topic from the (unnormalised) distribution.
				r := rng.Float64() * cumulative
				newT := k - 1
				for tt := 0; tt < k; tt++ {
					r -= probs[tt]
					if r <= 0 {
						newT = tt
						break
					}
				}

				// Re-add the token under its new topic.
				assign[d][i] = newT
				nDocTopic[d][newT]++
				nWordTopic[w][newT]++
				nTopic[newT]++
			}
		}
	}

	return topWords(nWordTopic, words, nTopic, k, p)
}

// topWords turns the word-topic counts into the per-topic top-word lists.
func topWords(nWordTopic [][]int, words []string, nTopic []int, k int, p Params) []Topic {
	betaSum := p.Beta * float64(len(words))
	topics := make([]Topic, k)

	for t := 0; t < k; t++ {
		type ww struct {
			word   string
			weight float64
		}
		ranked := make([]ww, 0, len(words))
		denom := float64(nTopic[t]) + betaSum
		for w, word := range words {
			phi := (float64(nWordTopic[w][t]) + p.Beta) / denom
			ranked = append(ranked, ww{word, phi})
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].weight != ranked[j].weight {
				return ranked[i].weight > ranked[j].weight
			}
			return ranked[i].word < ranked[j].word
		})

		n := p.TopWords
		if n > len(ranked) {
			n = len(ranked)
		}
		topics[t].Words = make([]string, n)
		topics[t].Weights = make([]float64, n)
		for i := 0; i < n; i++ {
			topics[t].Words[i] = ranked[i].word
			topics[t].Weights[i] = ranked[i].weight
		}
	}
	return topics
}

func isNumeric(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
