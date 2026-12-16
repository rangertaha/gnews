// SPDX-License-Identifier: MIT

package store

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Topic and vector kinds: what a Topic or Vector row's Owner is.
const (
	KindArticle = "article" // Owner is an article id
	KindStory   = "story"   // Owner is a story id
	KindEntity  = "entity"  // Owner is an entity id
	KindTopic   = "topic"   // an IPTC topic: Owner 0, Code set
)

// Topic is one IPTC Media Topic an article, story or entity is tagged
// with: one table for all three (schema shared with newspaper-rs).
type Topic struct {
	Kind     string    `gorm:"primaryKey;index:idx_topics_code,priority:2" json:"kind"`
	Owner    uint      `gorm:"primaryKey;autoIncrement:false" json:"owner"`
	Code     string    `gorm:"primaryKey;index:idx_topics_code,priority:1" json:"code"` // e.g. "11000000"
	Rank     int       `json:"rank"`                                                    // 1 is the closest; 0 for article tags
	Score    float32   `json:"score"`                                                   // cosine similarity
	Model    string    `json:"model"`                                                   // the embedding model that scored it
	TaggedAt time.Time `json:"tagged"`
}

// Vector is an embedding under a model: an article's, an entity's (the
// running mean of its articles'), or an IPTC topic's.
type Vector struct {
	Kind      string    `gorm:"primaryKey" json:"kind"`
	Owner     uint      `gorm:"primaryKey;autoIncrement:false" json:"owner"`
	Code      string    `gorm:"primaryKey" json:"code"`
	Model     string    `gorm:"primaryKey" json:"model"`
	Vector    []byte    `json:"-"`                                    // little-endian float32s
	Count     int       `json:"count"`                                // articles averaged, for an entity
	Tagged    bool      `gorm:"not null;default:false" json:"tagged"` // its topics match this vector
	UpdatedAt time.Time `gorm:"index" json:"updated"`
}

// ArticleTopic is an IPTC Media Topic an article was tagged with.
type ArticleTopic struct {
	ArticleID uint      `json:"article_id"`
	Code      string    `json:"code"`  // IPTC Media Topic code, e.g. "11000000"
	Score     float32   `json:"score"` // cosine similarity of the article and the topic
	Model     string    `json:"model"` // the embedding model that scored it
	TaggedAt  time.Time `json:"tagged_at"`
}

// StoryTopic is one of the IPTC Media Topics a story is tagged with.
type StoryTopic struct {
	StoryID uint    `json:"story_id"`
	Code    string  `json:"code"`
	Rank    int     `json:"rank"`  // 1 is the closest
	Score   float32 `json:"score"` // cosine similarity of the story and the topic
}

// TopicVectors returns the stored topic embeddings under model, by code.
func (s *Store) TopicVectors(model string) (map[string][]float32, error) {
	var rows []Vector
	err := s.db.Where("kind = ? AND model = ?", KindTopic, model).Find(&rows).Error
	out := make(map[string][]float32, len(rows))
	for _, r := range rows {
		out[r.Code] = DecodeVector(r.Vector)
	}
	return out, err
}

// SaveTopicVector stores a topic's embedding under model.
func (s *Store) SaveTopicVector(code, model string, v []float32) error {
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&Vector{Kind: KindTopic, Code: code, Model: model, Vector: EncodeVector(v), UpdatedAt: time.Now().UTC()}).Error
}

// TagArticle replaces an article's topics with tags.
func (s *Store) TagArticle(articleID uint, tags []ArticleTopic) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("kind = ? AND owner = ?", KindArticle, articleID).Delete(&Topic{}).Error; err != nil {
			return err
		}
		if len(tags) == 0 {
			return nil
		}
		rows := make([]Topic, len(tags))
		for i := range tags {
			tags[i].ArticleID = articleID
			rows[i] = Topic{Kind: KindArticle, Owner: articleID, Code: tags[i].Code, Score: tags[i].Score, Model: tags[i].Model, TaggedAt: tags[i].TaggedAt}
		}
		return tx.Create(&rows).Error
	})
}

// ArticleTopics returns an article's topics, best first.
func (s *Store) ArticleTopics(articleID uint) ([]ArticleTopic, error) {
	var rows []Topic
	err := s.db.Where("kind = ? AND owner = ?", KindArticle, articleID).Order("score DESC").Find(&rows).Error
	out := make([]ArticleTopic, len(rows))
	for i, r := range rows {
		out[i] = ArticleTopic{ArticleID: r.Owner, Code: r.Code, Score: r.Score, Model: r.Model, TaggedAt: r.TaggedAt}
	}
	return out, err
}

// Untagged returns up to limit articles saved since since that have an
// embedding under model but no topics yet, newest first.
func (s *Store) Untagged(model string, since time.Time, limit int) ([]uint, error) {
	var ids []uint
	err := s.db.Model(&Vector{}).
		Joins("JOIN articles ON articles.id = vectors.owner").
		Where("vectors.kind = ? AND vectors.model = ? AND julianday(articles.created) >= julianday(?)", KindArticle, model, since).
		Where("NOT EXISTS (SELECT 1 FROM topics t WHERE t.kind = 'article' AND t.owner = vectors.owner)").
		Order("articles.created DESC").Limit(limit).
		Pluck("vectors.owner", &ids).Error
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
	err := s.db.Model(&Topic{}).Select("topics.code AS code, COUNT(*) AS articles").
		Joins("JOIN articles ON articles.id = topics.owner").
		Where("topics.kind = ? AND julianday(articles.created) >= julianday(?)", KindArticle, since).
		Group("topics.code").Order("articles DESC").Scan(&out).Error
	return out, err
}

// TagStory replaces a story's topics with tags, ranked in the order given.
func (s *Store) TagStory(storyID uint, tags []StoryTopic) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("kind = ? AND owner = ?", KindStory, storyID).Delete(&Topic{}).Error; err != nil {
			return err
		}
		if len(tags) == 0 {
			return nil
		}
		now := time.Now().UTC()
		rows := make([]Topic, len(tags))
		for i := range tags {
			tags[i].StoryID, tags[i].Rank = storyID, i+1
			rows[i] = Topic{Kind: KindStory, Owner: storyID, Code: tags[i].Code, Rank: i + 1, Score: tags[i].Score, TaggedAt: now}
		}
		return tx.Create(&rows).Error
	})
}

// StoryTopics returns a story's topics, closest first.
func (s *Store) StoryTopics(storyID uint) ([]StoryTopic, error) {
	m, err := s.StoryTopicsFor([]uint{storyID})
	return m[storyID], err
}

// StoryTopicsFor returns each story's topics, closest first, by story id.
func (s *Store) StoryTopicsFor(ids []uint) (map[uint][]StoryTopic, error) {
	out := map[uint][]StoryTopic{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []Topic
	if err := s.db.Where("kind = ? AND owner IN ?", KindStory, ids).Order("owner, rank").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Owner] = append(out[r.Owner], StoryTopic{StoryID: r.Owner, Code: r.Code, Rank: r.Rank, Score: r.Score})
	}
	return out, nil
}

// UntaggedStories returns the ids of up to limit stories without topics
// that had an article since since, newest first: older ones have no
// embeddings to tag them by and would otherwise block the queue.
func (s *Store) UntaggedStories(since time.Time, limit int) ([]uint, error) {
	var ids []uint
	err := s.db.Model(&Story{}).
		Where("NOT EXISTS (SELECT 1 FROM topics t WHERE t.kind = 'story' AND t.owner = stories.id)").
		Where("julianday(stories.updated) >= julianday(?)", since).
		Order("updated DESC").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}

// deleteOwned deletes the topics and vectors of one owner.
func deleteOwned(tx *gorm.DB, kind string, id uint) error {
	if err := tx.Where("kind = ? AND owner = ?", kind, id).Delete(&Topic{}).Error; err != nil {
		return err
	}
	return tx.Where("kind = ? AND owner = ?", kind, id).Delete(&Vector{}).Error
}

// mergeLegacyTopics moves rows from the tables topics and vectors replaced
// (article_topics, story_topics, article_vectors, topic_vectors; already
// given one-word columns by renameLegacy) into them, and drops those.
func mergeLegacyTopics(db *gorm.DB) error {
	steps := []struct{ table, sql string }{
		{"article_topics", `INSERT OR IGNORE INTO topics (kind, owner, code, rank, score, model, tagged)
			SELECT 'article', article, code, 0, score, model, tagged FROM article_topics`},
		{"story_topics", `INSERT OR IGNORE INTO topics (kind, owner, code, rank, score, model, tagged)
			SELECT 'story', story, code, rank, score, '', CURRENT_TIMESTAMP FROM story_topics`},
		{"article_vectors", `INSERT OR IGNORE INTO vectors (kind, owner, code, model, vector, count, tagged, updated)
			SELECT 'article', article, '', model, vector, 1, 0, created FROM article_vectors`},
		{"topic_vectors", `INSERT OR IGNORE INTO vectors (kind, owner, code, model, vector, count, tagged, updated)
			SELECT 'topic', 0, code, model, vector, 0, 0, CURRENT_TIMESTAMP FROM topic_vectors`},
	}
	for _, st := range steps {
		var n int
		if err := db.Raw("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", st.table).Scan(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(st.sql).Error; err != nil {
				return err
			}
			return tx.Exec(`DROP TABLE "` + st.table + `"`).Error
		}); err != nil {
			return err
		}
	}
	return nil
}
