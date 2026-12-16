// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"sync/atomic"
	"time"
)

// priorityGate shares the service's bandwidth across concurrent crawls:
// links whose words match a watch go first, on whatever site they are. It
// counts such links not yet fetched; a worker about to fetch any other link
// waits, up to maxWait, while that count is above zero. Other links slow
// down rather than stop, so no site starves.
type priorityGate struct {
	hot     atomic.Int64
	maxWait time.Duration
	tick    time.Duration
}

func newPriorityGate() *priorityGate {
	return &priorityGate{maxWait: 2 * time.Second, tick: 50 * time.Millisecond}
}

// add counts n more watched links waiting (n < 0: n fewer).
func (g *priorityGate) add(n int) { g.hot.Add(int64(n)) }

// wait holds an unwatched link's fetch while watched ones are waiting
// anywhere, for at most maxWait.
func (g *priorityGate) wait(ctx context.Context) {
	if g == nil || g.hot.Load() <= 0 {
		return
	}
	deadline := time.Now().Add(g.maxWait)
	t := time.NewTicker(g.tick)
	defer t.Stop()
	for g.hot.Load() > 0 && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
