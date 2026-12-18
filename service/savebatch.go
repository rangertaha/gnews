// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"sync"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// maxSaveBatch is how many articles one transaction saves at most.
const maxSaveBatch = 32

// saveBatch groups saves: each waits in the save stage, and whichever
// gets the stage first writes every article queued by then (up to
// maxSaveBatch) in one transaction. With one database connection a save
// spent most of its time waiting for it; a batch waits once.
type saveBatch struct {
	mu sync.Mutex
	q  []*saveReq
}

type saveReq struct {
	a    *newspaper.Article
	rec  *store.Article
	err  error
	done chan struct{}
}

// saveArticle saves a as part of a batch and returns its row.
func (s *Service) saveArticle(ctx context.Context, a *newspaper.Article) (*store.Article, error) {
	req := &saveReq{a: a, done: make(chan struct{})}
	b := &s.saves
	b.mu.Lock()
	b.q = append(b.q, req)
	b.mu.Unlock()
	// Each save runs the stage once and every run takes what is queued,
	// so a save's own run finds it written or writes it.
	err := s.pipe.save.Do(ctx, func() {
		b.mu.Lock()
		batch := b.q
		if len(batch) > maxSaveBatch {
			batch, b.q = batch[:maxSaveBatch:maxSaveBatch], batch[maxSaveBatch:]
		} else {
			b.q = nil
		}
		b.mu.Unlock()
		if len(batch) > 0 {
			s.writeBatch(batch)
		}
	})
	if err != nil { // stopped while waiting: unqueue it, unless a batch has it
		b.mu.Lock()
		for i, r := range b.q {
			if r == req {
				b.q = append(b.q[:i], b.q[i+1:]...)
				b.mu.Unlock()
				return nil, err
			}
		}
		b.mu.Unlock()
	}
	<-req.done
	return req.rec, req.err
}

// writeBatch saves a batch in one transaction, or one by one when that
// fails (two of the same URL, or one bad article) so each gets its own
// result.
func (s *Service) writeBatch(batch []*saveReq) {
	defer func() {
		for _, r := range batch {
			close(r.done)
		}
	}()
	seen := map[string]bool{}
	arts := make([]*newspaper.Article, 0, len(batch))
	for _, r := range batch {
		if seen[r.a.URL] {
			arts = nil
			break
		}
		seen[r.a.URL] = true
		arts = append(arts, r.a)
	}
	if len(arts) > 1 {
		if recs, err := s.store.SaveArticleBatch(arts); err == nil {
			for i, r := range batch {
				r.rec = recs[i]
			}
			s.metrics.saveBatch.Observe(float64(len(batch)))
			return
		}
	}
	for _, r := range batch {
		r.rec, r.err = s.store.SaveArticle(r.a)
	}
	s.metrics.saveBatch.Observe(float64(len(batch)))
}
