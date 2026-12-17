// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"time"
)

// expireBatch is how many expired articles are removed between pauses, so
// a first sweep over a large database does not hold the store for long.
const expireBatch = 200

// expireLoop removes the articles past articles.ttl every articles.sweep
// until ctx ends, reading both each time (see feedLoop).
func (s *Service) expireLoop(ctx context.Context) {
	for {
		if _, err := s.ExpireArticles(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("cannot remove expired articles", "err", err)
		}
		s.store.Optimize() // keep the planner's statistics current as tables grow
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.conf().Articles.Sweep.D()):
		}
	}
}

// ExpireArticles removes the articles first saved more than articles.ttl
// ago, except those kept by keep_starred and keep_matched, and returns how
// many it removed.
func (s *Service) ExpireArticles(ctx context.Context) (int, error) {
	a := s.conf().Articles
	if a.TTL == DurationOff {
		return 0, nil
	}
	cutoff := s.now().Add(-a.TTL.D())
	removed := 0
	for ctx.Err() == nil {
		ids, err := s.store.ExpiredArticles(cutoff, *a.KeepStarred, *a.KeepMatched, expireBatch)
		if err != nil {
			return removed, err
		}
		for _, id := range ids {
			ok, err := s.store.DeleteArticleByID(id)
			if err != nil {
				return removed, err
			}
			if ok {
				removed++
				s.metrics.expired.Inc()
			}
		}
		if len(ids) < expireBatch {
			break
		}
	}
	if removed > 0 {
		s.log.Info("removed expired articles", "count", removed, "ttl", a.TTL.D().String())
	}
	return removed, ctx.Err()
}
