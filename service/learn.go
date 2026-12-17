// SPDX-License-Identifier: MIT

package service

import (
	"cmp"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/extractors"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/internal/stopwords"
	"github.com/rangertaha/newspaper/store"
)

// linkModelName is the link model's name in the store.
const linkModelName = "links"

// generalModelName is the stored general link model (see
// learn.GeneralLinkFeatures), exported for the next build to ship.
const generalModelName = "general"

// explore is the share of a run's limit given to links in the order the
// site listed them rather than the model's, so the model keeps seeing
// links it would rank low and can learn that it was wrong.
const explore = 0.2

// loadLinks loads the link models, or starts both from the general model
// the binary ships (untrained when none does): its weights hold on any
// site, and the per-site ones are learned on top.
func (s *Service) loadLinks() {
	s.links = s.loadLinkModel(linkModelName)
	s.general = s.loadLinkModel(generalModelName)
	s.metrics.linkExamples.Set(float64(s.links.Examples()))
}

func (s *Service) loadLinkModel(name string) *learn.LinkModel {
	data, err := s.store.LoadModel(name)
	if err != nil {
		s.log.Error("cannot load a link model", "model", name, "err", err)
	}
	if data != nil {
		m := learn.NewLinkModel()
		if err := m.UnmarshalBinary(data); err == nil {
			return m
		}
		s.log.Error("cannot read a link model; starting from the shipped one", "model", name, "err", err)
	}
	return learn.ShippedLinkModel()
}

// saveLinks stores the link models.
func (s *Service) saveLinks() {
	for name, m := range map[string]*learn.LinkModel{linkModelName: s.links, generalModelName: s.general} {
		data, err := m.MarshalBinary()
		if err == nil {
			err = s.store.SaveModel(name, data, m.Examples())
		}
		if err != nil {
			s.log.Error("cannot save a link model", "model", name, "err", err)
		}
	}
}

// priority is how promising a link is: the link model's score, plus 1 if
// it matches a watch, plus freshness (see freshBonus). It orders a crawl's
// links and the frontier's downloads across crawls, so breaking news goes
// out first everywhere.
func (s *Service) priority(a *newspaper.Article, now time.Time) float64 {
	sc := s.links.Score(learn.LinkFeatures(a.URL, a.Listed, now))
	if s.watchURL(a.URL) || s.watchListed(a.ListedTitle) {
		sc += 1
	}
	return sc + freshBonus(a.Listed, now)
}

// freshBonus favours news as it breaks: 0.6 for a link listed just now,
// halving every freshHalfLife, plus 0.1 for anything from the last two
// days. A link dated in the future counts as just listed; one never dated
// gets nothing.
func freshBonus(listed, now time.Time) float64 {
	if listed.IsZero() {
		return 0
	}
	age := max(now.Sub(listed), 0)
	if age >= 48*time.Hour {
		return 0
	}
	return 0.1 + 0.6*math.Exp2(-age.Hours()/freshHalfLife.Hours())
}

// freshHalfLife is how fast a link's freshness bonus fades.
const freshHalfLife = 3 * time.Hour

// rank orders a run's links, best first, and keeps at most limit: links
// whose words match a watch, then by the link model's score with a bonus
// for fresh links. A share of the limit goes to links in the site's own
// order (freshest first), for exploration.
func (s *Service) rank(due []*newspaper.Article, limit int) []*newspaper.Article {
	now := s.now()
	type scored struct {
		a     *newspaper.Article
		score float64
	}
	list := make([]scored, len(due))
	for i, a := range due {
		list[i] = scored{a, s.priority(a, now)}
	}
	if len(list) <= limit {
		slices.SortStableFunc(list, func(x, y scored) int { return cmp.Compare(y.score, x.score) })
		out := make([]*newspaper.Article, len(list))
		for i, x := range list {
			out[i] = x.a
		}
		return out
	}
	byScore := slices.Clone(list)
	slices.SortStableFunc(byScore, func(x, y scored) int { return cmp.Compare(y.score, x.score) })
	exploit := limit - int(float64(limit)*explore)
	taken := map[*newspaper.Article]bool{}
	out := make([]*newspaper.Article, 0, limit)
	for _, x := range byScore[:exploit] {
		out = append(out, x.a)
		taken[x.a] = true
	}
	// Exploration: the site's freshest remaining links, with some chance.
	r := rand.New(rand.NewPCG(uint64(now.UnixNano()), 7))
	rest := make([]*newspaper.Article, 0, len(list))
	for _, x := range list {
		if !taken[x.a] {
			rest = append(rest, x.a)
		}
	}
	for len(out) < limit && len(rest) > 0 {
		i := min(r.IntN(3), len(rest)-1) // mostly the freshest
		out = append(out, rest[i])
		rest = slices.Delete(rest, i, i+1)
	}
	return out
}

// runLearning counts what one run taught the link model, for the log.
type runLearning struct {
	mu        sync.Mutex
	examples  int
	hits      int
	predicted float64 // sum of the predicted chance of a hit
	logLoss   float64
}

// learnLink teaches the link model one fetch's outcome: a hit is a saved
// article that matched a watch (any saved article when there are no
// watches) and was published within the job's max_age.
func (s *Service) learnLink(j Job, a *newspaper.Article, saved, matched bool, stats *runLearning) {
	hit := saved && (matched || len(s.watchList()) == 0)
	if hit {
		maxAge := j.MaxAge.D()
		if maxAge <= 0 {
			maxAge = 7 * 24 * time.Hour
		}
		date := a.PublishDate
		if date.IsZero() {
			date = a.Listed
		}
		if !date.IsZero() && s.now().Sub(date) > maxAge {
			hit = false
		}
	}
	label := 0.0
	if hit {
		label = 1
	}
	p := s.links.Learn(learn.LinkFeatures(a.URL, a.Listed, s.now()), label)
	s.general.Learn(learn.GeneralLinkFeatures(a.URL, a.Listed, s.now()), label)
	s.metrics.linkExamples.Set(float64(s.links.Examples()))
	outcome := "miss"
	if hit {
		outcome = "hit"
	}
	s.metrics.linkOutcomes.WithLabelValues(outcome).Inc()
	stats.mu.Lock()
	defer stats.mu.Unlock()
	stats.examples++
	stats.predicted += p
	q := min(max(p, 1e-6), 1-1e-6)
	if hit {
		stats.hits++
		stats.logLoss -= logf(q)
	} else {
		stats.logLoss -= logf(1 - q)
	}
}

func logf(x float64) float64 { return math.Log(x) }

// keepForTraining keeps a sample of fetched pages for labelling, so the body
// model can be retrained on the sites the service actually crawls.
func (s *Service) keepForTraining(a *newspaper.Article, reason string) {
	if a.HTML == "" || rand.Float64() >= *s.conf().Training.Sample {
		return
	}
	err := s.store.KeepTrainingPage(a.URL, a.Language, reason, a.HTML, a.Text, s.conf().Training.Keep)
	switch {
	case err == nil:
		s.metrics.trainingKept.WithLabelValues(reason).Inc()
	case !errors.Is(err, store.ErrTrainingFull):
		s.log.Warn("cannot keep a training page", "url", a.URL, "err", err)
	}
}

// autoLabel keeps a page as a labelled example when its JSON-LD
// articleBody is on the page: the blocks holding it are the label.
func (s *Service) autoLabel(a *newspaper.Article) {
	if s.conf().Training.Auto < 0 || a.HTML == "" || !strings.Contains(a.HTML, "articleBody") {
		return
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(a.HTML))
	if err != nil {
		return
	}
	body := extractors.JSONLDBody(doc)
	if body == "" {
		return
	}
	lang := a.Language
	if lang == "" {
		lang = "en"
	}
	c := extractors.NewBodyContext(doc, stopwords.For(lang), extractors.Options{MinWordCount: 30, MinSentenceLength: 3})
	label, _, ok := extractors.AutoLabel(c, body)
	if !ok {
		return
	}
	err = s.store.KeepLabeledPage(a.URL, a.Language, "jsonld", a.HTML, label, "jsonld", s.now(), s.conf().Training.Auto)
	switch {
	case err == nil:
		s.metrics.trainingKept.WithLabelValues("jsonld").Inc()
	case !errors.Is(err, store.ErrTrainingFull):
		s.log.Warn("cannot keep a labelled page", "url", a.URL, "err", err)
	}
}
