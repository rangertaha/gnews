// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

// A database made before the one-word names opens with its tables and
// columns renamed in place, the topic and vector tables merged, and its
// data kept.
func TestLegacyNamesMigrated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE articles (id integer PRIMARY KEY, url text UNIQUE, canonical_url text, publish_date datetime, site_name text, word_count integer, created_at datetime, updated_at datetime)`,
		`INSERT INTO articles VALUES (1, 'https://example.com/a', 'https://example.com/a', '2026-12-01 10:00:00', 'Example News', 321, '2026-12-01 10:05:00', '2026-12-01 10:05:00')`,
		`CREATE TABLE entities (id integer PRIMARY KEY, type text, key text, name text, articles integer, mentions integer, first_seen datetime, last_seen datetime)`,
		`INSERT INTO entities VALUES (7, 'PERSON', 'ada lovelace', 'Ada Lovelace', 1, 3, '2026-12-01', '2026-12-01')`,
		`CREATE TABLE article_entities (article_id integer, entity_id integer, mentions integer, PRIMARY KEY (article_id, entity_id))`,
		`INSERT INTO article_entities VALUES (1, 7, 3)`,
		`CREATE TABLE article_topics (article_id integer, code text, score real, model text, tagged_at datetime, PRIMARY KEY (article_id, code))`,
		`INSERT INTO article_topics VALUES (1, '11000000', 0.61, 'nomic-embed-text', '2026-12-01 11:00:00')`,
		`CREATE TABLE article_vectors (article_id integer, model text, vector blob, created_at datetime, PRIMARY KEY (article_id, model))`,
		`INSERT INTO article_vectors VALUES (1, 'nomic-embed-text', x'0000803f', '2026-12-01 11:00:00')`,
		`CREATE TABLE topic_vectors (code text, model text, vector blob, PRIMARY KEY (code, model))`,
		`INSERT INTO topic_vectors VALUES ('11000000', 'nomic-embed-text', x'0000803f')`,
		`CREATE TABLE sources (id integer PRIMARY KEY, url text, domain text, article_urls text, article_count integer, logo_url text)`,
		`INSERT INTO sources VALUES (1, 'https://example.com', 'example.com', '[]', 0, '')`,
		`CREATE TABLE news_sources (id integer PRIMARY KEY, domain text UNIQUE, url text, status text, next_crawl datetime, saved_avg real)`,
		`INSERT INTO news_sources VALUES (1, 'example.com', 'https://example.com', 'active', NULL, 2.5)`,
		`CREATE TABLE job_runs (id integer PRIMARY KEY, job text, trigger text, started_at datetime, finished_at datetime)`,
		`INSERT INTO job_runs VALUES (1, 'site', 'api', '2026-12-01 10:00:00', '2026-12-01 10:01:00')`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = raw.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	tables := map[string]bool{}
	var names []string
	st.db.Raw("SELECT name FROM sqlite_master WHERE type = 'table'").Scan(&names)
	for _, n := range names {
		tables[n] = true
	}
	for _, gone := range []string{"article_entities", "article_topics", "article_vectors", "topic_vectors", "news_sources", "job_runs"} {
		if tables[gone] {
			t.Errorf("table %s still there", gone)
		}
	}
	for _, want := range []string{"mentions", "topics", "vectors", "domains", "sites", "runs"} {
		if !tables[want] {
			t.Errorf("no table %s (have %v)", want, names)
		}
	}
	for _, n := range names {
		var cols []struct{ Name string }
		st.db.Raw(`PRAGMA table_info("` + n + `")`).Scan(&cols)
		for _, c := range cols {
			if !strings.HasPrefix(n, "sqlite_") && containsUnderscore(c.Name) {
				t.Errorf("%s.%s is not one word", n, c.Name)
			}
		}
		if !strings.HasPrefix(n, "sqlite_") && containsUnderscore(n) { // SQLite's own tables
			t.Errorf("table %s is not one word", n)
		}
	}

	a, err := st.GetArticle("https://example.com/a")
	if err != nil || a.SiteName != "Example News" || a.WordCount != 321 || a.PublishDate == nil {
		t.Errorf("article after migration: %+v, %v", a, err)
	}
	ents, err := st.ArticleEntities(1)
	if err != nil || len(ents) != 1 || ents[0].Name != "Ada Lovelace" || ents[0].Mentions != 3 {
		t.Errorf("entities: %+v, %v", ents, err)
	}
	tags, err := st.ArticleTopics(1)
	if err != nil || len(tags) != 1 || tags[0].Code != "11000000" {
		t.Errorf("topics: %+v, %v", tags, err)
	}
	tv, err := st.TopicVectors("nomic-embed-text")
	if err != nil || len(tv["11000000"]) != 1 || tv["11000000"][0] != 1 {
		t.Errorf("topic vectors: %v, %v", tv, err)
	}
	if v, err := st.VectorsSince("nomic-embed-text", a.CreatedAt.AddDate(0, 0, -1)); err != nil || len(v[1]) != 1 {
		t.Errorf("article vectors: %v, %v", v, err)
	}
	var site NewsSource
	if err := st.db.First(&site).Error; err != nil || site.Domain != "example.com" || site.SavedAvg != 2.5 {
		t.Errorf("sites: %+v, %v", site, err)
	}

	// Opening again is a no-op.
	_ = st.Close()
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	_ = st2.Close()
}

func containsUnderscore(s string) bool {
	for _, r := range s {
		if r == '_' {
			return true
		}
	}
	return false
}
