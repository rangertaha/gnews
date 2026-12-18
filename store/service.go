// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Records kept by the crawling service (gnews server): one row per job run,
// the URLs that failed and when to try them again, and the hosts that blocked
// us.

// JobRun is one run of a scheduled job.
type JobRun struct {
	ID         uint       `gorm:"primaryKey" json:"id"`
	Job        string     `gorm:"index;not null" json:"job"`
	Trigger    string     `json:"trigger"` // "schedule" or "api"
	StartedAt  time.Time  `gorm:"index" json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Found      int        `json:"found"`   // URLs the job discovered
	New        int        `json:"new"`     // of those, not yet in the database
	Saved      int        `json:"saved"`   // articles saved
	Failed     int        `json:"failed"`  // downloads or parses that failed
	Skipped    int        `json:"skipped"` // left for later: retry not due, host blocked, run stopped
	Matched    int        `json:"matched"` // saved articles a watch matched
	Error      string     `json:"error,omitempty"`
	// Stopped is set when the service shut down before the run finished
	// its work: the next start treats the job as overdue.
	Stopped bool `json:"stopped,omitempty"`
}

// FetchFailure is a URL that could not be saved, and when to try it again.
type FetchFailure struct {
	URL         string    `gorm:"primaryKey" json:"url"`
	Host        string    `gorm:"index" json:"host"`
	Job         string    `json:"job"`
	Attempts    int       `json:"attempts"`
	Cause       string    `json:"cause"` // timeout, http_503, blocked, not_article, …
	LastError   string    `json:"last_error"`
	NextAttempt time.Time `gorm:"index" json:"next_attempt"`
	GaveUp      bool      `json:"gave_up"` // never retried
	// FailingSince is when the URL first failed in this run of failures.
	FailingSince *time.Time `json:"failing_since,omitempty"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// HostBlock records a host whose bot protection turned us away.
type HostBlock struct {
	Host       string    `gorm:"primaryKey" json:"host"`
	Protection string    `json:"protection"` // Cloudflare, PerimeterX, …
	Until      time.Time `json:"until"`
	Count      int       `json:"count"` // times blocked
	UpdatedAt  time.Time `json:"updated_at"`
}

// GetArticleByID finds an article by its database ID.
func (s *Store) GetArticleByID(id uint) (*Article, error) {
	var r Article
	err := s.db.First(&r, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &r, err
}

// KnownURLs returns the subset of urls already saved, by URL or canonical URL.
func (s *Store) KnownURLs(urls []string) (map[string]bool, error) {
	known := make(map[string]bool, len(urls))
	const batch = 400 // stay well under SQLite's variable limit
	for i := 0; i < len(urls); i += batch {
		part := urls[i:min(i+batch, len(urls))]
		var rows []Article
		err := s.read().Select("url", "canonical").
			Where("url IN ? OR canonical IN ?", part, part).Find(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			known[r.URL] = true
			if r.CanonicalURL != "" {
				known[r.CanonicalURL] = true
			}
		}
	}
	return known, nil
}

// StartRun records the start of a job run.
func (s *Store) StartRun(job, trigger string, at time.Time) (*JobRun, error) {
	r := &JobRun{Job: job, Trigger: trigger, StartedAt: at.UTC()}
	return r, s.db.Create(r).Error
}

// GetRun returns one run by ID.
func (s *Store) GetRun(id uint) (*JobRun, error) {
	var r JobRun
	err := s.db.First(&r, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &r, err
}

// FinishRun stores the outcome of a run.
func (s *Store) FinishRun(r *JobRun) error {
	return s.db.Save(r).Error
}

// LastRuns returns the most recent run of each job, keyed by job name.
func (s *Store) LastRuns() (map[string]JobRun, error) {
	var rows []JobRun
	err := s.db.Where("id IN (?)", s.db.Model(&JobRun{}).Select("MAX(id)").Group("job")).Find(&rows).Error
	out := make(map[string]JobRun, len(rows))
	for _, r := range rows {
		out[r.Job] = r
	}
	return out, err
}

// ListRuns returns the newest runs, of one job or (job "") all of them.
func (s *Store) ListRuns(job string, limit int) ([]JobRun, error) {
	tx := s.db.Order("id DESC")
	if job != "" {
		tx = tx.Where("job = ?", job)
	}
	if limit > 0 {
		tx = tx.Limit(limit)
	}
	var out []JobRun
	return out, tx.Find(&out).Error
}

// Failures returns the recorded failures for urls, keyed by URL.
func (s *Store) Failures(urls []string) (map[string]FetchFailure, error) {
	out := make(map[string]FetchFailure)
	const batch = 400
	for i := 0; i < len(urls); i += batch {
		var rows []FetchFailure
		if err := s.read().Where("url IN ?", urls[i:min(i+batch, len(urls))]).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.URL] = r
		}
	}
	return out, nil
}

// RecordFailure stores a failed attempt at f.URL. f.Attempts should already
// count this attempt.
func (s *Store) RecordFailure(f *FetchFailure) error {
	return s.write(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(f).Error
	})
}

// ClearFailure forgets a URL's failures, once it has been saved.
func (s *Store) ClearFailure(rawURL string) error {
	return s.write(func(tx *gorm.DB) error {
		return tx.Where("url = ?", rawURL).Delete(&FetchFailure{}).Error
	})
}

// ListFailures returns failures, most recent first.
func (s *Store) ListFailures(limit int) ([]FetchFailure, error) {
	tx := s.db.Order("updated DESC")
	if limit > 0 {
		tx = tx.Limit(limit)
	}
	var out []FetchFailure
	return out, tx.Find(&out).Error
}

// BlockHost records that host turned us away with protection, until until.
func (s *Store) BlockHost(host, protection string, until time.Time) error {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	return s.write(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "host"}},
			DoUpdates: clause.Assignments(map[string]any{
				"protection": protection, "until": until.UTC(),
				"count": gorm.Expr("blocks.count + 1"), "updated": time.Now().UTC(),
			}),
		}).Create(&HostBlock{Host: host, Protection: protection, Until: until.UTC(), Count: 1}).Error
	})
}

// BlockedHosts returns the hosts still blocked at now, keyed by host.
func (s *Store) BlockedHosts(now time.Time) (map[string]HostBlock, error) {
	var rows []HostBlock
	if err := s.read().Where("until > ?", now.UTC()).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]HostBlock, len(rows))
	for _, r := range rows {
		out[r.Host] = r
	}
	return out, nil
}
