// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"sync"
	"time"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/store"
)

// Probes: before the sources job crawls a site it never saw, the service
// looks at its homepage once. One request tells a live site from a dead
// one; a crawl takes about twenty. Sites are different hosts, so probes go
// out side by side, as many as the governor allows downloads, and a list of
// thousands is sorted out in minutes instead of hours. A live site is
// ranked by what its homepage promises (see probePrior), so the crawls go
// to the best sites first; a dead one waits before it is tried again.

// probeIdle is how long the probe loop waits when no site needs a look.
const probeIdle = 30 * time.Second

// probeLoop probes the sites never crawled nor probed until ctx is done,
// keeping half the downloads the network share allows in flight. Probes
// run beside the frontier, not in it: the frontier's downloads are held
// back while articles wait to be saved, and a probe saves none (in the
// frontier, at that limit, Go probed 430 of 14,344 sites in 18 minutes).
// The shared throttle still paces each site. Each finished probe makes
// room for the next at once, so a site that never answers holds up only
// its own slot.
func (s *Service) probeLoop(ctx context.Context) {
	var mu sync.Mutex
	inflight := map[string]bool{} // domains being probed
	done := make(chan struct{}, 1)
	tasks := &crawlTasks{}
	for ctx.Err() == nil {
		c := s.conf()
		// Half the downloads the network share allows, outside the
		// frontier's limit: a probe makes no article for the stages after
		// it, so their backlog, which holds crawls back, does not hold
		// probes back too.
		want := max(s.load.scaleNet(c.Politeness.Workers)/2, 8)
		mu.Lock()
		n := len(inflight)
		mu.Unlock()
		submitted, listed := 0, 0
		if n < want && c.Sources.Schedule != "off" {
			// Past the sites in flight and those the frontier is fetching:
			// asked only for the first ones, a busy crawl queue (downloads
			// held back while articles wait to be parsed) kept the head of
			// the list busy, and probing stalled at a few sites a minute.
			skip := s.frontier.busyHosts()
			mu.Lock()
			for d := range inflight {
				skip = append(skip, d)
			}
			mu.Unlock()
			sites, err := s.store.NextUnprobed(want, skip...)
			if err != nil {
				s.log.Error("cannot list sites to probe", "err", err)
			}
			listed = len(sites)
			var cfg *newspaper.Config
			if len(sites) > 0 {
				cfg = s.base.Clone() // read only with sites to probe
			}
			for _, site := range sites {
				mu.Lock()
				skip := inflight[site.Domain] || n+submitted >= want
				if !skip && !s.frontier.busy(site.URL) { // a site being fetched already tells
					inflight[site.Domain] = true
					submitted++
				} else {
					skip = true
				}
				mu.Unlock()
				if skip {
					continue
				}
				tasks.wg.Add(1)
				s.wg.Go(func() {
					defer tasks.wg.Done()
					defer func() {
						mu.Lock()
						delete(inflight, site.Domain)
						mu.Unlock()
						select {
						case done <- struct{}{}:
						default:
						}
					}()
					_ = s.guarded("probe", site.Domain, func() error { s.probe(site, cfg); return nil })
				})
			}
		}
		if n+submitted >= want || submitted > 0 {
			select { // full, or the list taken: wait for room
			case <-ctx.Done():
				return
			case <-done:
			case <-time.After(time.Second):
			}
			continue
		}
		wait := probeIdle // nothing left to probe
		if n > 0 || listed > 0 {
			wait = time.Second // only sites being fetched or probed are left
		}
		select {
		case <-ctx.Done():
			return
		case <-done:
		case <-time.After(wait):
		case <-s.probeWake:
		}
	}
}

// probe looks at one site's homepage and records what it found.
func (s *Service) probe(site store.NewsSource, cfg *newspaper.Config) {
	p, err := newspaper.ProbeSite(site.URL, cfg)
	now := s.now()
	if err != nil {
		s.metrics.probes.WithLabelValues("dead").Inc()
		retry := s.conf().Sources.MaxInterval.D() / 4
		if c := cause(err); c == "timeout" || transient(err) && c != "network" {
			retry = s.conf().Sources.MinInterval.D() // slow or overloaded: soon
		}
		if err := s.store.RecordProbe(site.Domain, now, err.Error(), 0, now.Add(retry)); err != nil {
			s.log.Error("cannot record probe", "site", site.Domain, "err", err)
		}
		return
	}
	s.metrics.probes.WithLabelValues("live").Inc()
	if len(p.Feeds) > 0 && s.conf().Feeds.Check != DurationOff {
		if _, err := s.store.SaveFeeds(site.Domain, p.Feeds, "", "probe", now); err != nil {
			s.log.Error("cannot save feeds", "site", site.Domain, "err", err)
		}
	}
	if err := s.store.RecordProbe(site.Domain, now, "", s.probePrior(p), now); err != nil {
		s.log.Error("cannot record probe", "site", site.Domain, "err", err)
	}
}

// probePrior ranks a live site from its homepage, on the scale of a crawled
// site's score (see store.SourceScore): the articles a crawl is expected to
// save, the link model's chance for each article link, summed and capped at
// the crawl's limit, a saved article counting a quarter.
func (s *Service) probePrior(p *newspaper.SiteProbe) float64 {
	now := s.now()
	expected := 0.0
	for _, u := range p.Articles {
		expected += s.links.Score(learn.LinkFeatures(u, time.Time{}, now))
	}
	return 0.25 * min(expected, float64(s.conf().Sources.Limit))
}
