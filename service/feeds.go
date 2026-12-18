// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// firstInterval is a new feed's interval until its items show how often
// it publishes.
const firstInterval = 10 * time.Minute

// maxSeen caps the item links kept per feed to tell new items from old.
const maxSeen = 500

// feedLoop checks the due feeds every feeds.check until ctx ends. It reads
// the setting each time, so a change from UpdateConfig (off included)
// takes effect at the next check.
func (s *Service) feedLoop(ctx context.Context) {
	for {
		every := s.conf().Feeds.Check
		if every == DurationOff {
			every = Duration(idleCheck)
		} else if _, err := s.CheckFeeds(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("feed check failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every.D()):
		}
	}
}

// idleCheck is how often a loop that is turned off looks whether it was
// turned back on.
const idleCheck = time.Minute

// saveFoundFeeds saves the feeds and news sitemaps a crawl of domain
// found; new ones are checked on their own schedule from the next round.
func (s *Service) saveFoundFeeds(domain string, src *newspaper.Source) {
	if s.conf().Feeds.Check == DurationOff {
		return
	}
	now := s.now()
	n, err := s.store.SaveFeeds(domain, src.Feeds, "", "crawl", now)
	if err == nil {
		var m int
		m, err = s.store.SaveFeeds(domain, src.NewsSitemaps, "sitemap", "crawl", now)
		n += m
	}
	if err != nil {
		s.log.Error("cannot save feeds", "site", domain, "err", err)
		return
	}
	if n > 0 {
		s.log.Info("found feeds", "site", domain, "new", n)
		s.metrics.feedsFound.Add(float64(n))
	}
}

// FeedCheck is the outcome of one round of feed checks.
type FeedCheck struct {
	Checked int // feeds fetched
	New     int // items not seen before, within MaxAge
	Run     *store.JobRun
}

// CheckFeeds fetches the feeds that are due, sets when each is next due,
// and saves the new articles they list as one run of the feeds job.
func (s *Service) CheckFeeds(ctx context.Context) (*FeedCheck, error) {
	s.feedMu.Lock() // after a round still running
	defer s.feedMu.Unlock()
	now := s.now()
	due, err := s.store.DueFeeds(now, s.conf().Feeds.Batch)
	if err != nil || len(due) == 0 {
		return &FeedCheck{}, err
	}
	cfg := s.base.Clone()
	cfg.RequestTimeout = s.conf().Politeness.Timeout.D()
	var (
		mu      sync.Mutex
		links   []string // new items
		backlog []string // items seen before, maybe never read
		seen    = map[string]bool{}
	)
	// Feed checks at once follow the load governor, like downloads.
	slots := s.load.gateFor(func() int { return s.load.scaleNet(s.conf().Politeness.Concurrency) })
	var wg sync.WaitGroup
	for i := range due {
		f := &due[i]
		if !slots.enter(ctx) {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer slots.leave()
			defer func() {
				if v := recover(); v != nil {
					s.panicked("feed", f.URL, v)
				}
			}()
			res, ferr := newspaper.FetchFeed(ctx, f.URL, f.ETag, f.LastModified, cfg)
			fresh := s.recordFeedCheck(f, res, ferr, s.now())
			current := inWindow(res, ferr, s.now().Add(-s.conf().Feeds.MaxAge.D()))
			if ferr == nil {
				s.metrics.engine.feedNew.Observe(float64(len(fresh)))
			}
			if err := s.store.SaveFeedCheck(f); err != nil {
				s.log.Error("cannot save feed check", "feed", f.URL, "err", err)
			}
			s.metrics.feedChecks.WithLabelValues(feedOutcome(res, ferr)).Inc()
			mu.Lock()
			defer mu.Unlock()
			for _, l := range fresh {
				if !seen[l] {
					seen[l] = true
					links = append(links, l)
				}
			}
			for _, l := range current {
				if !seen[l] {
					seen[l] = true
					backlog = append(backlog, l)
				}
			}
		}()
	}
	wg.Wait()
	out := &FeedCheck{Checked: len(due), New: len(links)}
	// Items of the feeds' current lists that earlier rounds left unread (a
	// round's limit, a run stopped early) are offered again until they are
	// saved, given up on, or leave the feed.
	if more, err := s.unread(backlog); err != nil {
		s.log.Error("cannot read the feed backlog", "err", err)
	} else {
		links = append(links, more...)
	}
	if len(links) == 0 || ctx.Err() != nil {
		return out, ctx.Err()
	}
	j := Job{Name: FeedsJob, urls: links, JobOptions: JobOptions{Limit: s.conf().Feeds.Limit}}
	s.conf().jobDefaults(&j)
	out.Run = s.run(ctx, j, "feeds")
	return out, nil
}

// inWindow returns the links of a fetched feed's items that are not dated
// before cut: what the feed lists now. A not-modified answer lists nothing.
func inWindow(res *newspaper.FeedResult, err error, cut time.Time) []string {
	if err != nil || res == nil || res.NotModified {
		return nil
	}
	var out []string
	for _, it := range res.Items {
		if it.Published.IsZero() || !it.Published.Before(cut) {
			out = append(out, it.Link)
		}
	}
	return out
}

// unread returns the links neither saved nor failed for good, and not
// waiting for a retry.
func (s *Service) unread(links []string) ([]string, error) {
	if len(links) == 0 {
		return nil, nil
	}
	known, err := s.store.KnownURLs(links)
	if err != nil {
		return nil, err
	}
	failures, err := s.store.Failures(links)
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []string
	for _, l := range links {
		if known[l] {
			continue
		}
		if f, ok := failures[l]; ok && (f.GaveUp || f.NextAttempt.After(now)) {
			continue
		}
		out = append(out, l)
	}
	return out, nil
}

// feedOutcome names a check's outcome for the feed_checks_total metric.
func feedOutcome(res *newspaper.FeedResult, err error) string {
	switch {
	case err == nil && res.NotModified:
		return "not_modified"
	case err == nil:
		return "ok"
	case errors.Is(err, newspaper.ErrNotFeed):
		return "not_feed"
	case res != nil && res.Status >= 400:
		return fmt.Sprintf("http_%d", res.Status)
	}
	return "error"
}

// recordFeedCheck updates f with one check's outcome and its next due
// time, and returns the links of its new items: those not in the last
// check and not dated more than Feeds.MaxAge ago.
func (s *Service) recordFeedCheck(f *store.Feed, res *newspaper.FeedResult, err error, now time.Time) []string {
	fc := s.conf().Feeds
	f.LastCheck = &now
	f.Checks++
	if f.Interval <= 0 {
		f.Interval = firstInterval
	}
	if err != nil {
		f.Failures++
		f.LastError = err.Error()
		if f.FailingSince == nil {
			f.FailingSince = &now
		}
		// A feed whose site is down is kept until Retry.GiveUpAfter has
		// passed; one that answers with an error gives up after GiveUpAfter
		// errors in a row.
		outage := outageError(err) || res != nil && (res.Status >= 500 || res.Status == 429 || res.Status == 408)
		if errors.Is(err, newspaper.ErrNotFeed) && f.Checks == 1 ||
			f.Failures >= fc.GiveUpAfter && (!outage || s.outageOver(*f.FailingSince, now)) {
			f.Status = store.FeedFailed
		}
		// Back off: double the wait per error in a row, within the bounds.
		wait := fc.MinInterval.D() << min(f.Failures, 10)
		f.NextCheck = now.Add(min(wait, max(fc.MaxInterval.D(), 24*time.Hour)))
		s.scheduleOwn(f, now)
		return nil
	}
	f.Failures, f.LastError, f.FailingSince = 0, "", nil
	if res.Title != "" {
		f.Title = res.Title
	}
	if res.Kind != "" {
		f.Kind = res.Kind
	}
	f.ETag, f.LastModified = res.ETag, res.LastModified
	var fresh []string
	if !res.NotModified {
		old := map[string]bool{}
		for _, l := range f.Seen {
			old[l] = true
		}
		cut := now.Add(-fc.MaxAge.D())
		cur := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			cur = append(cur, it.Link)
			if old[it.Link] || (!it.Published.IsZero() && it.Published.Before(cut)) {
				continue
			}
			fresh = append(fresh, it.Link)
		}
		f.Seen = cur[:min(len(cur), maxSeen)]
		if len(fresh) > 0 {
			f.Items += len(fresh)
			f.LastNew = &now
		}
	}
	f.Interval = adaptInterval(f.Interval, res, len(fresh), fc.MinInterval.D(), fc.MaxInterval.D())
	f.NextCheck = now.Add(f.Interval)
	s.scheduleOwn(f, now)
	return fresh
}

// scheduleOwn sets the next check of a feed with its own schedule.
func (s *Service) scheduleOwn(f *store.Feed, now time.Time) {
	if f.Schedule == "" {
		return
	}
	if sch, err := cronParser.Parse(f.Schedule); err == nil {
		if next := sch.Next(now); next.After(f.NextCheck) || f.Failures == 0 {
			f.NextCheck = next
		}
	}
}

// adaptInterval is the wait before a feed's next check: about half the
// gap between the items it publishes, from their dates when it has them,
// else shorter after new items and longer after none; within [lo, hi].
func adaptInterval(cur time.Duration, res *newspaper.FeedResult, fresh int, lo, hi time.Duration) time.Duration {
	var next time.Duration
	if gap, ok := publishGap(res); ok {
		next = gap / 2
	} else if fresh > 0 {
		next = cur / 2
	} else {
		next = cur * 3 / 2
	}
	return min(max(next, lo), hi)
}

// publishGap is the median gap between a feed's dated items, newest
// first; ok is false with fewer than three dated items.
func publishGap(res *newspaper.FeedResult) (time.Duration, bool) {
	if res == nil || res.NotModified {
		return 0, false
	}
	var ts []time.Time
	for _, it := range res.Items {
		if !it.Published.IsZero() {
			ts = append(ts, it.Published)
		}
	}
	if len(ts) < 3 {
		return 0, false
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].After(ts[j]) })
	ts = ts[:min(len(ts), 20)]
	gaps := make([]time.Duration, 0, len(ts)-1)
	for i := 1; i < len(ts); i++ {
		gaps = append(gaps, ts[i-1].Sub(ts[i]))
	}
	slices.Sort(gaps)
	return gaps[len(gaps)/2], true
}

// AddFeed adds a feed to check, on its own schedule or ("") the adaptive
// one, after checking it is one.
func (s *Service) AddFeed(ctx context.Context, rawURL, schedule string) (*store.Feed, error) {
	if err := checkSchedule(schedule); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(rawURL, "http") {
		return nil, fmt.Errorf("%w: %q is not an http(s) URL", ErrInvalidRequest, rawURL)
	}
	cfg := s.base.Clone()
	cfg.RequestTimeout = s.conf().Politeness.Timeout.D()
	if _, err := newspaper.FetchFeed(ctx, rawURL, "", "", cfg); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}
	return s.store.AddFeed(rawURL, schedule, s.now())
}

// UpdateFeed changes a feed's status (active or paused) and schedule; nil
// leaves either as it is.
func (s *Service) UpdateFeed(urlOrID string, status, schedule *string) (*store.Feed, error) {
	if status == nil && schedule == nil {
		return nil, fmt.Errorf("%w: give a status or a schedule", ErrInvalidRequest)
	}
	if schedule != nil {
		if err := checkSchedule(*schedule); err != nil {
			return nil, err
		}
	}
	if status != nil && *status != store.FeedActive && *status != store.FeedPaused {
		return nil, fmt.Errorf("%w: status %q: active or paused", ErrInvalidRequest, *status)
	}
	return s.store.UpdateFeed(urlOrID, status, schedule, s.now())
}
