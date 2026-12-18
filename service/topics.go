// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/rangertaha/gnews/internal/iptc"
	"github.com/rangertaha/gnews/internal/ollama"
	"github.com/rangertaha/gnews/store"
)

// tagWindow is how far back new articles are embedded and tagged.
const tagWindow = 7 * 24 * time.Hour

// topicLoop embeds new articles and tags them with IPTC Media Topics
// every Ollama.Every, until ctx ends.
func (s *Service) topicLoop(ctx context.Context) {
	c := ollama.New(s.conf().Ollama.URL)
	t := time.NewTicker(s.conf().Ollama.Every.D())
	defer t.Stop()
	for {
		if n, err := s.TagTopics(ctx, c); err != nil {
			s.log.Warn("cannot tag topics", "err", err)
		} else if n > 0 {
			s.log.Info("tagged articles with topics", "articles", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// entityEvery is how often entityLoop merges short names.
const entityEvery = 10 * time.Minute

// entityLoop merges lone surnames and acronyms into the one full name that
// fits them, every few minutes: a surname seen before its full name was
// otherwise kept as an entity of its own ("Starmer" beside "Keir
// Starmer"). With no embedding model only single fits are merged.
func (s *Service) entityLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	// Short names are read in turn, every one in time; after a full pass
	// only those that may have changed since its start.
	var after uint
	var since, passStart time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if after == 0 {
			passStart = s.now()
		}
		merged, last, err := s.store.ReconcileEntitiesSince("", since, after, 2000)
		after = last
		if err == nil && last == 0 {
			since = passStart
		}
		if err != nil {
			s.log.Warn("cannot merge short names", "err", err)
		} else if len(merged) > 0 {
			s.metrics.entity.merges.Add(float64(len(merged)))
			s.log.Info("merged short-form entities", "merges", len(merged))
		}
	}
}

// articleText is what an article is embedded on: its title, description
// and the start of its text.
func articleText(a store.Article) string {
	text := a.Text
	if len(text) > 1200 {
		text = text[:1200]
	}
	return "classification: " + strings.Join([]string{a.Title, a.Description, text}, "\n")
}

// TagTopics embeds the articles saved in the last week that have no
// embedding, then tags every embedded, untagged one with its topics. It
// returns how many articles it tagged.
func (s *Service) TagTopics(ctx context.Context, c *ollama.Client) (int, error) {
	model := s.conf().Ollama.EmbedModel
	topics, err := s.topicVectors(ctx, c, model)
	if err != nil {
		return 0, err
	}
	since := s.now().Add(-tagWindow)
	for {
		arts, err := s.store.Unembedded(model, since, s.conf().Ollama.Batch)
		if err != nil || len(arts) == 0 {
			if err != nil {
				return 0, err
			}
			break
		}
		texts := make([]string, len(arts))
		for i, a := range arts {
			texts[i] = articleText(a)
		}
		vecs, err := c.Embed(ctx, model, texts)
		if err != nil {
			return 0, err
		}
		for i, a := range arts {
			if err := s.store.SaveVector(a.ID, model, vecs[i], s.now()); err != nil {
				return 0, err
			}
		}
	}
	vecs, err := s.store.VectorsSince(model, since)
	if err != nil {
		return 0, err
	}
	if err := s.tagStories(topics, vecs, since); err != nil {
		return 0, err
	}
	if err := s.tagEntities(model, topics); err != nil {
		return 0, err
	}
	ids, err := s.store.Untagged(model, since, 10000)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		tags := Classify(vecs[id], topics, float32(s.conf().Ollama.MinScore))
		for i := range tags {
			tags[i].Model, tags[i].TaggedAt = model, s.now()
		}
		if err := s.store.TagArticle(id, tags); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// topicVectors returns every IPTC topic's embedding, embedding (once) the
// ones the store does not hold yet.
func (s *Service) topicVectors(ctx context.Context, c *ollama.Client, model string) (map[string][]float32, error) {
	have, err := s.store.TopicVectors(model)
	if err != nil {
		return nil, err
	}
	var codes, texts []string
	for _, t := range iptc.Topics() {
		if _, ok := have[t.Code]; !ok {
			codes = append(codes, t.Code)
			texts = append(texts, "classification: "+t.Text())
		}
	}
	for i := 0; i < len(codes); i += 64 {
		j := min(i+64, len(codes))
		vecs, err := c.Embed(ctx, model, texts[i:j])
		if err != nil {
			return nil, err
		}
		for k, v := range vecs {
			if err := s.store.SaveTopicVector(codes[i+k], model, v); err != nil {
				return nil, err
			}
			have[codes[i+k]] = v
		}
	}
	return have, nil
}

// Classify tags an article's embedding with IPTC topics: always the
// closest top-level topic, and the closest topic at levels 2 and 3 (with
// its own top-level ancestor, if that differs) when it scores at least
// minScore.
func Classify(vec []float32, topics map[string][]float32, minScore float32) []store.ArticleTopic {
	if len(vec) == 0 {
		return nil
	}
	var bestTop, bestSub string
	var topScore, subScore float32 = -2, -2
	for code, tv := range topics {
		t, ok := iptc.Get(code)
		if !ok || t.Level > 3 {
			continue
		}
		sc := ollama.Cosine(vec, tv)
		// Ties go to the lower code, so the tags do not depend on map order.
		if t.Level == 1 && (sc > topScore || sc == topScore && code < bestTop) {
			bestTop, topScore = code, sc
		}
		if t.Level > 1 && (sc > subScore || sc == subScore && code < bestSub) {
			bestSub, subScore = code, sc
		}
	}
	if bestTop == "" {
		return nil
	}
	tags := []store.ArticleTopic{{Code: bestTop, Score: topScore}}
	if bestSub != "" && subScore >= minScore {
		tags = append(tags, store.ArticleTopic{Code: bestSub, Score: subScore})
		if root := iptc.Path(bestSub)[0].Code; root != bestTop {
			tags = append(tags, store.ArticleTopic{Code: root, Score: ollama.Cosine(vec, topics[root])})
		}
	}
	return tags
}

// DefaultStoryTopics is how many topics a story is tagged with unless
// ollama.story_topics says otherwise.
const DefaultStoryTopics = 5

// tagStories tags every story without topics with the ollama.story_topics
// topics closest to the mean of its sources' embeddings. A story whose
// sources have no embedding yet waits for the next pass.
func (s *Service) tagStories(topics map[string][]float32, vecs map[uint][]float32, since time.Time) error {
	ids, err := s.store.UntaggedStories(since, 1000)
	if err != nil {
		return err
	}
	for _, id := range ids {
		srcs, err := s.store.StorySources(id)
		if err != nil {
			return err
		}
		var group [][]float32
		for _, src := range srcs {
			if v, ok := vecs[src.ArticleID]; ok {
				group = append(group, v)
			}
		}
		if len(group) == 0 {
			continue
		}
		if err := s.store.TagStory(id, TopTopics(Mean(group), topics, s.conf().Ollama.StoryTopics)); err != nil {
			return err
		}
	}
	return nil
}

// tagEntities merges short-form entities into the full names their
// vectors show they are, then gives entities whose vectors moved their
// closest IPTC topics.
func (s *Service) tagEntities(model string, topics map[string][]float32) error {
	merged, err := s.store.ReconcileEntities(model, 500)
	if err != nil {
		return err
	}
	if len(merged) > 0 {
		s.metrics.entity.merges.Add(float64(len(merged)))
		s.log.Info("merged short-form entities", "merges", len(merged))
	}
	vecs, err := s.store.UntaggedEntities(model, 1000)
	if err != nil {
		return err
	}
	n := s.conf().Ollama.StoryTopics
	for id, v := range vecs {
		top := TopTopics(v, topics, n)
		tags := make([]store.EntityTopic, len(top))
		for i, t := range top {
			tags[i] = store.EntityTopic{Code: t.Code, Score: t.Score}
		}
		if err := s.store.TagEntity(id, model, tags); err != nil {
			return err
		}
	}
	return nil
}

// Mean is the element-wise mean of vectors of one length.
func Mean(vectors [][]float32) []float32 {
	if len(vectors) == 0 {
		return nil
	}
	out := make([]float32, len(vectors[0]))
	for _, v := range vectors {
		for i := range min(len(v), len(out)) {
			out[i] += v[i]
		}
	}
	for i := range out {
		out[i] /= float32(len(vectors))
	}
	return out
}

// TopTopics returns the n topics (at any level) closest to vec, closest
// first.
func TopTopics(vec []float32, topics map[string][]float32, n int) []store.StoryTopic {
	all := make([]store.StoryTopic, 0, len(topics))
	for code, tv := range topics {
		all = append(all, store.StoryTopic{Code: code, Score: ollama.Cosine(vec, tv)})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].Code < all[j].Code
	})
	return all[:min(n, len(all))]
}
