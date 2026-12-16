// SPDX-License-Identifier: MIT

package newspaper

import (
	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/extractors"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/internal/stopwords"
	"github.com/rangertaha/newspaper/internal/urls"
)

// This file holds the built-in implementations of the extraction interfaces.
// Each is a thin adapter that resolves the stopword set, calls the pure function
// in internal/extractors, and translates the result into the public types. This
// is the seam that keeps the algorithms in internal/ (testable, no root import)
// while exposing a small, stable public API.

// densityStrategy is the default ContentExtractor: the newspaper3k-faithful
// stopword-density heuristic.
type densityStrategy struct{}

func (densityStrategy) Name() string { return "density" }

func (densityStrategy) Extract(doc *goquery.Document, lang string, cfg *Config) (ContentResult, error) {
	set := stopwords.For(lang)
	r := extractors.Density(doc, set, optionsFrom(cfg))
	return ContentResult{Text: r.Text, TopNode: r.TopNode}, nil
}

// hmmStrategy is the train-free HMM ContentExtractor (Viterbi over the block
// sequence).
type hmmStrategy struct{}

func (hmmStrategy) Name() string { return "hmm" }

func (hmmStrategy) Extract(doc *goquery.Document, lang string, cfg *Config) (ContentResult, error) {
	set := stopwords.For(lang)
	r := extractors.HMM(doc, set, extractors.DefaultHMMParams(), optionsFrom(cfg))
	return ContentResult{Text: r.Text, TopNode: r.TopNode}, nil
}

// learnedStrategy is the default ContentExtractor: the density heuristic
// plus the blocks the trained body model is sure it missed.
type learnedStrategy struct {
	m *learn.Model // nil for the shipped model
}

func (learnedStrategy) Name() string { return "learned" }

func (s learnedStrategy) Extract(doc *goquery.Document, lang string, cfg *Config) (ContentResult, error) {
	m := s.m
	if m == nil {
		m = learn.BodyModel()
	}
	set := stopwords.For(lang)
	r := extractors.Learned(doc, set, m, extractors.AddThreshold, optionsFrom(cfg))
	return ContentResult{Text: r.Text, TopNode: r.TopNode}, nil
}

// LearnedExtractor returns the learned ContentExtractor with a body model
// other than the shipped one: one encoded by a service that retrained it
// from labelled pages.
func LearnedExtractor(model []byte) (ContentExtractor, error) {
	m := learn.NewModel()
	if err := m.UnmarshalBinary(model); err != nil {
		return nil, err
	}
	return learnedStrategy{m: m}, nil
}

// defaultMetadataExtractor recovers title/author/date/etc.
type defaultMetadataExtractor struct{}

func (defaultMetadataExtractor) Extract(doc *goquery.Document, pageURL string) Metadata {
	m := extractors.ExtractMetadata(doc, pageURL)
	return Metadata{
		Title:        m.Title,
		Authors:      m.Authors,
		PublishDate:  m.PublishDate,
		Description:  m.Description,
		MetaKeywords: m.MetaKeywords,
		Language:     m.Language,
		Canonical:    m.Canonical,
		Favicon:      m.Favicon,
		SiteName:     m.SiteName,
		Publisher:    m.Publisher,
		OrgAuthors:   m.OrgAuthors,
		Tags:         m.Tags,
		MetaImage:    m.MetaImage,
		Type:         m.Type,
		Typed:        m.Typed,
		Data:         m.Data,
	}
}

// defaultMediaExtractor finds the top image and other media.
type defaultMediaExtractor struct{}

func (defaultMediaExtractor) Extract(doc *goquery.Document, body *goquery.Selection, pageURL string) MediaResult {
	m := extractors.ExtractMedia(doc, body, pageURL)
	return MediaResult{TopImage: m.TopImage, Images: m.Images, Movies: m.Movies}
}

// defaultURLClassifier delegates to the URL-shape heuristic.
type defaultURLClassifier struct{}

func (defaultURLClassifier) IsArticle(rawURL string) bool { return urls.IsArticle(rawURL) }

// optionsFrom maps the public Config onto the internal extractor Options.
func optionsFrom(cfg *Config) extractors.Options {
	return extractors.Options{
		MinWordCount:      cfg.MinWordCount,
		MinSentenceLength: cfg.MinSentenceLength,
	}
}
