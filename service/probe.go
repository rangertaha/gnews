// SPDX-License-Identifier: MIT

package service

import (
	"context"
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

// probePrio is a probe's priority among downloads, in the frontier's units
// (an article link's chance of being wanted, plus bonuses): about what one
// look at an unknown site is worth, the two articles unrankedScore stands
// for from a site that answers seven times in ten.
const probePrio = 1.4

// probeIdle is how long the probe loop waits when no site needs a look.
const probeIdle = 30 * time.Second

// probeLoop probes the sites never crawled nor probed, a batch at a time,
// until ctx is done.
func (s *Service) probeLoop(ctx context.Context) {
	for ctx.Err() == nil {
		c := s.conf()
		var sites []store.NewsSource
		if c.Sources.Schedule != "off" {
			var err error
			sites, err = s.store.NextUnprobed(max(2*s.load.scale(c.Politeness.Workers), 8))
			if err != nil {
				s.log.Error("cannot list sites to probe", "err", err)
			}
		}
		if len(sites) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(probeIdle):
			case <-s.probeWake:
			}
			continue
		}
		cfg := s.base.Clone()
		tasks := &crawlTasks{}
		submitted := 0
		for _, site := range sites {
			if s.frontier.busy(site.URL) {
				continue // already being fetched: that tells, and a probe would only delay it
			}
			submitted++
			s.frontier.submit(tasks, site.URL, probePrio, func() {
				_ = s.guarded("probe", site.Domain, func() error { s.probe(site, cfg); return nil })
			})
		}
		tasks.wg.Wait()
		if submitted == 0 { // every site listed is being fetched: let those finish
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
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
