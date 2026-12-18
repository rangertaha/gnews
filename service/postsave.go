// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"sync"
)

// postKey holds a crawl's WaitGroup for the writes it hands to postSave.
type postKey struct{}

// maxPostPending is how many saved articles may wait for their story;
// past it a download writes its own, which slows the crawl to the pace
// the database keeps.
const maxPostPending = 4096

// postState counts the writes that follow a save, which run on the story
// stage off the download path: they share one database connection and a lock, and a
// download holding its slot while it waited for them kept most slots idle.
type postState struct {
	pending sync.Mutex
	n       int
}

// postSave runs fn in the background when ctx comes from a crawl, and
// at once otherwise or when too many are waiting.
func (s *Service) postSave(ctx context.Context, fn func()) {
	wg, _ := ctx.Value(postKey{}).(*sync.WaitGroup)
	p := &s.post
	p.pending.Lock()
	async := wg != nil && p.n < maxPostPending
	if async {
		p.n++
	}
	p.pending.Unlock()
	if !async {
		fn()
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		// Waiting ones are dropped when the service stops: a queue of
		// story updates otherwise ran on for minutes after Stop, past the
		// database's close.
		_ = s.pipe.story.Do(s.runCtx, fn)
		p.pending.Lock()
		p.n--
		p.pending.Unlock()
	}()
}
