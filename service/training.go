// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper"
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

// bodyModelName is the retrained body model's name in the store.
const bodyModelName = "body"

// bodyMeta is kept with a retrained body model.
type bodyMeta struct {
	Pages     int64   `json:"pages"`
	F1        float64 `json:"f1"`
	ShippedF1 float64 `json:"shipped_f1"`
	Labels    int64   `json:"labels"` // labelled pages when it was trained
}

// loadBody loads the body model the service retrained, if any.
func (s *Service) loadBody() {
	rec, err := s.store.GetModel(bodyModelName)
	if err != nil || rec == nil {
		if err != nil {
			s.log.Error("cannot load the body model", "err", err)
		}
		return
	}
	m := learn.NewModel()
	if err := m.UnmarshalBinary(rec.Data); err != nil {
		s.log.Error("cannot read the body model; using the shipped one", "err", err)
		return
	}
	ext, err := newspaper.LearnedExtractor(rec.Data)
	if err != nil {
		return
	}
	var meta bodyMeta
	_ = json.Unmarshal([]byte(rec.Meta), &meta)
	s.bodyMu.Lock()
	s.body, s.bodyExt = m, ext
	s.bodyInfo.at, s.bodyInfo.pages, s.bodyInfo.f1, s.bodyInfo.shippedF1 = rec.UpdatedAt, meta.Pages, meta.F1, meta.ShippedF1
	s.bodyInfo.labels = meta.Labels
	s.bodyMu.Unlock()
	s.metrics.bodyF1.Set(meta.F1)
}

// extractor is the content extractor for the retrained body model, or nil
// for the default.
func (s *Service) extractor() newspaper.ContentExtractor {
	s.bodyMu.Lock()
	defer s.bodyMu.Unlock()
	return s.bodyExt
}

// TrainResult is what one retraining of the body model did.
type TrainResult struct {
	Labeled   int     // labelled pages
	Train     int     // pages trained on
	Holdout   int     // pages held out to judge it
	F1        float64 // the new model's text F1 on the held-out pages
	ShippedF1 float64 // the shipped model's
	CurrentF1 float64 // the model in use's (the shipped one's if none was trained)
	Accepted  bool    // the new model is now in use
	Reason    string
}

// heldOut reports whether a page's site is one of the one in five held out
// to judge a retrained model. Holding out whole sites, not pages, keeps a
// site's layout from being both learned and tested.
func heldOut(rawURL string) bool {
	host := rawURL
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		host = strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(host))
	return h.Sum32()%5 == 0
}

// minLabels is the fewest labelled pages worth training on.
const minLabels = 10

// TrainBody retrains the body model from the labelled pages: it fine-tunes
// the shipped model on four in five of them and keeps the new model only
// if its text F1 on the fifth held out is at least the shipped model's and
// the current one's.
func (s *Service) TrainBody(ctx context.Context) (*TrainResult, error) {
	s.trainMu.Lock()
	defer s.trainMu.Unlock()
	pages, err := s.store.TrainingPages(true, 0)
	if err != nil {
		return nil, err
	}
	res := &TrainResult{Labeled: len(pages)}
	if len(pages) < minLabels {
		res.Reason = fmt.Sprintf("%d labelled pages; %d needed", len(pages), minLabels)
		return res, nil
	}
	type labelled struct {
		ctx   extractors.BodyContext
		feats []learn.Features
		ys    []float64
		gold  string
	}
	var train, hold []labelled
	for i := range pages {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		p := &pages[i]
		c, err := pageContext(p)
		if err != nil {
			continue
		}
		l := labelled{ctx: c, gold: p.Label}
		for j, b := range c.Blocks {
			l.feats = append(l.feats, extractors.BlockFeatures(c, j))
			y := 0.0
			if !p.NotArticle && b.Text != "" && strings.Contains(p.Label, b.Text) {
				y = 1
			}
			l.ys = append(l.ys, y)
		}
		if heldOut(p.URL) {
			hold = append(hold, l)
		} else {
			train = append(train, l)
		}
	}
	res.Train, res.Holdout = len(train), len(hold)
	if len(hold) < 2 || len(train) == 0 {
		res.Reason = "too few pages to hold some out"
		return res, nil
	}
	m := learn.BodyModel().Clone()
	r := rand.New(rand.NewPCG(uint64(len(pages)), 3))
	type ex struct {
		f learn.Features
		y float64
	}
	var all []ex
	for _, l := range train {
		for j := range l.feats {
			all = append(all, ex{l.feats[j], l.ys[j]})
		}
	}
	for range 4 {
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		for _, e := range all {
			m.Learn(e.f, e.y)
		}
	}
	current := s.bodyModel()
	for _, l := range hold {
		res.F1 += textF1(extractors.LearnedText(l.ctx, m, extractors.AddThreshold).Text, l.gold)
		res.ShippedF1 += textF1(extractors.LearnedText(l.ctx, learn.BodyModel(), extractors.AddThreshold).Text, l.gold)
		res.CurrentF1 += textF1(extractors.LearnedText(l.ctx, current, extractors.AddThreshold).Text, l.gold)
	}
	n := float64(len(hold))
	res.F1, res.ShippedF1, res.CurrentF1 = res.F1/n, res.ShippedF1/n, res.CurrentF1/n
	if res.F1 < res.ShippedF1 || res.F1 < res.CurrentF1 {
		res.Reason = "the new model scored lower on the held-out pages"
		s.log.Info("body model not retrained", "f1", res.F1, "shipped_f1", res.ShippedF1, "current_f1", res.CurrentF1,
			"labeled", res.Labeled)
		return res, nil
	}
	data, err := m.MarshalBinary()
	if err != nil {
		return nil, err
	}
	ext, err := newspaper.LearnedExtractor(data)
	if err != nil {
		return nil, err
	}
	meta, _ := json.Marshal(bodyMeta{Pages: int64(len(train)), F1: res.F1, ShippedF1: res.ShippedF1, Labels: int64(len(pages))})
	if err := s.store.SaveModelMeta(bodyModelName, data, m.Examples(), string(meta)); err != nil {
		return nil, err
	}
	s.bodyMu.Lock()
	s.body, s.bodyExt = m, ext
	s.bodyInfo.at, s.bodyInfo.pages, s.bodyInfo.f1, s.bodyInfo.shippedF1 = s.now(), int64(len(train)), res.F1, res.ShippedF1
	s.bodyInfo.labels = int64(len(pages))
	s.bodyMu.Unlock()
	s.metrics.bodyF1.Set(res.F1)
	res.Accepted, res.Reason = true, "in use"
	s.log.Info("body model retrained", "f1", res.F1, "shipped_f1", res.ShippedF1, "current_f1", res.CurrentF1,
		"train", res.Train, "holdout", res.Holdout)
	return res, nil
}

// retrainIfNew retrains the body model when pages were labelled since it
// was last trained: any new label for the schedule, or retrain_every new
// labels after a run (every).
func (s *Service) retrainIfNew(every bool) {
	l, _, err := s.store.TrainingCounts()
	if err != nil {
		return
	}
	s.bodyMu.Lock()
	last := s.bodyInfo.labels
	s.bodyMu.Unlock()
	if l < minLabels || l == last {
		return
	}
	if every && (s.conf().Training.RetrainEvery < 0 || l-last < int64(s.conf().Training.RetrainEvery)) {
		return
	}
	if !s.trainMu.TryLock() {
		return // a retraining is running
	}
	s.trainMu.Unlock()
	if _, err := s.TrainBody(s.runCtx); err != nil {
		s.log.Error("cannot retrain the body model", "err", err)
	}
}

var textWord = regexp.MustCompile(`[\p{L}\p{N}_]+`)

// textF1 is the token F1 of a text against the labelled one.
func textF1(pred, gold string) float64 {
	p, g := map[string]int{}, map[string]int{}
	np, ng := 0, 0
	for _, t := range textWord.FindAllString(strings.ToLower(pred), -1) {
		p[t]++
		np++
	}
	for _, t := range textWord.FindAllString(strings.ToLower(gold), -1) {
		g[t]++
		ng++
	}
	if np == 0 || ng == 0 {
		if np == ng {
			return 1
		}
		return 0
	}
	common := 0
	for t, c := range p {
		common += min(c, g[t])
	}
	if common == 0 {
		return 0
	}
	pr, rc := float64(common)/float64(np), float64(common)/float64(ng)
	return 2 * pr * rc / (pr + rc)
}
