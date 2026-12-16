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
		Where("julianday(created_at) >= julianday(?)", since).
		Where("NOT EXISTS (SELECT 1 FROM article_vectors v WHERE v.article_id = articles.id AND v.model = ?)", model).
		Order("created_at DESC").Limit(limit).Find(&out).Error
	return out, err
}

// VectorsSince returns the embeddings under model of the articles saved
// since since, by article id.
func (s *Store) VectorsSince(model string, since time.Time) (map[uint][]float32, error) {
	var rows []ArticleVector
	err := s.db.Joins("JOIN articles ON articles.id = article_vectors.article_id").
		Where("article_vectors.model = ? AND julianday(articles.created_at) >= julianday(?)", model, since).
		Find(&rows).Error
	out := make(map[uint][]float32, len(rows))
	for _, r := range rows {
		out[r.ArticleID] = DecodeVector(r.Vector)
	}
	return out, err
}

// SaveStory stores a story over sources, the articles it summarises. Each
// article is in one story: with st.ID 0 the story already holding most of
// the sources is replaced (so a group rewritten as it grows keeps one
// story), and sources taken from other stories leave them; a story left
// with no articles is deleted. Watch matches follow their articles.
func (s *Store) SaveStory(st *Story, sources []Article) error {
	if len(sources) == 0 {
		return errors.New("store: a story needs sources")
	}
	ids := make([]uint, len(sources))
	for i, a := range sources {
		ids[i] = a.ID
	}
	s.storyMu.Lock()
	defer s.storyMu.Unlock()
	now := time.Now()
	return s.db.Transaction(func(tx *gorm.DB) error {
		if st.ID == 0 {
			var row struct{ StoryID uint }
			err := tx.Model(&StorySource{}).Select("story_id, COUNT(*) AS n").Where("article_id IN ?", ids).
				Group("story_id").Order("n DESC, story_id").Limit(1).Scan(&row).Error
			if err != nil {
				return err
			}
			st.ID = row.StoryID
		}
		if st.ID == 0 {
			if err := tx.Create(st).Error; err != nil {
				return err
			}
		} else {
			// Writing over an existing story: only what the writer sets, so
			// its creation time and metrics stay.
			cols := []string{"title", "body", "model", "prompt", "unsupported", "flagged", "updated_at"}
			if st.Language != "" {
				cols = append(cols, "language")
			}
			st.UpdatedAt = now
			if err := tx.Model(&Story{ID: st.ID}).Select(cols).Updates(st).Error; err != nil {
				return err
			}
		}
		// The stories the sources leave.
		var others []uint
		if err := tx.Model(&StorySource{}).Distinct().Where("article_id IN ? AND story_id <> ?", ids, st.ID).
			Pluck("story_id", &others).Error; err != nil {
			return err
		}
		if err := tx.Where("story_id = ? OR article_id IN ?", st.ID, ids).Delete(&StorySource{}).Error; err != nil {
			return err
		}
		links := make([]StorySource, len(sources))
		for i, a := range sources {
			links[i] = StorySource{StoryID: st.ID, ArticleID: a.ID, URL: a.URL, Site: a.Site, Title: a.Title}
		}
		if err := tx.Create(&links).Error; err != nil {
			return err
		}
		if err := tx.Model(&WatchMatch{}).Where("article_id IN ?", ids).Update("story_id", st.ID).Error; err != nil {
			return err
		}
		for _, o := range others {
			var n int64
			if err := tx.Model(&StorySource{}).Where("story_id = ?", o).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				if err := deleteStory(tx, o); err != nil {
					return err
				}
			} else if err := refreshStory(tx, o, now); err != nil {
				return err
			}
		}
		if err := refreshStory(tx, st.ID, now); err != nil {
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

// DeleteStory removes a story, its links and topics; its articles stay,
// and their watch matches no longer point at it.
func (s *Store) DeleteStory(id uint) error {
	s.storyMu.Lock()
	defer s.storyMu.Unlock()
	return s.db.Transaction(func(tx *gorm.DB) error { return deleteStory(tx, id) })
}

func deleteStory(tx *gorm.DB, id uint) error {
	if err := tx.Where("story_id = ?", id).Delete(&StorySource{}).Error; err != nil {
		return err
	}
	if err := tx.Where("story_id = ?", id).Delete(&StoryTopic{}).Error; err != nil {
		return err
	}
	if err := tx.Model(&WatchMatch{}).Where("story_id = ?", id).Update("story_id", 0).Error; err != nil {
		return err
	}
	res := tx.Delete(&Story{}, id)
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrStoryNotFound
	}
	return res.Error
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
// is already in, else a story from within two days of the article's
// publish date (or now) one of whose sources' titles shares most of its
// title's words, else a new story of its own. Embedding-based grouping can
// merge stories later.
func (s *Store) AssignStory(a *Article, now time.Time) (*Story, error) {
	// One assignment at a time: two saves of the same event must not both
	// find no story and each create one.
	s.storyMu.Lock()
	defer s.storyMu.Unlock()
	at := now
	if a.PublishDate != nil && !a.PublishDate.IsZero() {
		at = *a.PublishDate
	}
	words := titleWords(a.Title)
	var id uint
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var link StorySource
		err := tx.Where("article_id = ?", a.ID).First(&link).Error
		if err == nil {
			// Already in a story; the article may have changed (text, date,
			// language), so its story's metrics are recomputed.
			id = link.StoryID
			if err := tx.Model(&StorySource{}).Where("article_id = ?", a.ID).
				Updates(map[string]any{"title": a.Title, "site": a.Site}).Error; err != nil {
				return err
			}
			return refreshStory(tx, id, now)
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// Stories about the article's own time: around its publish date, so
		// a backfilled article joins the stories of its day.
		bestScore := sameTitle
		if len(words) > 0 {
			var cands []StorySource
			err := tx.Model(&StorySource{}).Select("story_sources.story_id, story_sources.title").
				Joins("JOIN stories ON stories.id = story_sources.story_id").
				Where("stories.last_seen >= ? AND stories.first_seen <= ?", at.Add(-storyWindow).UTC(), at.Add(storyWindow).UTC()).
				Order("stories.last_seen DESC").Limit(5000).Find(&cands).Error
			if err != nil {
				return err
			}
			for _, c := range cands {
				// Candidates come most recently active first; on a tie the
				// first, the freshest story, keeps it.
				if sc := jaccard(words, titleWords(c.Title)); sc > bestScore || (id == 0 && sc >= bestScore) {
					id, bestScore = c.StoryID, sc
				}
			}
		}
		if id == 0 {
			st := Story{Title: a.Title, Language: a.Language, FirstSeen: at.UTC(), LastSeen: at.UTC(), CreatedAt: now, UpdatedAt: now}
			if err := tx.Create(&st).Error; err != nil {
				return err
			}
			id = st.ID
		}
		if err := tx.Create(&StorySource{StoryID: id, ArticleID: a.ID, URL: a.URL, Site: a.Site, Title: a.Title}).Error; err != nil {
			return err
		}
		return refreshStory(tx, id, now)
	})
	if err != nil {
		return nil, err
	}
	return s.GetStory(id)
}

// refreshStory recomputes a story's metrics from its sources.
func refreshStory(tx *gorm.DB, id uint, now time.Time) error {
	var m struct {
		Sources, Sites, Languages, Words, Matches int
	}
	err := tx.Raw(`SELECT COUNT(*) AS sources,
			COUNT(DISTINCT a.site) AS sites,
			COUNT(DISTINCT NULLIF(a.language, '')) AS languages,
			COALESCE(SUM(a.word_count), 0) AS words,
			(SELECT COUNT(*) FROM watch_matches w WHERE w.story_id = ?) AS matches
		FROM story_sources s JOIN articles a ON a.id = s.article_id
		WHERE s.story_id = ?`, id, id).Scan(&m).Error
	if err != nil {
		return err
	}
	// Times are compared as times, not as the strings SQLite keeps: those
	// carry the offset they were saved with, which differs between columns.
	var times []struct {
		PublishDate *time.Time
		CreatedAt   time.Time
	}
	err = tx.Table("story_sources s").Select("a.publish_date, a.created_at").
		Joins("JOIN articles a ON a.id = s.article_id").Where("s.story_id = ?", id).Scan(&times).Error
	if err != nil {
		return err
	}
	var first, last time.Time
	for _, t := range times {
		at := t.CreatedAt
		if t.PublishDate != nil && !t.PublishDate.IsZero() {
			at = *t.PublishDate
		}
		if first.IsZero() || at.Before(first) {
			first = at
		}
		if at.After(last) {
			last = at
		}
	}
	if first.IsZero() {
		first, last = now, now
	}
	rate := float64(m.Sources) / math.Max(last.Sub(first).Hours(), 1)
	return tx.Model(&Story{}).Where("id = ?", id).Updates(map[string]any{
		"sources": m.Sources, "sites": m.Sites, "languages": m.Languages, "words": m.Words,
		"matches": m.Matches, "first_seen": first.UTC(), "last_seen": last.UTC(), "rate": rate, "updated_at": now,
	}).Error
}

// RefreshStory recomputes a story's metrics, e.g. after a watch matched it.
func (s *Store) RefreshStory(id uint, now time.Time) error {
	return refreshStory(s.db, id, now)
}

// StoryQuery selects stories.
type StoryQuery struct {
	Search     string    // words that must all be in the story's or an article's title
	Entity     string    // articles mention this named entity: name, alias or "TYPE:name", case ignored
	Topic      string    // tagged with this IPTC topic code
	TopicCodes []string  // or any of these (the topic and those under it)
	Watch      string    // a watch matched it: this one, or "*" for any
	Since      time.Time // an article at or after
	MinSources int
	MinSites   int
	Order      string // "recent" (default), "sources", "rate" or "sites"
	Limit      int    // default 50
	Offset     int
}

// FindStories returns the stories matching q.
func (s *Store) FindStories(q StoryQuery) ([]Story, error) {
	tx := s.db.Model(&Story{})
	for _, w := range strings.Fields(q.Search) {
		like := "%" + escapeLike(w) + "%"
		tx = tx.Where(`(title LIKE ? ESCAPE '\' OR id IN (SELECT story_id FROM story_sources WHERE title LIKE ? ESCAPE '\'))`, like, like)
	}
	if q.Entity != "" {
		cond, args := entityMatch(ParseEntityQuery(q.Entity))
		tx = tx.Where(`id IN (SELECT ss.story_id FROM story_sources ss
			JOIN article_entities ae ON ae.article_id = ss.article_id
			JOIN entities e ON e.id = ae.entity_id WHERE `+cond+")", args...)
	}
	codes := q.TopicCodes
	if q.Topic != "" && len(codes) == 0 {
		codes = []string{q.Topic}
	}
	if len(codes) > 0 {
		tx = tx.Where("id IN (SELECT story_id FROM story_topics WHERE code IN ?)", codes)
	}
	switch q.Watch {
	case "":
	case "*":
		tx = tx.Where("id IN (SELECT story_id FROM watch_matches)")
	default:
		tx = tx.Where("id IN (SELECT story_id FROM watch_matches WHERE watch = ?)", q.Watch)
	}
	if !q.Since.IsZero() {
		tx = tx.Where("last_seen >= ?", q.Since.UTC())
	}
	if q.MinSources > 1 {
		tx = tx.Where("sources >= ?", q.MinSources)
	}
	if q.MinSites > 1 {
		tx = tx.Where("sites >= ?", q.MinSites)
	}
	switch q.Order {
	case "sources":
		tx = tx.Order("sources DESC, last_seen DESC")
	case "rate":
		tx = tx.Order("rate DESC, last_seen DESC")
	case "sites":
		tx = tx.Order("sites DESC, last_seen DESC")
	default:
		tx = tx.Order("last_seen DESC")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	var out []Story
	err := tx.Order("id DESC").Limit(limit).Offset(q.Offset).Find(&out).Error
	return out, err
}

// StoryTopicsFor returns each story's topics, closest first, by story id.
func (s *Store) StoryTopicsFor(ids []uint) (map[uint][]StoryTopic, error) {
	out := map[uint][]StoryTopic{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []StoryTopic
	if err := s.db.Where("story_id IN ?", ids).Order("story_id, rank").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.StoryID] = append(out[r.StoryID], r)
	}
	return out, nil
}
