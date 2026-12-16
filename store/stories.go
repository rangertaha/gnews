// SPDX-License-Identifier: MIT

package store

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"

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
	// The metrics below are recomputed whenever an article joins.
	LastSeen  time.Time `gorm:"index" json:"last_seen"` // the latest source's publish (or save) time
	Sites     int       `gorm:"index" json:"sites"`     // distinct sites covering it
	Languages int       `json:"languages"`              // distinct languages of its sources
	Words     int       `json:"words"`                  // the sources' words, together
	Matches   int       `json:"matches"`                // watch matches over its sources
	// Rate is articles per hour from first to last seen (over at least an
	// hour): how fast coverage is growing.
	Rate      float64   `json:"rate"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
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
		if err := tx.Create(&links).Error; err != nil {
			return err
		}
		if err := refreshStory(tx, st.ID, time.Now()); err != nil {
			return err
		}
		return tx.First(st, st.ID).Error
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
		if err := tx.Where("story_id = ?", id).Delete(&StoryTopic{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&Story{}, id)
		if res.Error == nil && res.RowsAffected == 0 {
			return ErrStoryNotFound
		}
		return res.Error
	})
}

// storyWindow is how long a story takes new articles by title.
const storyWindow = 48 * time.Hour

// sameTitle is the title-word overlap (Jaccard) an article needs to join a
// story when it is saved.
const sameTitle = 0.5

// titleWords are a title's lower-case words of four letters or more.
func titleWords(title string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}) {
		if len([]rune(w)) >= 4 {
			out[w] = true
		}
	}
	return out
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return float64(n) / float64(len(a)+len(b)-n)
}

// AssignStory puts a saved article in a story and returns it: the story it
// is already in, else a story updated in the last two days whose title (or
// one of its sources' titles) shares most of its title's words, else a new
// story of its own. Embedding-based grouping can merge stories later.
func (s *Store) AssignStory(a *Article, now time.Time) (*Story, error) {
	var link StorySource
	err := s.db.Where("article_id = ?", a.ID).First(&link).Error
	if err == nil {
		return s.GetStory(link.StoryID)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	words := titleWords(a.Title)
	var best uint
	bestScore := sameTitle
	if len(words) > 0 {
		var cands []StorySource
		err := s.db.Model(&StorySource{}).Select("story_sources.story_id, story_sources.title").
			Joins("JOIN stories ON stories.id = story_sources.story_id").
			Where("stories.updated_at >= ?", now.Add(-storyWindow)).
			Order("stories.updated_at DESC").Limit(5000).Find(&cands).Error
		if err != nil {
			return nil, err
		}
		for _, c := range cands {
			if sc := jaccard(words, titleWords(c.Title)); sc >= bestScore {
				best, bestScore = c.StoryID, sc
			}
		}
	}
	first := now
	if a.PublishDate != nil && !a.PublishDate.IsZero() {
		first = *a.PublishDate
	}
	var st Story
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if best != 0 {
			st.ID = best
		} else {
			st = Story{Title: a.Title, Language: a.Language, FirstSeen: first, LastSeen: first, CreatedAt: now, UpdatedAt: now}
			if err := tx.Create(&st).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&StorySource{StoryID: st.ID, ArticleID: a.ID, URL: a.URL, Site: a.Site, Title: a.Title}).Error; err != nil {
			return err
		}
		return refreshStory(tx, st.ID, now)
	})
	if err != nil {
		return nil, err
	}
	return s.GetStory(st.ID)
}

// refreshStory recomputes a story's metrics from its sources.
func refreshStory(tx *gorm.DB, id uint, now time.Time) error {
	var m struct {
		Sources, Sites, Languages, Words, Matches int
		First, Last                               string
	}
	err := tx.Raw(`SELECT COUNT(*) AS sources,
			COUNT(DISTINCT a.site) AS sites,
			COUNT(DISTINCT NULLIF(a.language, '')) AS languages,
			COALESCE(SUM(a.word_count), 0) AS words,
			MIN(COALESCE(a.publish_date, a.created_at)) AS first,
			MAX(COALESCE(a.publish_date, a.created_at)) AS last,
			(SELECT COUNT(*) FROM watch_matches w WHERE w.story_id = ?) AS matches
		FROM story_sources s JOIN articles a ON a.id = s.article_id
		WHERE s.story_id = ?`, id, id).Scan(&m).Error
	if err != nil {
		return err
	}
	first, last := parseSQLTime(m.First), parseSQLTime(m.Last)
	if first.IsZero() {
		first = now
	}
	if last.IsZero() {
		last = first
	}
	rate := float64(m.Sources) / math.Max(last.Sub(first).Hours(), 1)
	return tx.Model(&Story{}).Where("id = ?", id).Updates(map[string]any{
		"sources": m.Sources, "sites": m.Sites, "languages": m.Languages, "words": m.Words,
		"matches": m.Matches, "first_seen": first, "last_seen": last, "rate": rate, "updated_at": now,
	}).Error
}

// parseSQLTime reads a time as SQLite returns it from an aggregate.
func parseSQLTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// RefreshStory recomputes a story's metrics, e.g. after a watch matched it.
func (s *Store) RefreshStory(id uint, now time.Time) error {
	return refreshStory(s.db, id, now)
}
