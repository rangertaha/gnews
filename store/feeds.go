// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Feed statuses.
const (
	FeedActive = "active" // checked on its schedule
	FeedPaused = "paused" // kept, not checked
	FeedFailed = "failed" // given up on after repeated errors; not checked
	// FeedRejected is a feed of a rejected site: not checked until the
	// site is approved.
	FeedRejected = "rejected"
)

// Feed is an RSS, Atom or JSON feed, checked on its own schedule for new
// articles.
type Feed struct {
	ID     uint   `gorm:"primaryKey" json:"id"`
	URL    string `gorm:"uniqueIndex;not null" json:"url"`
	Domain string `gorm:"index;not null" json:"domain"` // the site it belongs to, without "www."
	Title  string `json:"title,omitempty"`
	Kind   string `json:"kind"` // "rss", "atom", "json" or "sitemap" (a news sitemap)
	Status string `gorm:"index;not null" json:"status"`
	Origin string `json:"origin"` // how it was found: "crawl", "user"
	// Schedule is the feed's own cron schedule, set by the user; empty
	// for the adaptive one: checked every Interval, which follows how
	// often the feed publishes.
	Schedule  string        `json:"schedule,omitempty"`
	Interval  time.Duration `json:"interval"`
	NextCheck time.Time     `gorm:"index" json:"next_check"`
	LastCheck *time.Time    `json:"last_check,omitempty"`
	// LastNew is when a check last found an item not seen before.
	LastNew      *time.Time `json:"last_new,omitempty"`
	ETag         string     `json:"-"`
	LastModified string     `json:"-"`
	Seen         []string   `gorm:"serializer:json" json:"-"` // the item links of the last check
	Checks       int        `json:"checks"`
	Items        int        `json:"items"`                   // new items found, all checks
	Failures     int        `json:"failures"`                // errors in a row
	FailingSince *time.Time `json:"failing_since,omitempty"` // first of those errors
	LastError    string     `json:"last_error,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// ErrFeedNotFound is returned for a feed the store doesn't have.
var ErrFeedNotFound = fmt.Errorf("store: feed: %w", ErrNotFound)

// feedDomain returns the site a feed URL belongs to, without "www.".
func feedDomain(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// SaveFeeds records the feeds a crawl of domain found. Known feeds are
// left as they are; new ones are active and due at once.
func (s *Store) SaveFeeds(domain string, feedURLs []string, kind, origin string, now time.Time) (added int, err error) {
	var rows []Feed
	for _, u := range feedURLs {
		if !strings.HasPrefix(u, "http") {
			continue
		}
		d := domain
		if d == "" {
			d = feedDomain(u)
		}
		if s.Rejected(d) || s.Rejected(feedDomain(u)) {
			continue
		}
		rows = append(rows, Feed{URL: u, Domain: d, Kind: kind, Status: FeedActive, Origin: origin, NextCheck: now})
	}
	if len(rows) == 0 {
		return 0, nil
	}
	err = s.write(func(tx *gorm.DB) error {
		added = 0
		for i := range rows {
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows[i])
			if res.Error != nil {
				return res.Error
			}
			added += int(res.RowsAffected)
		}
		return nil
	})
	return added, err
}

// AddFeed adds a feed by hand, on its own schedule or ("") the adaptive
// one. A known feed is made active and given the schedule.
func (s *Store) AddFeed(rawURL, schedule string, now time.Time) (*Feed, error) {
	if !strings.HasPrefix(rawURL, "http") || feedDomain(rawURL) == "" {
		return nil, errors.New("store: a feed's URL must be http(s)")
	}
	if s.Rejected(feedDomain(rawURL)) {
		return nil, fmt.Errorf("%s: %w", feedDomain(rawURL), ErrRejected)
	}
	f := &Feed{URL: rawURL, Domain: feedDomain(rawURL), Status: FeedActive, Origin: "user", Schedule: schedule, NextCheck: now}
	err := s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "url"}},
		DoUpdates: clause.Assignments(map[string]any{"status": FeedActive, "schedule": schedule, "due": now, "failures": 0}),
	}).Create(f).Error
	if err != nil {
		return nil, err
	}
	return s.GetFeed(rawURL)
}

// AddFeedIfNew adds a feed on the adaptive schedule unless it is known; a
// known one is left as it is. It reports whether the feed was added.
func (s *Store) AddFeedIfNew(rawURL string, now time.Time) (bool, error) {
	if !strings.HasPrefix(rawURL, "http") || feedDomain(rawURL) == "" {
		return false, errors.New("store: a feed's URL must be http(s)")
	}
	if s.Rejected(feedDomain(rawURL)) {
		return false, nil
	}
	f := &Feed{URL: rawURL, Domain: feedDomain(rawURL), Status: FeedActive, Origin: "config", NextCheck: now}
	res := s.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "url"}}, DoNothing: true}).Create(f)
	return res.RowsAffected > 0, res.Error
}

// GetFeed returns a feed by its URL or ID.
func (s *Store) GetFeed(urlOrID string) (*Feed, error) {
	var f Feed
	q := s.db.Where("url = ?", urlOrID)
	if id := strings.TrimLeft(urlOrID, "0123456789"); id == "" && urlOrID != "" {
		q = s.db.Where("id = ? OR url = ?", urlOrID, urlOrID)
	}
	if err := q.First(&f).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFeedNotFound
		}
		return nil, err
	}
	return &f, nil
}

// ListFeeds returns the feeds, of one domain and one status when given,
// by domain then URL.
func (s *Store) ListFeeds(domain, status string) ([]Feed, error) {
	q := s.db.Order("domain, url")
	if domain != "" {
		q = q.Where("domain = ?", strings.TrimPrefix(strings.ToLower(domain), "www."))
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var out []Feed
	return out, q.Find(&out).Error
}

// FeedURLs returns the URLs of a domain's active and paused feeds, for a
// crawl to start from.
func (s *Store) FeedURLs(domain string) ([]string, error) {
	var out []string
	err := s.read().Model(&Feed{}).Where("domain = ? AND status <> ?", strings.TrimPrefix(strings.ToLower(domain), "www."), FeedFailed).
		Order("url").Pluck("url", &out).Error
	return out, err
}

// DueFeeds returns up to limit active feeds due at now, the longest
// overdue first.
func (s *Store) DueFeeds(now time.Time, limit int) ([]Feed, error) {
	var out []Feed
	return out, s.read().Where("status = ? AND due <= ?", FeedActive, now).Order("due").Limit(limit).Find(&out).Error
}

// SaveFeedCheck stores the outcome of a check: f as the checker updated it.
func (s *Store) SaveFeedCheck(f *Feed) error {
	return s.db.Model(&Feed{}).Where("id = ?", f.ID).Select(
		"title", "kind", "status", "interval", "due", "checked", "fresh", "etag", "modified",
		"seen", "checks", "items", "failures", "failing", "error").Updates(f).Error
}

// UpdateFeed changes a feed's status and schedule; nil leaves either as it
// is. A changed feed is due at once.
func (s *Store) UpdateFeed(urlOrID string, status, schedule *string, now time.Time) (*Feed, error) {
	f, err := s.GetFeed(urlOrID)
	if err != nil {
		return nil, err
	}
	set := map[string]any{"due": now}
	if status != nil {
		switch *status {
		case FeedActive, FeedPaused:
			set["status"] = *status
			set["failures"] = 0
			set["failing"] = nil
		default:
			return nil, errors.New("store: a feed's status is active or paused")
		}
	}
	if schedule != nil {
		set["schedule"] = *schedule
	}
	if err := s.db.Model(&Feed{}).Where("id = ?", f.ID).Updates(set).Error; err != nil {
		return nil, err
	}
	return s.GetFeed(f.URL)
}

// DeleteFeed removes a feed.
func (s *Store) DeleteFeed(urlOrID string) error {
	f, err := s.GetFeed(urlOrID)
	if err != nil {
		return err
	}
	return s.db.Delete(&Feed{}, f.ID).Error
}
