// SPDX-License-Identifier: MIT

package newspaper

import (
	"github.com/rangertaha/newspaper/internal/nlp"
	"github.com/rangertaha/newspaper/internal/stopwords"
	"github.com/rangertaha/newspaper/internal/topics"
)

// Languages returns the ISO-639-1 codes of the stopword sets bundled in the
// binary. These are the languages extraction and NLP fully support.
func Languages() []string {
	return stopwords.Available()
}

// Topics runs the configured TopicModeler (LDA by default) over a corpus of
// document texts and returns k topics. Topic modeling is a corpus-level method:
// pass several articles, not one.
func (c *Config) Topics(docs []string, lang string, k int) []Topic {
	return c.topicModeler().Topics(docs, lang, k)
}

// Built-in implementations of the NLP and topic-modeling interfaces. Each adapts
// the pure functions in internal/nlp and internal/topics to the public types.

// defaultKeyworder ranks terms by frequency with a title bonus.
type defaultKeyworder struct{}

func (defaultKeyworder) Keywords(title, text, lang string, max int) []string {
	return nlp.Keywords(title, text, lang, max)
}

func (defaultKeyworder) KeywordScores(title, text, lang string, max int) map[string]float64 {
	out := map[string]float64{}
	for _, s := range nlp.ScoredKeywords(title, text, lang, max) {
		out[s.Word] = s.Score
	}
	return out
}

// defaultSummarizer scores sentences (Luhn + title overlap + position).
type defaultSummarizer struct{}

func (defaultSummarizer) Summarize(title, text, lang string, sentences int) string {
	return nlp.Summarize(title, text, lang, sentences)
}

// defaultEntityRecognizer is the heuristic proper-noun NER.
type defaultEntityRecognizer struct{}

func (defaultEntityRecognizer) Entities(text, lang string) []Entity {
	ents := nlp.Entities(text, lang)
	out := make([]Entity, len(ents))
	for i, e := range ents {
		out[i] = Entity{Text: e.Text, Type: e.Type, Count: e.Count}
	}
	return out
}

// defaultTopicModeler fits LDA with default sampler parameters.
type defaultTopicModeler struct{}

func (defaultTopicModeler) Topics(docs []string, lang string, k int) []Topic {
	ts := topics.Model(docs, lang, k, topics.DefaultParams())
	out := make([]Topic, len(ts))
	for i, t := range ts {
		out[i] = Topic{Words: t.Words, Weights: t.Weights}
	}
	return out
}
