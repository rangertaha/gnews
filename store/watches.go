// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// WatchMatch is a saved article a watch matched.
type WatchMatch struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Watch     string    `gorm:"uniqueIndex:idx_watch_article;index;not null" json:"watch"`
	ArticleID uint      `gorm:"uniqueIndex:idx_watch_article;index;not null" json:"article_id"`
	StoryID   uint      `gorm:"index" json:"story_id"` // the story the article is in
	URL       string    `json:"url"`
	Site      string    `json:"site"`
	Title     string    `json:"title"`
	Snippet   string    `json:"snippet"` // the matching text, in context
	MatchedAt time.Time `gorm:"index" json:"matched_at"`
}

// Match is what a watch found in an article.
type Match struct {
	Watch   string
	Snippet string
}

// RecordMatches records the watches that matched a saved article in story
// storyID. It returns the matches recorded now (an article saved again
// does not match again) and, of those, the ones new for the story: the
// first match of each watch in a story is the one notified.
func (s *Store) RecordMatches(a *Article, storyID uint, matches []Match, now time.Time) (added, firstInStory []WatchMatch, err error) {
	err = s.db.Transaction(func(tx *gorm.DB) error {
		for _, m := range matches {
			var seen int64
			if storyID != 0 {
				if err := tx.Model(&WatchMatch{}).Where("watch = ? AND story_id = ?", m.Watch, storyID).
					Count(&seen).Error; err != nil {
					return err
				}
			}
			wm := WatchMatch{Watch: m.Watch, ArticleID: a.ID, StoryID: storyID, URL: a.URL, Site: a.Site,
				Title: a.Title, Snippet: m.Snippet, MatchedAt: now}
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&wm)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected > 0 {
				added = append(added, wm)
				if seen == 0 {
					firstInStory = append(firstInStory, wm)
				}
			}
		}
		return nil
	})
	return added, firstInStory, err
}

// WatchStats is how many articles a watch has matched, and when it last did.
type WatchStats struct {
	Matches   int64
	LastMatch time.Time
}

// WatchStats returns each watch's matches, by name.
func (s *Store) WatchStats() (map[string]WatchStats, error) {
	var rows []struct {
		Watch string
		N     int64
		Last  string
	}
	err := s.db.Model(&WatchMatch{}).Select("watch, COUNT(*) AS n, MAX(matched_at) AS last").
		Group("watch").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]WatchStats, len(rows))
	for _, r := range rows {
		st := WatchStats{Matches: r.N}
		for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano} {
			if t, err := time.Parse(layout, r.Last); err == nil {
				st.LastMatch = t
				break
			}
		}
		out[r.Watch] = st
	}
	return out, nil
}

// ArticleWatches returns the watches that matched each of the articles, by
// article ID.
func (s *Store) ArticleWatches(ids []uint) (map[uint][]string, error) {
	out := map[uint][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []WatchMatch
	if err := s.db.Select("watch, article_id").Where("article_id IN ?", ids).Order("watch").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ArticleID] = append(out[r.ArticleID], r.Watch)
	}
	return out, nil
}

// CreditSource counts a watch match for the news source with this domain:
// sources with matches are crawled first, and with a larger limit. A
// candidate is made active when activate is set. It does nothing for a
// domain that is not a source.
func (s *Store) CreditSource(domain string, activate bool, now time.Time) (*NewsSource, error) {
	var src NewsSource
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("domain = ?", domain).First(&src).Error; err != nil {
			return err
		}
		src.Matches++
		src.LastMatch = &now
		if activate && src.Status == SourceCandidate {
			src.Status = SourceActive
		}
		return tx.Save(&src).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &src, err
}
