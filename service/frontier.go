// SPDX-License-Identifier: MIT

package service

import (
	"container/heap"
	"context"
	"sync"
	"time"

	"github.com/rangertaha/newspaper"
)

// frontier is the service's one queue of article downloads, shared by every
// running crawl. A fixed pool of workers always takes the most promising
// link (watched first, then the link model's score) from a site that can
// take a request now: fewer than perHost of its downloads running, and the
// throttle's delay since its last request. A busy site never holds a worker
// while another site waits, so many sites are crawled at once and none is
// hit harder than the politeness settings allow.
type frontier struct {
	perHost  int
	limit    func() int              // downloads at once right now (nil: no limit beyond the workers)
	active   int                     // downloads in progress
	throttle *newspaper.HostThrottle // nil: no delay between a host's requests
	// onPanic is told of a download that panicked (recovered: the worker
	// goes on); nil re-panics.
	onPanic func(url string, v any)

	mu      sync.Mutex
	hosts   map[string]*hostQueue
	running map[string]int // downloads in progress per host
	seq     uint64         // submission order, to break ties
	wake    chan struct{}  // a task was queued or finished, or a site is free again

	// Workers wait for wake, never poll: one timer wakes one of them when
	// the soonest throttled site is free again.
	timer   *time.Timer
	timerAt time.Time // when timer fires; zero: not armed

	ctx     context.Context // set by start; workers added later run until it is done
	wg      *sync.WaitGroup
	workers int // started
}

// task is one queued download.
type task struct {
	prio  float64
	seq   uint64
	url   string
	owner *crawlTasks
	run   func() // the download; not called for a dropped task
}

// crawlTasks groups one crawl's tasks, so it can wait for them or drop the
// ones still queued.
type crawlTasks struct {
	wg sync.WaitGroup
}

// hostQueue is one site's queued tasks, best first.
type hostQueue []*task

func (q hostQueue) Len() int { return len(q) }
func (q hostQueue) Less(i, j int) bool {
	if q[i].prio != q[j].prio {
		return q[i].prio > q[j].prio
	}
	return q[i].seq < q[j].seq
}
func (q hostQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *hostQueue) Push(x any)   { *q = append(*q, x.(*task)) }
func (q *hostQueue) Pop() any {
	old := *q
	t := old[len(old)-1]
	old[len(old)-1] = nil
	*q = old[:len(old)-1]
	return t
}

// busyRecheck is how soon a worker looks again when every site with work
// queued has all its requests in flight elsewhere (a crawl's own page
// fetches, which do not wake the frontier when they end).
const busyRecheck = 100 * time.Millisecond

func newFrontier(perHost int, throttle *newspaper.HostThrottle) *frontier {
	return &frontier{
		perHost:  max(perHost, 1),
		throttle: throttle,
		hosts:    map[string]*hostQueue{},
		running:  map[string]int{},
		wake:     make(chan struct{}, 1),
	}
}

// start runs workers until ctx is done; then tasks still queued are dropped.
func (f *frontier) start(ctx context.Context, workers int, wg *sync.WaitGroup) {
	f.mu.Lock()
	f.ctx, f.wg = ctx, wg
	f.mu.Unlock()
	f.ensure(workers)
	wg.Go(func() {
		<-ctx.Done()
		f.dropAll()
	})
}

// ensure starts workers until there are n: as many as the limit allows
// downloads at once, so a limit the governor raises is not held back by
// the workers started with the configured number. Idle workers only wait.
func (f *frontier) ensure(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx == nil {
		return
	}
	for ; f.workers < max(n, 1); f.workers++ {
		f.wg.Go(func() { f.work(f.ctx) })
	}
}

// arm makes the timer wake a worker at `at`, unless it already will
// sooner. f.mu is held.
func (f *frontier) arm(at time.Time) {
	if !f.timerAt.IsZero() && !at.Before(f.timerAt) {
		return
	}
	f.timerAt = at
	d := max(time.Until(at), time.Millisecond)
	if f.timer == nil {
		f.timer = time.AfterFunc(d, func() {
			f.mu.Lock()
			f.timerAt = time.Time{}
			f.mu.Unlock()
			f.signal()
		})
		return
	}
	f.timer.Reset(d)
}

// submit queues a download for owner at priority prio (higher first).
func (f *frontier) submit(owner *crawlTasks, rawURL string, prio float64, run func()) {
	h := newspaper.ThrottleHost(rawURL)
	f.mu.Lock()
	f.seq++
	q, ok := f.hosts[h]
	if !ok {
		q = &hostQueue{}
		f.hosts[h] = q
	}
	owner.wg.Add(1)
	heap.Push(q, &task{prio: prio, seq: f.seq, url: rawURL, owner: owner, run: run})
	f.mu.Unlock()
	f.signal()
}

func (f *frontier) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// next takes the best task from a site that can take a request now, or nil.
func (f *frontier) next() *task {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.limit != nil && f.active >= f.limit() {
		return nil
	}
	var best *hostQueue
	bestHost := ""
	now := time.Now()
	var soonest time.Time // when the first throttled site is free again
	for h, q := range f.hosts {
		if f.running[h] >= f.perHost {
			continue // free when one of ours ends, which wakes a worker
		}
		top := (*q)[0]
		if best != nil {
			b := (*best)[0]
			if top.prio < b.prio || top.prio == b.prio && top.seq > b.seq {
				continue
			}
		}
		at, ok := f.throttle.FreeAt(top.url)
		if !ok {
			at = now.Add(busyRecheck)
		}
		if at.After(now) {
			if soonest.IsZero() || at.Before(soonest) {
				soonest = at
			}
			continue
		}
		best, bestHost = q, h
	}
	if best == nil {
		if !soonest.IsZero() {
			f.arm(soonest)
		}
		return nil
	}
	t := heap.Pop(best).(*task)
	if best.Len() == 0 {
		delete(f.hosts, bestHost)
	}
	f.running[bestHost]++
	f.active++
	return t
}

func (f *frontier) work(ctx context.Context) {
	for ctx.Err() == nil {
		t := f.next()
		if t == nil {
			select {
			case <-ctx.Done():
				return
			case <-f.wake:
			}
			continue
		}
		f.signal() // more may be ready: let another worker look
		f.runTask(t)
		h := newspaper.ThrottleHost(t.url)
		f.mu.Lock()
		if f.running[h]--; f.running[h] <= 0 {
			delete(f.running, h)
		}
		f.active--
		f.mu.Unlock()
		t.owner.wg.Done()
		f.signal()
	}
}

// runTask runs one download; a panic in it ends that download only.
func (f *frontier) runTask(t *task) {
	defer func() {
		if v := recover(); v != nil {
			if f.onPanic == nil {
				panic(v)
			}
			f.onPanic(t.url, v)
		}
	}()
	t.run()
}

// saturated reports whether downloads are waiting while every slot the
// limit allows is taken.
func (f *frontier) saturated() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.limit != nil && len(f.hosts) > 0 && f.active >= f.limit()
}

// drop removes owner's queued tasks without running them and returns how
// many there were.
func (f *frontier) drop(owner *crawlTasks) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for h, q := range f.hosts {
		kept := (*q)[:0]
		for _, t := range *q {
			if t.owner == owner {
				n++
				t.owner.wg.Done()
				continue
			}
			kept = append(kept, t)
		}
		*q = kept
		heap.Init(q)
		if q.Len() == 0 {
			delete(f.hosts, h)
		}
	}
	return n
}

// dropAll removes every queued task, so crawls waiting on them return.
func (f *frontier) dropAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for h, q := range f.hosts {
		for _, t := range *q {
			t.owner.wg.Done()
		}
		delete(f.hosts, h)
	}
}

// busy reports whether rawURL's site has downloads queued or in progress.
func (f *frontier) busy(rawURL string) bool {
	h := newspaper.ThrottleHost(rawURL)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[h] > 0 || f.hosts[h] != nil
}

// queued is how many tasks are waiting, for metrics and tests.
func (f *frontier) queued() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, q := range f.hosts {
		n += q.Len()
	}
	return n
}

// setPerHost changes how many downloads a site may have running at once.
func (f *frontier) setPerHost(n int) {
	f.mu.Lock()
	f.perHost = max(n, 1)
	f.mu.Unlock()
	f.signal() // a larger limit may free a site now
}
