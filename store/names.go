// SPDX-License-Identifier: MIT

package store

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Table and column names are one word each (shared with newspaper-rs).
// Go types keep their descriptive names; naming maps them. JSON keeps the
// newspaper4k field names: only the database names are short.

// tableNames maps GORM's default table name to ours.
var tableNames = map[string]string{
	"article_entities": "mentions",
	"entity_names":     "names",
	"story_sources":    "members",
	"config_overrides": "settings",
	"fetch_failures":   "failures",
	"host_blocks":      "blocks",
	"job_runs":         "runs",
	"news_sources":     "sites",
	"sources":          "domains",
	"source_hits":      "hits",
	"training_pages":   "samples",
	"watch_defs":       "watches",
	"watch_matches":    "matches",
}

// columnNames maps GORM's default column name to ours, in every table;
// tableColumns overrides it for one table.
var columnNames = map[string]string{
	"created_at": "created", "updated_at": "updated",
	"first_seen": "first", "last_seen": "last",
	"last_error": "error", "failing_since": "failing",
	"article_id": "article", "entity_id": "entity", "story_id": "story",
	"tagged_at": "tagged", "started_at": "started", "finished_at": "finished",
	"matched_at": "matched", "seen_at": "seen", "labeled_at": "labeled", "labeled_by": "labeler",
	"next_check": "due", "last_check": "checked", "last_new": "fresh",
	"e_tag": "etag", "last_modified": "modified",
	"next_attempt": "retry", "gave_up": "abandoned",
	"last_crawl": "crawled", "last_match": "matched", "next_crawl": "due",
	"saved_avg": "yield", "matched_avg": "relevance",
	"logo_url": "logo", "article_urls": "links", "article_count": "count",
	"html_gzip": "page", "not_article": "rejected",
	"canonical_url": "canonical", "source_url": "origin", "publish_date": "published",
	"meta_lang": "declared", "site_name": "brand", "top_image": "image",
	"meta_img": "thumbnail", "read_more_link": "more", "meta_keywords": "keys",
	"keyword_scores": "weights", "article_html": "html", "word_count": "words",
}

var tableColumns = map[string]map[string]string{
	"mentions": {"mentions": "count"},
}

// namer is GORM's naming strategy with our table and column names.
type namer struct{ schema.NamingStrategy }

func (n namer) TableName(str string) string {
	t := n.NamingStrategy.TableName(str)
	if m, ok := tableNames[t]; ok {
		return m
	}
	return t
}

func (n namer) ColumnName(table, column string) string {
	c := n.NamingStrategy.ColumnName(table, column)
	if m, ok := tableColumns[table][c]; ok {
		return m
	}
	if m, ok := columnNames[c]; ok {
		return m
	}
	return c
}

// renameLegacy renames the tables and columns of a database made before
// the one-word names, in place, before AutoMigrate runs. Tables are
// renamed in an order that frees a name before it is reused ("sources"
// becomes "domains" before "news_sources" becomes "sites"). Merged tables
// (topics, vectors) are filled from the old ones by mergeLegacy.
func renameLegacy(db *gorm.DB) error {
	has := func(t string) bool {
		var n int
		db.Raw("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", t).Scan(&n)
		return n > 0
	}
	if !has("articles") && !has("job_runs") && !has("sources") {
		return nil // a new database
	}
	order := []string{"sources", "article_entities", "entity_names", "story_sources", "config_overrides",
		"fetch_failures", "host_blocks", "job_runs", "news_sources", "source_hits", "training_pages",
		"watch_defs", "watch_matches"}
	for _, old := range order {
		// "sources" is the old memo only when news_sources is still there
		// (or it has the memo's columns); a renamed sites table is never
		// touched again.
		if !has(old) {
			continue
		}
		if old == "sources" && !hasColumn(db, "sources", "article_urls") {
			continue
		}
		neu := tableNames[old]
		if has(neu) {
			return fmt.Errorf("store: cannot rename %s to %s: %s exists", old, neu, neu)
		}
		if err := db.Exec(fmt.Sprintf("ALTER TABLE %q RENAME TO %q", old, neu)).Error; err != nil {
			return err
		}
	}
	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'").Scan(&tables).Error; err != nil {
		return err
	}
	for _, t := range tables {
		var cols []struct{ Name string }
		if err := db.Raw(fmt.Sprintf("PRAGMA table_info(%q)", t)).Scan(&cols).Error; err != nil {
			return err
		}
		present := map[string]bool{}
		for _, c := range cols {
			present[c.Name] = true
		}
		for _, c := range cols {
			to, ok := tableColumns[t][c.Name]
			if !ok {
				to, ok = columnNames[c.Name]
			}
			if !ok || present[to] {
				continue
			}
			if err := db.Exec(fmt.Sprintf("ALTER TABLE %q RENAME COLUMN %q TO %q", t, c.Name, to)).Error; err != nil {
				return err
			}
			present[to] = true
		}
	}
	return nil
}

func hasColumn(db *gorm.DB, table, column string) bool {
	var cols []struct{ Name string }
	db.Raw(fmt.Sprintf("PRAGMA table_info(%q)", table)).Scan(&cols)
	for _, c := range cols {
		if strings.EqualFold(c.Name, column) {
			return true
		}
	}
	return false
}
