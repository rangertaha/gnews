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
// The first embedding of an article under a model is also folded into
// the vectors of the entities it mentions.
func (s *Store) SaveVector(articleID uint, model string, v []float32, now time.Time) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&Vector{}).Where("kind = ? AND owner = ? AND model = ?", KindArticle, articleID, model).Count(&n).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).
			Create(&Vector{Kind: KindArticle, Owner: articleID, Model: model, Vector: EncodeVector(v), Count: 1, UpdatedAt: now.UTC()}).Error; err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		return addToEntityVectors(tx, articleID, model, v, now)
	})
}

// Unembedded returns up to limit articles saved since since that have no
// embedding under model, newest first.
func (s *Store) Unembedded(model string, since time.Time, limit int) ([]Article, error) {
	var out []Article
	err := s.db.Select("id", "url", "site", "title", "description", "language", "published", "created").
		Where("julianday(created) >= julianday(?)", since).
		Where("NOT EXISTS (SELECT 1 FROM vectors v WHERE v.kind = 'article' AND v.owner = articles.id AND v.model = ?)", model).
		Order("created DESC").Limit(limit).Find(&out).Error
	for i := range out {
		s.LoadText(&out[i])
	}
	return out, err
}

// VectorsSince returns the embeddings under model of the articles saved
// since since, by article id.
func (s *Store) VectorsSince(model string, since time.Time) (map[uint][]float32, error) {
	var rows []Vector
	err := s.db.Joins("JOIN articles ON articles.id = vectors.owner").
		Where("vectors.kind = ? AND vectors.model = ? AND julianday(articles.created) >= julianday(?)", KindArticle, model, since).
		Find(&rows).Error
	out := make(map[uint][]float32, len(rows))
	for _, r := range rows {
		out[r.Owner] = DecodeVector(r.Vector)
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
	s.sidx = nil // stories change other than by AssignStory
	now := time.Now()
	return s.db.Transaction(func(tx *gorm.DB) error {
		if st.ID == 0 {
			var row struct{ StoryID uint }
			err := tx.Model(&StorySource{}).Select("story, COUNT(*) AS n").Where("article IN ?", ids).
				Group("story").Order("n DESC, story").Limit(1).Scan(&row).Error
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
			cols := []string{"title", "body", "model", "prompt", "unsupported", "flagged", "updated"}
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
		if err := tx.Model(&StorySource{}).Distinct().Where("article IN ? AND story <> ?", ids, st.ID).
			Pluck("story", &others).Error; err != nil {
			return err
		}
		if err := tx.Where("story = ? OR article IN ?", st.ID, ids).Delete(&StorySource{}).Error; err != nil {
			return err
		}
		links := make([]StorySource, len(sources))
		for i, a := range sources {
			links[i] = StorySource{StoryID: st.ID, ArticleID: a.ID, URL: a.URL, Site: a.Site, Title: a.Title}
		}
		if err := tx.Create(&links).Error; err != nil {
			return err
		}
		if err := tx.Model(&WatchMatch{}).Where("article IN ?", ids).Update("story", st.ID).Error; err != nil {
			return err
		}
		for _, o := range others {
			var n int64
			if err := tx.Model(&StorySource{}).Where("story = ?", o).Count(&n).Error; err != nil {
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
	err := s.db.Model(&StorySource{}).Select("story, COUNT(*) AS n").
		Where("article IN ?", articleIDs).Group("story").Order("n DESC").Limit(1).Scan(&row).Error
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
	err := s.read().First(&st, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrStoryNotFound
	}
	return &st, err
}

// StorySources returns the articles a story summarises, as linked.
func (s *Store) StorySources(id uint) ([]StorySource, error) {
	var out []StorySource
	err := s.read().Where("story = ?", id).Order("article").Find(&out).Error
	return out, err
}

// ListStories returns stories newest first.
func (s *Store) ListStories(limit, offset int) ([]Story, error) {
	if limit <= 0 {
		limit = 50
	}
	var out []Story
	err := s.read().Order("updated DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// DeleteStory removes a story, its links and topics; its articles stay,
// and their watch matches no longer point at it.
func (s *Store) DeleteStory(id uint) error {
	s.storyMu.Lock()
	defer s.storyMu.Unlock()
	s.sidx = nil // stories change other than by AssignStory
	return s.db.Transaction(func(tx *gorm.DB) error { return deleteStory(tx, id) })
}

func deleteStory(tx *gorm.DB, id uint) error {
	if err := tx.Where("story = ?", id).Delete(&StorySource{}).Error; err != nil {
		return err
	}
	if err := deleteOwned(tx, KindStory, id); err != nil {
		return err
	}
	if err := tx.Model(&WatchMatch{}).Where("story = ?", id).Update("story", 0).Error; err != nil {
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
//
// Calls at the same time are combined: whichever holds the story lock
// assigns every article waiting then in one write, so a burst of saves
// costs one turn of the write connection instead of one each.
func (s *Store) AssignStory(a *Article, now time.Time) (*Story, error) {
	req := &storyReq{a: a, now: now, done: make(chan storyRes, 1)}
	s.sqMu.Lock()
	s.sq = append(s.sq, req)
	s.sqMu.Unlock()
	// One assignment at a time: two saves of the same event must not both
	// find no story and each create one.
	s.storyMu.Lock()
	s.sqMu.Lock()
	group := s.sq
	s.sq = nil
	s.sqMu.Unlock()
	if len(group) > 0 {
		s.assignStories(group)
	}
	s.storyMu.Unlock()
	r := <-req.done
	if r.err != nil {
		return nil, r.err
	}
	return s.GetStory(r.id)
}

// storyReq is an article waiting for its story.
type storyReq struct {
	a    *Article
	now  time.Time
	done chan storyRes
}

type storyRes struct {
	id  uint
	err error
}

// assignStories assigns a group of articles in one write, each in its own
// savepoint, so later ones join stories earlier ones started. s.storyMu
// is held.
func (s *Store) assignStories(group []*storyReq) {
	ats := make([]time.Time, len(group))
	idxs := make([]*storyIndex, len(group))
	res := make([]storyRes, len(group))
	for i, r := range group {
		ats[i] = r.now
		if r.a.PublishDate != nil && !r.a.PublishDate.IsZero() {
			ats[i] = *r.a.PublishDate
		}
		// Read before the write: the database has one write connection.
		idx, err := s.storyIndexFor(ats[i], r.now)
		idxs[i], res[i].err = idx, err
	}
	err := s.write(func(tx *gorm.DB) error {
		for i, r := range group {
			if res[i].err != nil {
				continue
			}
			if err := tx.Exec("SAVEPOINT a").Error; err != nil {
				return err
			}
			id, err := assignOne(tx, r.a, ats[i], r.now, idxs[i])
			if err != nil {
				res[i].err = err
				if err := tx.Exec("ROLLBACK TO a").Error; err != nil {
					return err
				}
			} else {
				res[i].id = id
				if idxs[i] != nil { // the next articles of the group find it
					idxs[i].add(id, r.a.ID, r.a.Title, ats[i], ats[i])
				}
			}
			if err := tx.Exec("RELEASE a").Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.sidx = nil // it may hold what was rolled back
	}
	for i, r := range group {
		if err != nil && res[i].err == nil {
			res[i].err = err
		}
		r.done <- res[i]
	}
}

// assignOne puts one article in a story inside tx and returns the story.
func assignOne(tx *gorm.DB, a *Article, at, now time.Time, idx *storyIndex) (uint, error) {
	words := titleWords(a.Title)
	var id uint
	err := func() error {
		var link StorySource
		err := tx.Where("article = ?", a.ID).First(&link).Error
		if err == nil {
			// Already in a story; the article may have changed (text, date,
			// language), so its story's metrics are recomputed.
			id = link.StoryID
			if err := tx.Model(&StorySource{}).Where("article = ?", a.ID).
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
		if idx != nil && len(words) > 0 {
			id = idx.best(words, at)
		} else if len(words) > 0 {
			var cands []StorySource
			err := tx.Model(&StorySource{}).Select("members.story, members.title").
				Joins("JOIN stories ON stories.id = members.story").
				Where("stories.last >= ? AND stories.first <= ?", at.Add(-storyWindow).UTC(), at.Add(storyWindow).UTC()).
				Order("stories.last DESC").Limit(5000).Find(&cands).Error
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
		return joinStory(tx, id, a, now)
	}()
	return id, err
}

// joinStory updates a story's metrics for one article that joined it,
// from the story's row and two lookups, instead of reading every source
// as refreshStory does: it is the same result while sources only join.
func joinStory(tx *gorm.DB, id uint, a *Article, now time.Time) error {
	var st Story
	if err := tx.First(&st, id).Error; err != nil {
		return err
	}
	at := a.CreatedAt
	if a.PublishDate != nil && !a.PublishDate.IsZero() {
		at = *a.PublishDate
	}
	if at.IsZero() {
		at = now
	}
	var n int64
	if err := tx.Raw(`SELECT COUNT(*) FROM (SELECT 1 FROM members WHERE story = ? AND site = ? AND article <> ? LIMIT 1)`,
		id, a.Site, a.ID).Scan(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		st.Sites++
	}
	if a.Language != "" {
		if err := tx.Raw(`SELECT COUNT(*) FROM (SELECT 1 FROM members m JOIN articles x ON x.id = m.article
			WHERE m.story = ? AND x.language = ? AND m.article <> ? LIMIT 1)`, id, a.Language, a.ID).Scan(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			st.Languages++
		}
	}
	first, last := at, at
	if st.Sources > 0 {
		if st.FirstSeen.Before(first) {
			first = st.FirstSeen
		}
		if st.LastSeen.After(last) {
			last = st.LastSeen
		}
	}
	st.Sources++
	rate := float64(st.Sources) / math.Max(last.Sub(first).Hours(), 1)
	return tx.Model(&Story{}).Where("id = ?", id).Updates(map[string]any{
		"sources": st.Sources, "sites": st.Sites, "languages": st.Languages, "words": st.Words + a.WordCount,
		"first": first.UTC(), "last": last.UTC(), "rate": rate, "updated": now,
	}).Error
}

// refreshStory recomputes a story's metrics from its sources.
func refreshStory(tx *gorm.DB, id uint, now time.Time) error {
	var m struct {
		Sources, Sites, Languages, Words, Matches int
	}
	err := tx.Raw(`SELECT COUNT(*) AS sources,
			COUNT(DISTINCT a.site) AS sites,
			COUNT(DISTINCT NULLIF(a.language, '')) AS languages,
			COALESCE(SUM(a.words), 0) AS words,
			(SELECT COUNT(*) FROM matches w WHERE w.story = ?) AS matches
		FROM members s JOIN articles a ON a.id = s.article
		WHERE s.story = ?`, id, id).Scan(&m).Error
	if err != nil {
		return err
	}
	// Times are compared as times, not as the strings SQLite keeps: those
	// carry the offset they were saved with, which differs between columns.
	var times []struct {
		PublishDate *time.Time
		CreatedAt   time.Time
	}
	err = tx.Table("members s").Select("a.published, a.created").
		Joins("JOIN articles a ON a.id = s.article").Where("s.story = ?", id).Scan(&times).Error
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
		"matches": m.Matches, "first": first.UTC(), "last": last.UTC(), "rate": rate, "updated": now,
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
		tx = tx.Where(`(title LIKE ? ESCAPE '\' OR id IN (SELECT story FROM members WHERE title LIKE ? ESCAPE '\'))`, like, like)
	}
	if q.Entity != "" {
		cond, args := entityMatch(ParseEntityQuery(q.Entity))
		tx = tx.Where(`id IN (SELECT ss.story FROM members ss
			JOIN mentions ae ON ae.article = ss.article
			JOIN entities e ON e.id = ae.entity WHERE `+cond+")", args...)
	}
	codes := q.TopicCodes
	if q.Topic != "" && len(codes) == 0 {
		codes = []string{q.Topic}
	}
	if len(codes) > 0 {
		tx = tx.Where("id IN (SELECT owner FROM topics WHERE kind = 'story' AND code IN ?)", codes)
	}
	switch q.Watch {
	case "":
	case "*":
		tx = tx.Where("id IN (SELECT story FROM matches)")
	default:
		tx = tx.Where("id IN (SELECT story FROM matches WHERE watch = ?)", q.Watch)
	}
	if !q.Since.IsZero() {
		tx = tx.Where("last >= ?", q.Since.UTC())
	}
	if q.MinSources > 1 {
		tx = tx.Where("sources >= ?", q.MinSources)
	}
	if q.MinSites > 1 {
		tx = tx.Where("sites >= ?", q.MinSites)
	}
	switch q.Order {
	case "sources":
		tx = tx.Order("sources DESC, last DESC")
	case "rate":
		tx = tx.Order("rate DESC, last DESC")
	case "sites":
		tx = tx.Order("sites DESC, last DESC")
	default:
		tx = tx.Order("last DESC")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	var out []Story
	err := tx.Order("id DESC").Limit(limit).Offset(q.Offset).Find(&out).Error
	return out, err
}
