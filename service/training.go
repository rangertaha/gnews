// SPDX-License-Identifier: MIT

package service

import (
	"fmt"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/extractors"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/internal/stopwords"
	"github.com/rangertaha/newspaper/store"
)

// TrainingBlock is one block of a kept page, as the body model sees it.
type TrainingBlock struct {
	Index     int
	Tag       string
	Text      string
	Score     float64 // the body model's smoothed chance it is article text
	Extracted bool    // in the text the extractor gives now
	Labeled   bool    // in the page's label
}

// bodyModel is the body model in use.
func (s *Service) bodyModel() *learn.Model {
	s.bodyMu.Lock()
	defer s.bodyMu.Unlock()
	if s.body != nil {
		return s.body
	}
	return learn.BodyModel()
}

// pageContext parses a kept page into the body model's blocks.
func pageContext(p *store.TrainingPage) (extractors.BodyContext, error) {
	html, err := p.HTML()
	if err != nil {
		return extractors.BodyContext{}, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return extractors.BodyContext{}, err
	}
	lang := p.Language
	if lang == "" {
		lang = "en"
	}
	return extractors.NewBodyContext(doc, stopwords.For(lang), extractors.Options{MinWordCount: 30, MinSentenceLength: 3}), nil
}

// TrainingBlocks splits a kept page into blocks with the model's scores.
func (s *Service) TrainingBlocks(p *store.TrainingPage) ([]TrainingBlock, error) {
	c, err := pageContext(p)
	if err != nil {
		return nil, err
	}
	m := s.bodyModel()
	probs := make([]float64, len(c.Blocks))
	for i := range c.Blocks {
		probs[i] = m.Score(extractors.BlockFeatures(c, i))
	}
	probs = extractors.Smooth(probs, extractors.SmoothWeight)
	out := make([]TrainingBlock, len(c.Blocks))
	for i, b := range c.Blocks {
		out[i] = TrainingBlock{Index: i, Tag: b.Tag, Text: b.Text, Score: probs[i],
			Extracted: c.InText[i] || probs[i] >= extractors.AddThreshold,
			Labeled:   p.Labeled() && !p.NotArticle && b.Text != "" && strings.Contains(p.Label, b.Text)}
	}
	return out, nil
}

// LabelPage labels a kept page: the blocks at these indexes are its article
// text, or it has none.
func (s *Service) LabelPage(id uint, blocks []int, notArticle bool, by string) (*store.TrainingPage, error) {
	p, err := s.store.GetTrainingPage(id)
	if err != nil {
		return nil, err
	}
	if by == "" {
		by = "unknown"
	}
	var label string
	switch {
	case notArticle && len(blocks) > 0:
		return nil, fmt.Errorf("%w: give blocks or not_article, not both", ErrInvalidRequest)
	case !notArticle && len(blocks) == 0:
		return nil, fmt.Errorf("%w: give the article's blocks, or not_article", ErrInvalidRequest)
	case !notArticle:
		c, err := pageContext(p)
		if err != nil {
			return nil, err
		}
		parts := make([]string, 0, len(blocks))
		seen := map[int]bool{}
		for _, i := range blocks {
			if i < 0 || i >= len(c.Blocks) {
				return nil, fmt.Errorf("%w: block %d: the page has blocks 0 to %d", ErrInvalidRequest, i, len(c.Blocks)-1)
			}
			if !seen[i] {
				seen[i] = true
				parts = append(parts, c.Blocks[i].Text)
			}
		}
		label = strings.Join(parts, "\n\n")
	}
	if err := s.store.LabelTrainingPage(id, label, notArticle, by, s.now()); err != nil {
		return nil, err
	}
	return s.store.GetTrainingPage(id)
}
