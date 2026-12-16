// SPDX-License-Identifier: MIT

package store

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ArticleTopic is an IPTC Media Topic an article was tagged with.
type ArticleTopic struct {
	ArticleID uint      `gorm:"primaryKey;autoIncrement:false" json:"article_id"`
	Code      string    `gorm:"primaryKey;index" json:"code"` // IPTC Media Topic code, e.g. "11000000"
	Score     float32   `json:"score"`                        // cosine similarity of the article and the topic
	Model     string    `json:"model"`                        // the embedding model that scored it
	TaggedAt  time.Time `json:"tagged_at"`
}

// TopicVector is an IPTC topic's embedding under a model, kept so the
// taxonomy is embedded once.
type TopicVector struct {
	Code   string `gorm:"primaryKey" json:"code"`
	Model  string `gorm:"primaryKey" json:"model"`
	Vector []byte `json:"-"`
}

// TopicVectors returns the stored topic embeddings under model, by code.
func (s *Store) TopicVectors(model string) (map[string][]float32, error) {
	var rows []TopicVector
	err := s.db.Where("model = ?", model).Find(&rows).Error
	out := make(map[string][]float32, len(rows))
	for _, r := range rows {
		out[r.Code] = DecodeVector(r.Vector)
	}
	return out, err
}

// SaveTopicVector stores a topic's embedding under model.
func (s *Store) SaveTopicVector(code, model string, v []float32) error {
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&TopicVector{Code: code, Model: model, Vector: EncodeVector(v)}).Error
}

// TagArticle replaces an article's topics with tags.
func (s *Store) TagArticle(articleID uint, tags []ArticleTopic) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("article_id = ?", articleID).Delete(&ArticleTopic{}).Error; err != nil {
			return err
		}
		if len(tags) == 0 {
			return nil
		}
		for i := range tags {
			tags[i].ArticleID = articleID
		}
		return tx.Create(&tags).Error
	})
}

// ArticleTopics returns an article's topics, best first.
func (s *Store) ArticleTopics(articleID uint) ([]ArticleTopic, error) {
	var out []ArticleTopic
	err := s.db.Where("article_id = ?", articleID).Order("score DESC").Find(&out).Error
	return out, err
}

// Untagged returns up to limit articles saved since since that have an
// embedding under model but no topics yet, newest first.
func (s *Store) Untagged(model string, since time.Time, limit int) ([]uint, error) {
	var ids []uint
	err := s.db.Model(&ArticleVector{}).
		Joins("JOIN articles ON articles.id = article_vectors.article_id").
		Where("article_vectors.model = ? AND julianday(articles.created_at) >= julianday(?)", model, since).
		Where("NOT EXISTS (SELECT 1 FROM article_topics t WHERE t.article_id = article_vectors.article_id)").
		Order("articles.created_at DESC").Limit(limit).
		Pluck("article_vectors.article_id", &ids).Error
	return ids, err
}

// TopicCount is how many articles carry a topic.
type TopicCount struct {
	Code     string `json:"code"`
	Articles int64  `json:"articles"`
}

// TopicCounts returns how many articles saved since since carry each
// topic, most first.
func (s *Store) TopicCounts(since time.Time) ([]TopicCount, error) {
	var out []TopicCount
	err := s.db.Model(&ArticleTopic{}).Select("article_topics.code AS code, COUNT(*) AS articles").
		Joins("JOIN articles ON articles.id = article_topics.article_id").
		Where("julianday(articles.created_at) >= julianday(?)", since).
		Group("article_topics.code").Order("articles DESC").Scan(&out).Error
	return out, err
}

// StoryTopic is one of the IPTC Media Topics a story is tagged with.
type StoryTopic struct {
	StoryID uint    `gorm:"primaryKey;autoIncrement:false" json:"story_id"`
	Code    string  `gorm:"primaryKey;index" json:"code"`
	Rank    int     `json:"rank"`  // 1 is the closest
	Score   float32 `json:"score"` // cosine similarity of the story and the topic
}

// TagStory replaces a story's topics with tags, ranked in the order given.
func (s *Store) TagStory(storyID uint, tags []StoryTopic) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("story_id = ?", storyID).Delete(&StoryTopic{}).Error; err != nil {
			return err
		}
		if len(tags) == 0 {
			return nil
		}
		for i := range tags {
			tags[i].StoryID, tags[i].Rank = storyID, i+1
		}
		return tx.Create(&tags).Error
	})
}

// StoryTopics returns a story's topics, closest first.
func (s *Store) StoryTopics(storyID uint) ([]StoryTopic, error) {
	var out []StoryTopic
	err := s.db.Where("story_id = ?", storyID).Order("rank").Find(&out).Error
	return out, err
}

// UntaggedStories returns the ids of up to limit stories without topics
// that had an article since since, newest first: older ones have no
// embeddings to tag them by and would otherwise block the queue.
func (s *Store) UntaggedStories(since time.Time, limit int) ([]uint, error) {
	var ids []uint
	err := s.db.Model(&Story{}).
		Where("NOT EXISTS (SELECT 1 FROM story_topics t WHERE t.story_id = stories.id)").
		Where("julianday(stories.updated_at) >= julianday(?)", since).
		Order("updated_at DESC").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}
