// SPDX-License-Identifier: MIT

package store

import (
	"encoding/binary"
	"errors"
	"math"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrStoryNotFound is returned for a story id the store does not hold.
var ErrStoryNotFound = errors.New("story not found")

// Story is an AI-generated article that summarises a group of saved
// articles about the same event. Its sources are in StorySource.
type Story struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Language string `gorm:"index" json:"language"`
	Model    string `json:"model"`          // the model that wrote it, e.g. "qwen2.5:3b"
	Prompt   string `json:"prompt_version"` // the prompt's version, so stories can be rewritten when it changes
	// Unsupported lists the names and numbers in Body that no source
	// contains; a story with any is flagged for review.
	Unsupported []string  `gorm:"serializer:json" json:"unsupported,omitempty"`
	Flagged     bool      `gorm:"index" json:"flagged"`
	Sources     int       `json:"sources"`                 // how many articles it summarises
	FirstSeen   time.Time `gorm:"index" json:"first_seen"` // the earliest source's publish (or save) time
	CreatedAt   time.Time `gorm:"index" json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// StorySource links a story to one of the articles it summarises.
type StorySource struct {
	StoryID   uint   `gorm:"primaryKey;autoIncrement:false" json:"story_id"`
	ArticleID uint   `gorm:"primaryKey;autoIncrement:false;index" json:"article_id"`
	URL       string `json:"url"`
	Site      string `json:"site"`
	Title     string `json:"title"`
}

// ArticleVector is an article's embedding: what stories are grouped by.
type ArticleVector struct {
	ArticleID uint      `gorm:"primaryKey;autoIncrement:false" json:"article_id"`
	Model     string    `gorm:"primaryKey" json:"model"`
	Vector    []byte    `json:"-"` // little-endian float32s
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// EncodeVector packs v as little-endian float32s.
func EncodeVector(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

// DecodeVector unpacks a vector EncodeVector packed.
func DecodeVector(b []byte) []float32 {
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

// SaveVector stores (or replaces) an article's embedding under model.
func (s *Store) SaveVector(articleID uint, model string, v []float32, now time.Time) error {
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&ArticleVector{ArticleID: articleID, Model: model, Vector: EncodeVector(v), CreatedAt: now}).Error
}

// Unembedded returns up to limit articles saved since since that have no
// embedding under model, newest first.
func (s *Store) Unembedded(model string, since time.Time, limit int) ([]Article, error) {
	var out []Article
	err := s.db.Select("id", "url", "site", "title", "description", "text", "language", "publish_date", "created_at").
		Where("created_at >= ?", since).
		Where("NOT EXISTS (SELECT 1 FROM article_vectors v WHERE v.article_id = articles.id AND v.model = ?)", model).
		Order("created_at DESC").Limit(limit).Find(&out).Error
	return out, err
}

// VectorsSince returns the embeddings under model of the articles saved
// since since, by article id.
func (s *Store) VectorsSince(model string, since time.Time) (map[uint][]float32, error) {
	var rows []ArticleVector
	err := s.db.Joins("JOIN articles ON articles.id = article_vectors.article_id").
		Where("article_vectors.model = ? AND articles.created_at >= ?", model, since).
		Find(&rows).Error
	out := make(map[uint][]float32, len(rows))
	for _, r := range rows {
		out[r.ArticleID] = DecodeVector(r.Vector)
	}
	return out, err
}

// SaveStory stores a story and links it to its source articles. A story
// whose sources are already all covered by one story replaces that one,
// so a group rewritten as it grows keeps one story.
func (s *Store) SaveStory(st *Story, sources []Article) error {
	if len(sources) == 0 {
		return errors.New("store: a story needs sources")
	}
	st.Sources = len(sources)
	return s.db.Transaction(func(tx *gorm.DB) error {
		if st.ID == 0 {
			if err := tx.Create(st).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Save(st).Error; err != nil {
				return err
			}
			if err := tx.Where("story_id = ?", st.ID).Delete(&StorySource{}).Error; err != nil {
				return err
			}
		}
		links := make([]StorySource, len(sources))
		for i, a := range sources {
			links[i] = StorySource{StoryID: st.ID, ArticleID: a.ID, URL: a.URL, Site: a.Site, Title: a.Title}
		}
		return tx.Create(&links).Error
	})
}

// StoryFor returns the story that already summarises any of the given
// articles, if one does: the one sharing the most of them.
func (s *Store) StoryFor(articleIDs []uint) (*Story, error) {
	if len(articleIDs) == 0 {
		return nil, ErrStoryNotFound
	}
	var row struct {
		StoryID uint
		N       int
	}
	err := s.db.Model(&StorySource{}).Select("story_id, COUNT(*) AS n").
		Where("article_id IN ?", articleIDs).Group("story_id").Order("n DESC").Limit(1).Scan(&row).Error
	if err != nil {
		return nil, err
	}
	if row.StoryID == 0 {
		return nil, ErrStoryNotFound
	}
	return s.GetStory(row.StoryID)
}

// GetStory returns one story.
func (s *Store) GetStory(id uint) (*Story, error) {
	var st Story
	err := s.db.First(&st, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrStoryNotFound
	}
	return &st, err
}

// StorySources returns the articles a story summarises, as linked.
func (s *Store) StorySources(id uint) ([]StorySource, error) {
	var out []StorySource
	err := s.db.Where("story_id = ?", id).Order("article_id").Find(&out).Error
	return out, err
}

// ListStories returns stories newest first.
func (s *Store) ListStories(limit, offset int) ([]Story, error) {
	if limit <= 0 {
		limit = 50
	}
	var out []Story
	err := s.db.Order("updated_at DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// DeleteStory removes a story and its links; its articles stay.
func (s *Store) DeleteStory(id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("story_id = ?", id).Delete(&StorySource{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&Story{}, id)
		if res.Error == nil && res.RowsAffected == 0 {
			return ErrStoryNotFound
		}
		return res.Error
	})
}
