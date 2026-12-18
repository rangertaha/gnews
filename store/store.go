// SPDX-License-Identifier: MIT

// Package store keeps extracted articles and crawled sources in a SQLite
// database through GORM, so results can be queried, searched and exported
// later.
//
//	st, err := store.Open("news.db")
//	defer st.Close()
//	a, _ := newspaper.FetchArticle(url, nil)
//	st.SaveArticle(a)
//	recent, _ := st.ListArticles(store.Query{Site: "example.com", Limit: 20})
//
// The driver is pure Go (no CGO), and the file is an ordinary SQLite 3
// database that any SQLite tool can open.
package store

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	newspaper "github.com/rangertaha/gnews"
)

// ErrNotFound is returned when no record matches.
var ErrNotFound = errors.New("store: not found")

// Article is one stored article. List fields are kept as JSON.
type Article struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	URL          string     `gorm:"uniqueIndex;not null" json:"url"`
	CanonicalURL string     `gorm:"index" json:"canonical_link"`
	SourceURL    string     `json:"source_url"`
	Site         string     `gorm:"index" json:"site"` // host, without www.
	Title        string     `json:"title"`
	Authors      []string   `gorm:"serializer:json" json:"authors"`
	PublishDate  *time.Time `gorm:"index" json:"publish_date"`
	Language     string     `gorm:"index" json:"language"`
	MetaLang     string     `json:"meta_lang"`
	Description  string     `json:"meta_description"`
	SiteName     string     `json:"meta_site_name"`
	// Publisher is who published it: JSON-LD publisher.name, else
	// og:site_name, else the domain.
	Publisher     string             `gorm:"index" json:"publisher"`
	Favicon       string             `json:"meta_favicon"`
	TopImage      string             `json:"top_image"`
	MetaImg       string             `json:"meta_img"`
	ReadMoreLink  string             `json:"read_more_link"`
	Images        []string           `gorm:"serializer:json" json:"images"`
	Movies        []string           `gorm:"serializer:json" json:"movies"`
	Tags          []string           `gorm:"serializer:json" json:"tags"`
	MetaKeywords  []string           `gorm:"serializer:json" json:"meta_keywords"`
	Keywords      []string           `gorm:"serializer:json" json:"keywords"`
	KeywordScores map[string]float64 `gorm:"serializer:json" json:"keyword_scores"`
	Entities      []newspaper.Entity `gorm:"serializer:json" json:"entities"`
	Summary       string             `json:"summary"`
	// Text is kept in a file of its own (texts.go), not in the database:
	// LoadText reads it. The article's HTML is not kept; the page stays in
	// the download cache.
	Text        string `gorm:"-" json:"text"`
	ArticleHTML string `gorm:"-" json:"article_html"`
	WordCount   int    `json:"word_count"`
	Fingerprint string `gorm:"index" json:"fingerprint"`
	// Paywalled: the page is not free to read, so Text is only its lead.
	Paywalled bool `gorm:"not null;default:false" json:"paywalled,omitempty"`
	// Read and Starred are set by the reader; saving the article again keeps
	// them.
	Read      bool      `gorm:"index;not null;default:false" json:"read"`
	Starred   bool      `gorm:"index;not null;default:false" json:"starred"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `gorm:"index" json:"updated_at"`
}

// Source is one crawled news site.
type Source struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	URL          string    `gorm:"uniqueIndex;not null" json:"url"`
	Domain       string    `gorm:"index" json:"domain"`
	Brand        string    `json:"brand"`
	Description  string    `json:"description"`
	Favicon      string    `json:"favicon"`
	LogoURL      string    `json:"logo_url"`
	Categories   []string  `gorm:"serializer:json" json:"categories"`
	Feeds        []string  `gorm:"serializer:json" json:"feeds"`
	ArticleURLs  []string  `gorm:"serializer:json" json:"articles"`
	ArticleCount int       `json:"article_count"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Store is an open database.
type Store struct {
	db *gorm.DB
	// rdb reads beside the writer: a pool of query-only connections, as
	// WAL lets readers run while a transaction writes. Lookups during a
	// crawl (failures, known URLs, feeds, the next site) waited for the
	// one connection behind every save. Nil for an in-memory database,
	// which a second connection would not see.
	rdb     *gorm.DB
	storyMu sync.Mutex  // serialises AssignStory
	sidx    *storyIndex // recent stories in memory; nil until read
	sqMu    sync.Mutex  // guards sq
	sq      []*storyReq // articles waiting for AssignStory

	rejMu    sync.Mutex
	rejected map[string]bool // rejected sites' domains; nil until read

	// texts is where articles' texts are kept, one file each (texts.go);
	// "" keeps them in memText, for an in-memory database.
	texts string
	// wq hands small writes to the writer goroutine, which commits them
	// in groups (write); wstop and wdone stop it on Close.
	wq           chan writeReq
	wstop, wdone chan struct{}
	closeOnce    sync.Once
	memMu        sync.Mutex
	memText      map[string]string
}

// Open opens (creating if needed) the SQLite database at path and brings its
// schema up to date. Use ":memory:" for a throwaway database.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("store: empty database path")
	}
	dsn := path
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("store: %w", err)
			}
		}
		// synchronous NORMAL: with WAL a commit no longer waits for the
		// disk (31.7 ms a commit against 0.02 ms on a busy machine), and the
		// database stays consistent; a power cut can lose the last commits.
		// Every save, probe and crawl record shares the one connection, so
		// fsync per commit capped a crawl at about 30 writes a second.
		dsn = path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"
	}
	// Opening applies the pragmas; switching a new file to WAL can fail at
	// once with SQLITE_BUSY (no busy wait) while another process does the
	// same, so it is retried like the migration.
	var db *gorm.DB
	var err error
	for attempt := 1; attempt <= 20; attempt++ {
		if db, err = gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard, NamingStrategy: namer{}}); err == nil || !transient(err) {
			break
		}
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	// SQLite has one writer; a single connection serialises writes from
	// concurrent downloads instead of failing them with SQLITE_BUSY.
	sqlDB.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: migrate: %w", err)
	}
	st := &Store{db: db, memText: map[string]string{},
		wq: make(chan writeReq), wstop: make(chan struct{}), wdone: make(chan struct{})}
	go st.writer()
	if path != ":memory:" {
		st.texts = textDirFor(path)
		rdb, err := gorm.Open(sqlite.Open(dsn+"&_pragma=query_only(1)"), &gorm.Config{Logger: logger.Discard, NamingStrategy: namer{}})
		if err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("store: open %s for reading: %w", path, err)
		}
		if r, err := rdb.DB(); err == nil {
			r.SetMaxOpenConns(readConns)
			r.SetMaxIdleConns(readConns)
		}
		st.rdb = rdb
	}
	st.Optimize()
	return st, nil
}

// readConns is how many connections read beside the writer.
const readConns = 4

// read is the handle for a query that only reads: the reader pool, or the
// writer's connection for an in-memory database.
func (s *Store) read() *gorm.DB {
	if s.rdb != nil {
		return s.rdb
	}
	return s.db
}

// Optimize lets SQLite gather the statistics its query planner needs,
// within a bounded amount of work. Without them it may pick an index on a
// column most rows share (names.type) over a selective one, and a lookup
// of a few rows reads thousands. Opening the store does it; a long-running
// service repeats it as tables grow.
func (s *Store) Optimize() {
	_ = s.db.Exec("PRAGMA analysis_limit=1000").Error
	_ = s.db.Exec("PRAGMA optimize=0x10002").Error
}

// migrate brings the schema up to date. Several processes opening a new
// database at once race to create the tables, and the losers fail with
// "already exists" (or find the database locked); once the winner is done the
// migration is a no-op, so those errors are retried.
func migrate(db *gorm.DB) error {
	var err error
	for attempt := 1; attempt <= 20; attempt++ {
		if err = renameLegacy(db); err != nil && !transient(err) {
			return err
		}
		if err = db.AutoMigrate(&Article{}, &Source{}, &JobRun{}, &FetchFailure{}, &HostBlock{}, &NewsSource{}, &SourceHit{}, &WatchMatch{}, &Model{}, &TrainingPage{}, &Feed{}, &Story{}, &StorySource{}, &Topic{}, &Vector{}, &Entity{}, &EntityName{}, &ArticleEntity{}, &WatchDef{}, &ConfigOverride{}); err == nil {
			if err := mergeLegacyTopics(db); err != nil {
				return err
			}
			// The sites still to probe, a few hundred of thousands: the
			// probe loop lists them after every probe, and through the
			// status index that read every site.
			if err := db.Exec("CREATE INDEX IF NOT EXISTS idx_sites_unprobed ON sites(id) WHERE probed IS NULL AND crawls = 0").Error; err != nil {
				return err
			}
			// Sites added before they were ranked start at the unranked score.
			return db.Model(&NewsSource{}).Where("crawls = 0 AND score = 0").Update("score", unrankedScore).Error
		} else if !transient(err) {
			return err
		}
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
	return err
}

// transient reports whether err comes from another connection using the
// database at the same moment.
func transient(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already exists") ||
		strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "busy")
}

// DB exposes the GORM handle for queries this package does not cover.
func (s *Store) DB() *gorm.DB { return s.db }

// Close closes the database.
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		close(s.wstop)
		<-s.wdone
	})
	if s.rdb != nil {
		if r, err := s.rdb.DB(); err == nil {
			_ = r.Close()
		}
	}
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// FromArticle converts a parsed newspaper.Article into a record.
func FromArticle(a *newspaper.Article) *Article {
	r := &Article{
		URL: a.URL, CanonicalURL: a.CanonicalURL, SourceURL: a.SourceURL, Site: site(a.URL),
		Title: a.Title, Authors: a.Authors, Language: a.Language, MetaLang: a.MetaLang,
		Description: a.Description, SiteName: a.SiteName, Publisher: a.Publisher, Favicon: a.Favicon,
		TopImage: a.TopImage, MetaImg: a.MetaImg, ReadMoreLink: a.ReadMoreLink,
		Images: a.Images, Movies: a.Movies, Tags: a.Tags, MetaKeywords: a.MetaKeywords,
		Keywords: a.Keywords, KeywordScores: a.KeywordScores, Entities: a.Entities,
		Summary: a.Summary, Text: a.Text, ArticleHTML: a.ArticleHTML,
		WordCount: len(strings.Fields(a.Text)), Fingerprint: a.Fingerprint(),
		Paywalled: a.Paywalled,
	}
	if !a.PublishDate.IsZero() {
		t := a.PublishDate.UTC()
		r.PublishDate = &t
	}
	return r
}

// Newspaper converts the record back into a newspaper.Article, e.g. to render
// it with the same JSON or CSV output as a fresh extraction.
func (r *Article) Newspaper() *newspaper.Article {
	a := newspaper.NewArticle(r.URL)
	a.CanonicalURL, a.SourceURL, a.ReadMoreLink = r.CanonicalURL, r.SourceURL, r.ReadMoreLink
	a.Title, a.Authors, a.Language, a.MetaLang = r.Title, r.Authors, r.Language, r.MetaLang
	a.Description, a.SiteName, a.Publisher, a.Favicon = r.Description, r.SiteName, r.Publisher, r.Favicon
	a.TopImage, a.MetaImg, a.Images, a.Movies = r.TopImage, r.MetaImg, r.Images, r.Movies
	a.Tags, a.MetaKeywords, a.Keywords, a.KeywordScores = r.Tags, r.MetaKeywords, r.Keywords, r.KeywordScores
	a.Entities, a.Summary, a.Text, a.ArticleHTML = r.Entities, r.Summary, r.Text, r.ArticleHTML
	if r.PublishDate != nil {
		a.PublishDate = *r.PublishDate
	}
	return a
}

// SaveArticle inserts the article, or updates the stored one with the same URL.
func (s *Store) SaveArticle(a *newspaper.Article) (*Article, error) {
	r := FromArticle(a)
	if err := s.upsertArticles([]*Article{r}); err != nil {
		return nil, err
	}
	return r, nil
}

// SaveArticles saves several articles in one transaction.
func (s *Store) SaveArticles(arts []*newspaper.Article) error {
	if len(arts) == 0 {
		return nil
	}
	recs := make([]*Article, len(arts))
	for i, a := range arts {
		recs[i] = FromArticle(a)
	}
	return s.upsertArticles(recs)
}

// SaveArticleBatch saves several articles in one transaction and returns
// their rows in order. The URLs must differ.
func (s *Store) SaveArticleBatch(arts []*newspaper.Article) ([]*Article, error) {
	recs := make([]*Article, len(arts))
	for i, a := range arts {
		recs[i] = FromArticle(a)
	}
	if err := s.upsertArticles(recs); err != nil {
		return nil, err
	}
	return recs, nil
}

func (s *Store) upsertArticles(recs []*Article) error {
	now := time.Now()
	for _, r := range recs { // the text first: a row never points at no file
		if err := s.putText(r, now); err != nil {
			return fmt.Errorf("store: article text: %w", err)
		}
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "url"}},
			DoUpdates: clause.AssignmentColumns(articleColumns),
		}).Create(recs).Error; err != nil {
			return err
		}
		return indexEntities(tx, recs, now)
	})
}

// articleColumns are updated when an article is saved again.
var articleColumns = []string{
	"canonical", "origin", "site", "title", "authors", "published", "language",
	"declared", "description", "brand", "publisher", "favicon", "image", "thumbnail",
	"more", "images", "movies", "tags", "keys", "keywords",
	"weights", "entities", "summary", "words",
	"fingerprint", "updated",
}

// SaveSource inserts or updates a crawled site.
func (s *Store) SaveSource(src *newspaper.Source) (*Source, error) {
	r := &Source{
		URL: src.URL, Domain: src.Domain, Brand: src.Brand, Description: src.Description,
		Favicon: src.Favicon, LogoURL: src.LogoURL, Categories: src.Categories,
		Feeds: src.Feeds, ArticleURLs: src.ArticleURLs(), ArticleCount: src.Size(),
	}
	err := s.write(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "url"}},
			DoUpdates: clause.AssignmentColumns([]string{"domain", "brand", "description", "favicon",
				"logo", "categories", "feeds", "links", "count", "updated"}),
		}).Create(r).Error
	})
	return r, err
}

// GetArticle finds an article by URL or canonical URL.
func (s *Store) GetArticle(rawURL string) (*Article, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, ErrNotFound
	}
	var r Article
	err := s.db.Where("url = ? OR canonical = ?", rawURL, rawURL).Order("updated DESC").First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err == nil {
		s.LoadText(&r)
	}
	return &r, err
}

// Query filters ListArticles. Zero fields do not filter.
type Query struct {
	Site     string    // host, e.g. "example.com" (www. is ignored)
	Language string    // ISO-639-1 code
	Since    time.Time // published at or after
	Until    time.Time // published before
	Search   string    // words that must all appear in the title, description or keywords
	Limit    int       // default 100; negative for no limit
	Offset   int
	// Order is "published" (newest first, the default), "saved" (most
	// recently saved first), or "title".
	Order   string
	Unread  bool   // only articles not marked read
	Starred bool   // only starred articles
	Watch   string // only articles this watch matched
	// Entity: only articles mentioning this named entity (a person,
	// organisation or place), by name, case ignored; EntityType narrows it
	// to PERSON, ORG, LOCATION, EVENT or MISC.
	Entity     string
	EntityType string
}

// ListArticles returns the articles matching q.
func (s *Store) ListArticles(q Query) ([]Article, error) {
	tx := s.filter(q)
	switch q.Order {
	case "", "published":
		tx = tx.Order("published IS NULL, published DESC, updated DESC")
	case "saved":
		tx = tx.Order("updated DESC")
	case "title":
		tx = tx.Order("title COLLATE NOCASE")
	default:
		return nil, fmt.Errorf("store: unknown order %q", q.Order)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 100
	}
	if limit > 0 {
		tx = tx.Limit(limit)
	}
	if q.Offset > 0 {
		tx = tx.Offset(q.Offset)
	}
	var out []Article
	return out, tx.Find(&out).Error
}

// CountArticles counts the articles matching q (Limit and Offset ignored).
func (s *Store) CountArticles(q Query) (int64, error) {
	var n int64
	return n, s.filter(q).Model(&Article{}).Count(&n).Error
}

func (s *Store) filter(q Query) *gorm.DB {
	tx := s.db.Model(&Article{})
	if q.Site != "" {
		tx = tx.Where("site = ?", strings.TrimPrefix(strings.ToLower(q.Site), "www."))
	}
	if q.Language != "" {
		tx = tx.Where("language = ?", strings.ToLower(q.Language))
	}
	if !q.Since.IsZero() {
		tx = tx.Where("published >= ?", q.Since.UTC())
	}
	if !q.Until.IsZero() {
		tx = tx.Where("published < ?", q.Until.UTC())
	}
	if q.Unread {
		tx = tx.Where("read = ?", false)
	}
	if q.Starred {
		tx = tx.Where("starred = ?", true)
	}
	if q.Watch != "" {
		tx = tx.Where("id IN (SELECT article FROM matches WHERE watch = ?)", q.Watch)
	}
	if q.Entity != "" {
		key, typ := ParseEntityQuery(q.Entity)
		if q.EntityType != "" {
			typ = strings.ToUpper(q.EntityType)
		}
		if c, ok := canonical[key]; ok { // "US" finds United States
			key = EntityKey(c[0])
		}
		cond, args := entityMatch(key, typ)
		tx = tx.Where("id IN (SELECT ae.article FROM mentions ae JOIN entities e ON e.id = ae.entity WHERE "+cond+")", args...)
	}
	for _, w := range strings.Fields(q.Search) {
		like := "%" + escapeLike(w) + "%"
		// The text is not in the database (texts.go): the title, the
		// description and the keywords are what a search reads.
		tx = tx.Where(`(title LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\' OR keywords LIKE ? ESCAPE '\')`, like, like, like)
	}
	return tx
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// DeleteArticle removes the article with this URL. It reports whether one was
// deleted.
func (s *Store) DeleteArticle(rawURL string) (bool, error) {
	var a Article
	if err := s.db.Select("id").Where("url = ?", rawURL).First(&a).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return s.DeleteArticleByID(a.ID)
}

// SetFlags changes an article's read and starred flags; nil leaves a flag
// as it is.
func (s *Store) SetFlags(id uint, read, starred *bool) error {
	upd := map[string]any{}
	if read != nil {
		upd["read"] = *read
	}
	if starred != nil {
		upd["starred"] = *starred
	}
	if len(upd) == 0 {
		_, err := s.GetArticleByID(id)
		return err
	}
	// UpdateColumns: changing a flag is not an update of the article, so
	// updated_at (the time it was saved) stays.
	res := s.db.Model(&Article{}).Where("id = ?", id).UpdateColumns(upd)
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

// DeleteArticleByID removes the article with this ID. It reports whether one
// was deleted.
func (s *Store) DeleteArticleByID(id uint) (bool, error) {
	var n int64
	var url string
	if err := s.db.Model(&Article{}).Where("id = ?", id).Pluck("url", &url).Error; err != nil {
		return false, err
	}
	defer func() {
		if n > 0 {
			s.dropText(url)
		}
	}()
	s.storyMu.Lock()
	defer s.storyMu.Unlock()
	s.sidx = nil // its story loses a source
	now := time.Now()
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Its entities lose a mention, its story an article.
		if err := indexEntities(tx, []*Article{{ID: id}}, now); err != nil {
			return err
		}
		var stories []uint
		if err := tx.Model(&StorySource{}).Where("article = ?", id).Pluck("story", &stories).Error; err != nil {
			return err
		}
		for _, m := range []any{&WatchMatch{}, &StorySource{}} {
			if err := tx.Where("article = ?", id).Delete(m).Error; err != nil {
				return err
			}
		}
		if err := deleteOwned(tx, KindArticle, id); err != nil {
			return err
		}
		res := tx.Delete(&Article{}, id)
		n = res.RowsAffected
		if res.Error != nil {
			return res.Error
		}
		for _, st := range stories {
			var left int64
			if err := tx.Model(&StorySource{}).Where("story = ?", st).Count(&left).Error; err != nil {
				return err
			}
			if left == 0 {
				if err := deleteStory(tx, st); err != nil {
					return err
				}
			} else if err := refreshStory(tx, st, now); err != nil {
				return err
			}
		}
		return nil
	})
	return n > 0, err
}

// SiteSummary is one site's articles: how many, how many unread, and the
// newest publish or save time.
type SiteSummary struct {
	Site     string    `json:"site"`
	Articles int64     `json:"articles"`
	Unread   int64     `json:"unread"`
	Latest   time.Time `json:"latest"`
}

// Sites summarises the stored articles per site, the site with the most
// recent article first.
func (s *Store) Sites() ([]SiteSummary, error) {
	type row struct {
		Site     string
		Articles int64
		Unread   int64
		Latest   string
	}
	var rows []row
	err := s.db.Model(&Article{}).
		Select("site, COUNT(*) AS articles, SUM(CASE WHEN read THEN 0 ELSE 1 END) AS unread, " +
			"MAX(COALESCE(published, updated)) AS latest").
		Group("site").Order("latest DESC, site").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]SiteSummary, len(rows))
	for i, r := range rows {
		out[i] = SiteSummary{Site: r.Site, Articles: r.Articles, Unread: r.Unread, Latest: parseTime(r.Latest)}
	}
	return out, nil
}

// parseTime reads a time as SQLite returns it from an aggregate.
func parseTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// ListSources returns the crawled sites, most recently updated first.
func (s *Store) ListSources() ([]Source, error) {
	var out []Source
	return out, s.db.Order("updated DESC").Find(&out).Error
}

// SiteCount is the number of stored articles from one site.
type SiteCount struct {
	Site     string `json:"site"`
	Articles int64  `json:"articles"`
}

// Stats summarises the database.
type Stats struct {
	Articles int64       `json:"articles"`
	Sources  int64       `json:"sources"`
	Sites    []SiteCount `json:"sites"`
}

// Stats counts articles overall and per site.
func (s *Store) Stats() (Stats, error) {
	var st Stats
	if err := s.db.Model(&Article{}).Count(&st.Articles).Error; err != nil {
		return st, err
	}
	if err := s.db.Model(&Source{}).Count(&st.Sources).Error; err != nil {
		return st, err
	}
	err := s.db.Model(&Article{}).Select("site, COUNT(*) AS articles").
		Group("site").Order("articles DESC, site").Scan(&st.Sites).Error
	return st, err
}

func site(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// ExpiredArticles returns up to limit IDs of articles first saved before
// cutoff, oldest first: those an article TTL removes. keepStarred and
// keepMatched leave out starred articles and those a watch matched.
func (s *Store) ExpiredArticles(cutoff time.Time, keepStarred, keepMatched bool, limit int) ([]uint, error) {
	q := s.db.Model(&Article{}).Where("created < ?", cutoff)
	if keepStarred {
		q = q.Where("starred = ?", false)
	}
	if keepMatched {
		q = q.Where("id NOT IN (?)", s.db.Model(&WatchMatch{}).Select("article"))
	}
	var ids []uint
	err := q.Order("created, id").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}
