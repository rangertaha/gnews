// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Tracked site statuses.
const (
	SourceCandidate = "candidate" // sent by clients, not crawled yet
	SourceActive    = "active"    // crawled on the sites schedule
	SourcePaused    = "paused"    // not crawled for now
	SourceRejected  = "rejected"  // never made active by articles clients send
)

// Tracked site origins.
const (
	OriginClient = "client" // articles from it were sent by a client
	OriginManual = "manual" // added by hand
	OriginImport = "import" // imported from a list of news sites
)

// maxQueries is how many searches a site remembers.
const maxQueries = 10

// NewsSource is a news site the server knows: articles from it were sent
// by a client, or it was added by hand. Active sites are crawled.
type NewsSource struct {
	ID        uint       `gorm:"primaryKey" json:"id"`
	Domain    string     `gorm:"uniqueIndex;not null" json:"domain"` // without "www."
	URL       string     `json:"url"`                                // home page, where crawls start
	Name      string     `json:"name"`
	Status    string     `gorm:"index;not null" json:"status"`
	Origin    string     `json:"origin"`
	Sent      int        `json:"sent"` // distinct articles clients sent from it
	Queries   []string   `gorm:"serializer:json" json:"queries"`
	Country   string     `json:"country,omitempty"`
	FirstSeen time.Time  `json:"first_seen"`
	LastSeen  time.Time  `json:"last_seen"`
	LastCrawl *time.Time `json:"last_crawl,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	// Schedule is its own cron schedule; empty for the shared sources
	// schedule.
	Schedule  string     `json:"schedule,omitempty"`
	Matches   int        `json:"matches"` // saved articles from it that a watch matched
	LastMatch *time.Time `json:"last_match,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// SourceHit is one article a client sent from a news source, so that an
// article sent again is not counted twice.
type SourceHit struct {
	ID     uint      `gorm:"primaryKey"`
	Domain string    `gorm:"uniqueIndex:idx_source_hit;not null"`
	URL    string    `gorm:"uniqueIndex:idx_source_hit;not null"`
	SeenAt time.Time `gorm:"not null"`
}

// ErrInvalidSource is returned for a URL or domain that names no site.
var ErrInvalidSource = errors.New("store: invalid source")

// SiteDomain is the domain a URL or bare domain names: lower case, without
// "www.".
func SiteDomain(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || !strings.Contains(u.Hostname(), ".") {
		return "", fmt.Errorf("%w: %q", ErrInvalidSource, raw)
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."), nil
}

// Sighting is a site some articles sent by a client come from.
type Sighting struct {
	Domain   string
	Name     string
	URL      string // home page
	Country  string
	Articles []string // article URLs
}

// RecordSightings records the sites articles sent by a client come from:
// new ones as candidates, and each one's distinct articles. It returns the
// sites, in the order given, and how many were new.
func (s *Store) RecordSightings(query string, seen []Sighting, now time.Time) ([]NewsSource, int, error) {
	out := make([]NewsSource, 0, len(seen))
	added := 0
	err := s.db.Transaction(func(tx *gorm.DB) error {
		for _, p := range seen {
			var site NewsSource
			err := tx.Where("domain = ?", p.Domain).First(&site).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				home := p.URL
				if home == "" {
					home = "https://" + p.Domain + "/"
				}
				site = NewsSource{Domain: p.Domain, URL: home, Name: p.Name, Country: p.Country,
					Status: SourceCandidate, Origin: OriginClient, FirstSeen: now}
				added++
			case err != nil:
				return err
			}
			if site.Name == "" {
				site.Name = p.Name
			}
			if site.Country == "" {
				site.Country = p.Country
			}
			hits := make([]SourceHit, 0, len(p.Articles))
			for _, u := range p.Articles {
				if u != "" {
					hits = append(hits, SourceHit{Domain: p.Domain, URL: u, SeenAt: now})
				}
			}
			if len(hits) > 0 {
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&hits).Error; err != nil {
					return err
				}
			}
			var n int64
			if err := tx.Model(&SourceHit{}).Where("domain = ?", p.Domain).Count(&n).Error; err != nil {
				return err
			}
			site.Sent, site.LastSeen = int(n), now
			if query != "" {
				site.Queries = append([]string{query}, slices.DeleteFunc(site.Queries, func(q string) bool { return q == query })...)
				site.Queries = site.Queries[:min(len(site.Queries), maxQueries)]
			}
			if err := tx.Save(&site).Error; err != nil {
				return err
			}
			out = append(out, site)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return out, added, nil
}

// ActivateCandidates makes active the candidates seen in at least
// threshold articles sent; 0 activates none.
func (s *Store) ActivateCandidates(threshold int) ([]NewsSource, error) {
	if threshold <= 0 {
		return nil, nil
	}
	var picked []NewsSource
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("status = ? AND sent >= ?", SourceCandidate, threshold).
			Order("sent DESC, first_seen").Find(&picked).Error; err != nil {
			return err
		}
		for i := range picked {
			picked[i].Status = SourceActive
			if err := tx.Model(&picked[i]).Update("status", SourceActive).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return picked, err
}

// ListNewsSources returns the news sources with the given status, or all
// with "": the most articles sent first.
func (s *Store) ListNewsSources(status string) ([]NewsSource, error) {
	tx := s.db.Order("sent DESC, domain")
	if status != "" {
		tx = tx.Where("status = ?", status)
	}
	var out []NewsSource
	return out, tx.Find(&out).Error
}

// GetNewsSource returns a news source by domain or URL.
func (s *Store) GetNewsSource(domainOrURL string) (*NewsSource, error) {
	d, err := SiteDomain(domainOrURL)
	if err != nil {
		return nil, err
	}
	var site NewsSource
	err = s.db.Where("domain = ?", d).First(&site).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &site, err
}

// AddNewsSource adds a site to crawl, by its home page or any URL on it:
// a new site, or a known one made active.
func (s *Store) AddNewsSource(rawURL, name string, now time.Time) (*NewsSource, error) {
	d, err := SiteDomain(rawURL)
	if err != nil {
		return nil, err
	}
	site, err := s.GetNewsSource(d)
	switch {
	case errors.Is(err, ErrNotFound):
		home := "https://" + d + "/"
		if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Scheme != "" && u.Host != "" {
			home = u.Scheme + "://" + u.Host + "/"
		}
		site = &NewsSource{Domain: d, URL: home, Name: name, Origin: OriginManual, FirstSeen: now, LastSeen: now}
	case err != nil:
		return nil, err
	default:
		if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Scheme != "" && u.Host != "" {
			site.URL = u.Scheme + "://" + u.Host + "/"
		}
	}
	site.Status = SourceActive
	if name != "" {
		site.Name = name
	}
	return site, s.db.Save(site).Error
}

// SetNewsSourceStatus sets a site's status.
func (s *Store) SetNewsSourceStatus(domainOrURL, status string) (*NewsSource, error) {
	if !slices.Contains([]string{SourceCandidate, SourceActive, SourcePaused, SourceRejected}, status) {
		return nil, fmt.Errorf("%w: status %q", ErrInvalidSource, status)
	}
	site, err := s.GetNewsSource(domainOrURL)
	if err != nil {
		return nil, err
	}
	site.Status = status
	return site, s.db.Model(site).Update("status", status).Error
}

// SetNewsSourceSchedule sets a site's own crawl schedule; "" for the shared
// one. The caller checks the schedule.
func (s *Store) SetNewsSourceSchedule(domainOrURL, schedule string) (*NewsSource, error) {
	site, err := s.GetNewsSource(domainOrURL)
	if err != nil {
		return nil, err
	}
	site.Schedule = schedule
	return site, s.db.Model(site).Update("schedule", schedule).Error
}

// DeleteNewsSource forgets a site and its sightings; its articles stay.
func (s *Store) DeleteNewsSource(domainOrURL string) error {
	site, err := s.GetNewsSource(domainOrURL)
	if err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("domain = ?", site.Domain).Delete(&SourceHit{}).Error; err != nil {
			return err
		}
		return tx.Delete(site).Error
	})
}

// MarkSourceCrawled records a crawl of a site and its error, if any.
func (s *Store) MarkSourceCrawled(domain string, at time.Time, crawlErr string) error {
	return s.db.Model(&NewsSource{}).Where("domain = ?", domain).
		Updates(map[string]any{"last_crawl": at, "last_error": crawlErr}).Error
}

// SourceSeed is one site of an imported list.
type SourceSeed struct {
	URL     string // its home page, any URL on it, or its domain
	Name    string
	Country string // ISO 3166-1 alpha-2, if known
}

// ImportNewsSources adds the seeds' sites as candidates, so listed but not
// crawled until approved or until clients send their articles. A site
// already known keeps its status and settings; seeds naming no valid
// domain are counted invalid. It returns how many sites were added.
func (s *Store) ImportNewsSources(seeds []SourceSeed, now time.Time) (added, existing, invalid int, err error) {
	rows := make([]NewsSource, 0, len(seeds))
	seen := map[string]bool{}
	for _, sd := range seeds {
		d, derr := SiteDomain(sd.URL)
		if derr != nil {
			invalid++
			continue
		}
		if seen[d] {
			existing++
			continue
		}
		seen[d] = true
		home := "https://" + d + "/"
		if u, perr := url.Parse(strings.TrimSpace(sd.URL)); perr == nil && u.Scheme != "" && u.Host != "" {
			home = u.Scheme + "://" + u.Host + "/"
		}
		rows = append(rows, NewsSource{Domain: d, URL: home, Name: strings.TrimSpace(sd.Name),
			Country: strings.ToUpper(strings.TrimSpace(sd.Country)), Status: SourceCandidate,
			Origin: OriginImport, FirstSeen: now, LastSeen: now})
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		for i := 0; i < len(rows); i += 500 {
			batch := rows[i:min(i+500, len(rows))]
			res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "domain"}}, DoNothing: true}).Create(&batch)
			if res.Error != nil {
				return res.Error
			}
			added += int(res.RowsAffected)
			existing += len(batch) - int(res.RowsAffected)
		}
		return nil
	})
	return added, existing, invalid, err
}
