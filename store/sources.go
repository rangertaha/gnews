// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"
	"math"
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
	Schedule string `json:"schedule,omitempty"`
	// Reason says why the site was rejected: not news, gone, spam.
	Reason    string     `json:"reason,omitempty"`
	Matches   int        `json:"matches"` // saved articles from it that a watch matched
	LastMatch *time.Time `json:"last_match,omitempty"`
	// The site's ranking, updated after each crawl (see RecordSourceCrawl):
	// running averages of what its crawls brought, each new crawl counting
	// sourceAlpha, and the score they add up to.
	Crawls      int     `json:"crawls"`
	SavedAvg    float64 `json:"saved_avg"`   // articles saved per crawl
	MatchedAvg  float64 `json:"matched_avg"` // watch matches per crawl
	Reliability float64 `json:"reliability"` // share of crawls that worked
	Score       float64 `gorm:"index" json:"score"`
	// NextCrawl is when the shared sources job crawls it next; nil: now.
	NextCrawl *time.Time `gorm:"index" json:"next_crawl,omitempty"`
	// Probed is when its homepage was first looked at, before any crawl
	// (see RecordProbe); nil: never.
	Probed    *time.Time `json:"probed,omitempty"`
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
					Status: SourceCandidate, Origin: OriginClient, FirstSeen: now, Score: unrankedScore}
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
			Order("sent DESC, first").Find(&picked).Error; err != nil {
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
	tx := s.db.Order("score DESC, sent DESC, domain")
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
		site = &NewsSource{Domain: d, URL: home, Name: name, Origin: OriginManual, FirstSeen: now, LastSeen: now, Score: unrankedScore}
	case err != nil:
		return nil, err
	default:
		if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Scheme != "" && u.Host != "" {
			site.URL = u.Scheme + "://" + u.Host + "/"
		}
	}
	if site.Status == SourceRejected {
		return nil, fmt.Errorf("%s: %w", d, ErrRejected)
	}
	site.Status = SourceActive
	if name != "" {
		site.Name = name
	}
	return site, s.db.Save(site).Error
}

// SetNewsSourceStatus sets a site's status. Rejecting goes through
// RejectNewsSource; a rejected site given another status has its reason
// cleared and its feeds checked again.
func (s *Store) SetNewsSourceStatus(domainOrURL, status string) (*NewsSource, error) {
	if !slices.Contains([]string{SourceCandidate, SourceActive, SourcePaused, SourceRejected}, status) {
		return nil, fmt.Errorf("%w: status %q", ErrInvalidSource, status)
	}
	if status == SourceRejected {
		site, _, err := s.RejectNewsSource(domainOrURL, "", false, time.Now())
		return site, err
	}
	site, err := s.GetNewsSource(domainOrURL)
	if err != nil {
		return nil, err
	}
	was := site.Status
	site.Status, site.Reason = status, ""
	s.forgetRejected()
	return site, s.db.Transaction(func(tx *gorm.DB) error {
		// A site made active is due at once.
		if err := tx.Model(site).Updates(map[string]any{"status": status, "due": nil, "reason": ""}).Error; err != nil {
			return err
		}
		if was != SourceRejected {
			return nil
		}
		return tx.Model(&Feed{}).Where("status = ?", FeedRejected).Where(onSite(site.Domain)).
			Updates(map[string]any{"status": FeedActive, "due": time.Now()}).Error
	})
}

// ErrRejected is returned for a site that was rejected: approve it first.
var ErrRejected = errors.New("site rejected (approve it first)")

// RejectNewsSource marks a site not valid: kept, with its reason, so
// nothing adds it again (imports, articles clients send, feeds found)
// until it is approved. It is no longer crawled, its feeds are no longer
// checked, and with purge its saved articles are deleted. An unknown site
// is added rejected. It returns the site and the articles deleted.
func (s *Store) RejectNewsSource(domainOrURL, reason string, purge bool, now time.Time) (*NewsSource, int, error) {
	d, err := SiteDomain(domainOrURL)
	if err != nil {
		return nil, 0, err
	}
	site, err := s.GetNewsSource(d)
	switch {
	case errors.Is(err, ErrNotFound):
		site = &NewsSource{Domain: d, URL: "https://" + d + "/", Origin: OriginManual, FirstSeen: now, LastSeen: now, Score: unrankedScore}
	case err != nil:
		return nil, 0, err
	}
	site.Status, site.Reason, site.NextCrawl = SourceRejected, strings.TrimSpace(reason), nil
	s.forgetRejected()
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(site).Error; err != nil {
			return err
		}
		return tx.Model(&Feed{}).Where("status IN ?", []string{FeedActive, FeedPaused}).Where(onSite(d)).
			Update("status", FeedRejected).Error
	})
	if err != nil || !purge {
		return site, 0, err
	}
	var ids []uint
	if err := s.db.Model(&Article{}).Where(onSiteColumn("site", d)).Pluck("id", &ids).Error; err != nil {
		return site, 0, err
	}
	n := 0
	for _, id := range ids {
		ok, err := s.DeleteArticleByID(id)
		if err != nil {
			return site, n, err
		}
		if ok {
			n++
		}
	}
	return site, n, nil
}

// onSite matches the rows of a domain column on site d or its subdomains.
func onSite(d string) clause.Expr { return onSiteColumn("domain", d) }

func onSiteColumn(col, d string) clause.Expr {
	return gorm.Expr("("+col+" = ? OR "+col+" LIKE ?)", d, "%."+d)
}

// Rejected reports whether a host is a rejected site or on one. The list
// is cached until a status changes.
func (s *Store) Rejected(host string) bool {
	set := s.rejectedSet()
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	for h := host; h != ""; {
		if set[h] {
			return true
		}
		i := strings.IndexByte(h, '.')
		if i < 0 {
			break
		}
		h = h[i+1:]
	}
	return false
}

func (s *Store) rejectedSet() map[string]bool {
	s.rejMu.Lock()
	defer s.rejMu.Unlock()
	if s.rejected == nil {
		var ds []string
		if err := s.db.Model(&NewsSource{}).Where("status = ?", SourceRejected).Pluck("domain", &ds).Error; err != nil {
			return map[string]bool{}
		}
		s.rejected = make(map[string]bool, len(ds))
		for _, d := range ds {
			s.rejected[d] = true
		}
	}
	return s.rejected
}

func (s *Store) forgetRejected() {
	s.rejMu.Lock()
	s.rejected = nil
	s.rejMu.Unlock()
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
	defer s.forgetRejected()
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("domain = ?", site.Domain).Delete(&SourceHit{}).Error; err != nil {
			return err
		}
		return tx.Delete(site).Error
	})
}

// MarkSourceCrawled records a crawl of a site and its error, if any.
func (s *Store) MarkSourceCrawled(domain string, at time.Time, crawlErr string) error {
	return s.RecordSourceCrawl(domain, at, crawlErr, 0, 0, nil)
}

// NextDueSource returns the best ranked active site on the shared sources
// schedule whose next crawl is due at now, leaving out the domains in
// skip (those being crawled); ErrNotFound if none is due. The sites table
// is the queue: due ones only, highest score first, longest due first.
func (s *Store) NextDueSource(now time.Time, skip []string) (*NewsSource, error) {
	tx := s.read().Where("status = ? AND schedule = '' AND (due IS NULL OR due <= ?)", SourceActive, now)
	if len(skip) > 0 {
		tx = tx.Where("domain NOT IN ?", skip)
	}
	var src NewsSource
	err := tx.Order("score DESC").Order("due IS NOT NULL").Order("due").Order("domain").First(&src).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &src, err
}

// sourceAlpha is how much one crawl counts in a site's running averages:
// recent crawls weigh most, so a site that changes is re-ranked within a
// few crawls.
const sourceAlpha = 0.3

// unrankedScore is the score of a site never crawled: about that of a site
// saving two articles a crawl, so new sites get their turn.
const unrankedScore = 0.5

// RecordSourceCrawl records a crawl of a site (its error, if any, and the
// articles it saved and watches matched) and re-ranks the site. next, if
// not nil, sets when it is crawled next from its updated ranking.
func (s *Store) RecordSourceCrawl(domain string, at time.Time, crawlErr string, saved, matched int, next func(NewsSource) time.Time) error {
	return s.write(func(tx *gorm.DB) error { return recordSourceCrawl(tx, domain, at, crawlErr, saved, matched, next) })
}

func recordSourceCrawl(tx *gorm.DB, domain string, at time.Time, crawlErr string, saved, matched int, next func(NewsSource) time.Time) error {
	var src NewsSource
	if err := tx.Where("domain = ?", domain).First(&src).Error; err != nil {
		return err
	}
	ok := 0.0
	if crawlErr == "" {
		ok = 1
	}
	if src.Crawls == 0 {
		src.SavedAvg, src.MatchedAvg, src.Reliability = float64(saved), float64(matched), ok
	} else {
		src.SavedAvg += sourceAlpha * (float64(saved) - src.SavedAvg)
		src.MatchedAvg += sourceAlpha * (float64(matched) - src.MatchedAvg)
		src.Reliability += sourceAlpha * (ok - src.Reliability)
	}
	src.Crawls++
	src.Score = SourceScore(src)
	set := map[string]any{
		"crawled": at, "error": crawlErr, "crawls": src.Crawls, "yield": src.SavedAvg,
		"relevance": src.MatchedAvg, "reliability": src.Reliability, "score": src.Score,
	}
	if next != nil {
		set["due"] = next(src)
	}
	return tx.Model(&NewsSource{}).Where("id = ?", src.ID).Updates(set).Error
}

// SourceScore ranks a site: how many watch matches and saved articles its
// crawls bring, matches counting four times as much, scaled by how often
// its crawls work, plus a little for each article clients sent from it.
// A site never crawled scores unrankedScore plus that.
func SourceScore(src NewsSource) float64 {
	sent := 0.1 * math.Log1p(float64(max(src.Sent, 0)))
	if src.Crawls == 0 {
		return unrankedScore + sent
	}
	return src.Reliability*(src.MatchedAvg+0.25*src.SavedAvg) + sent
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
func (s *Store) ImportNewsSources(seeds []SourceSeed, now time.Time, approve bool) (added, existing, invalid int, err error) {
	status := SourceCandidate
	if approve {
		status = SourceActive
	}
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
			Country: strings.ToUpper(strings.TrimSpace(sd.Country)), Status: status, Score: unrankedScore,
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
			if approve {
				// Candidates already known are approved too.
				domains := make([]string, len(batch))
				for j, r := range batch {
					domains[j] = r.Domain
				}
				if err := tx.Model(&NewsSource{}).Where("domain IN ? AND status = ?", domains, SourceCandidate).
					Update("status", SourceActive).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	return added, existing, invalid, err
}

// NextUnprobed lists up to n active sites on the shared schedule that were
// never crawled nor probed, in the order they were added.
func (s *Store) NextUnprobed(n int, skip ...string) ([]NewsSource, error) {
	var out []NewsSource
	// Through the index of the sites still to probe: a few hundred, where
	// the status index walks every site (8 ms against 0.3 ms at 14,344).
	q := s.read().Table("sites INDEXED BY idx_sites_unprobed").
		Where("status = ? AND schedule = '' AND crawls = 0 AND probed IS NULL", SourceActive)
	if len(skip) > 0 {
		q = q.Where("domain NOT IN ?", skip)
	}
	err := q.Order("id").Limit(max(n, 1)).Find(&out).Error
	return out, err
}

// RecordProbe records one look at a site's homepage, unless a crawl of it
// was recorded first. A site that answered (probeErr empty) is ranked by
// prior and due now; one that did not keeps the error, ranks last and is
// due at retry.
func (s *Store) RecordProbe(domain string, at time.Time, probeErr string, prior float64, retry time.Time) error {
	set := map[string]any{"probed": at, "error": probeErr, "score": prior, "due": at}
	if probeErr != "" {
		set["score"], set["due"] = 0.0, retry
	}
	return s.write(func(tx *gorm.DB) error {
		return tx.Model(&NewsSource{}).Where("domain = ? AND crawls = 0", domain).Updates(set).Error
	})
}
