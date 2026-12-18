// SPDX-License-Identifier: MIT

package service

import (
	"container/heap"
	"context"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	newspaper "github.com/rangertaha/gnews"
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
	hosts   map[string]*hostQueue // sites with downloads queued
	ready   readyHeap
	delayed delayedHeap
	queuedN int            // downloads queued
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
	// run is the download; not called for a dropped task. It may call
	// release once the network part is done: the slot goes to the next
	// download, and the rest (parsing, saving) runs on without one.
	run func(release func())
}

// crawlTasks groups one crawl's tasks, so it can wait for them or drop the
// ones still queued.
type crawlTasks struct {
	wg sync.WaitGroup
}

// hostQueue is one site's queued tasks, best first.
type hostQueue struct {
	host  string
	tasks []*task // a heap: best first
	ri    int     // index in the ready heap, or -1
	di    int     // index in the delayed heap, or -1
	at    time.Time
}

func (q *hostQueue) Len() int { return len(q.tasks) }
func (q *hostQueue) Less(i, j int) bool {
	return better(q.tasks[i], q.tasks[j])
}
func (q *hostQueue) Swap(i, j int) { q.tasks[i], q.tasks[j] = q.tasks[j], q.tasks[i] }
func (q *hostQueue) Push(x any)    { q.tasks = append(q.tasks, x.(*task)) }
func (q *hostQueue) Pop() any {
	old := q.tasks
	t := old[len(old)-1]
	old[len(old)-1] = nil
	q.tasks = old[:len(old)-1]
	return t
}

func better(a, b *task) bool {
	if a.prio != b.prio {
		return a.prio > b.prio
	}
	return a.seq < b.seq
}

// readyHeap holds the sites that may take a request now, best top task
// first; delayedHeap the sites waiting out the throttle's delay, soonest
// free first. A site with perHost downloads running is in neither until
// one ends. Picking a download costs O(log sites), not a look at every
// site with work queued (6.5 ms a pick at 14,000 sites, which held a live
// crawl of 14,344 sites to a few downloads a second).
type readyHeap []*hostQueue

func (h readyHeap) Len() int           { return len(h) }
func (h readyHeap) Less(i, j int) bool { return better(h[i].tasks[0], h[j].tasks[0]) }
func (h readyHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].ri, h[j].ri = i, j
}
func (h *readyHeap) Push(x any) { q := x.(*hostQueue); q.ri = len(*h); *h = append(*h, q) }
func (h *readyHeap) Pop() any {
	old := *h
	q := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	q.ri = -1
	return q
}

type delayedHeap []*hostQueue

func (h delayedHeap) Len() int           { return len(h) }
func (h delayedHeap) Less(i, j int) bool { return h[i].at.Before(h[j].at) }
func (h delayedHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].di, h[j].di = i, j
}
func (h *delayedHeap) Push(x any) { q := x.(*hostQueue); q.di = len(*h); *h = append(*h, q) }
func (h *delayedHeap) Pop() any {
	old := *h
	q := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	q.di = -1
	return q
}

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
	f.submitR(owner, rawURL, prio, func(func()) { run() })
}

// submitR is submit for a download that releases its slot early.
func (f *frontier) submitR(owner *crawlTasks, rawURL string, prio float64, run func(release func())) {
	h := newspaper.ThrottleHost(rawURL)
	f.mu.Lock()
	f.seq++
	q, ok := f.hosts[h]
	if !ok {
		q = &hostQueue{host: h, ri: -1, di: -1}
		f.hosts[h] = q
	}
	owner.wg.Add(1)
	heap.Push(q, &task{prio: prio, seq: f.seq, url: rawURL, owner: owner, run: run})
	f.queuedN++
	switch {
	case q.ri >= 0:
		heap.Fix(&f.ready, q.ri) // its best task may be better now
	case q.di >= 0:
	default:
		f.place(q, time.Now())
	}
	f.mu.Unlock()
	f.signal()
}

// place files a site with work queued and in no heap: ready if it can take
// a request now, delayed until the throttle frees it, or in neither while
// perHost of its downloads run (one ending places it again). f.mu held.
func (f *frontier) place(q *hostQueue, now time.Time) {
	if q.Len() == 0 || q.ri >= 0 || q.di >= 0 || f.running[q.host] >= f.perHost {
		return
	}
	at, ok := f.throttle.FreeAt(q.tasks[0].url)
	if !ok {
		at = now.Add(busyRecheck) // the throttle's own slots are taken
	}
	if at.After(now) {
		q.at = at
		heap.Push(&f.delayed, q)
		return
	}
	heap.Push(&f.ready, q)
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
	now := time.Now()
	for len(f.delayed) > 0 && !f.delayed[0].at.After(now) { // free again
		q := heap.Pop(&f.delayed).(*hostQueue)
		f.place(q, now)
	}
	for len(f.ready) > 0 {
		q := heap.Pop(&f.ready).(*hostQueue)
		if f.running[q.host] >= f.perHost {
			continue // placed again when one of its downloads ends
		}
		// The throttle is shared with fetches outside the frontier: check
		// the site is still free.
		if at, ok := f.throttle.FreeAt(q.tasks[0].url); !ok || at.After(now) {
			f.place(q, now)
			continue
		}
		t := heap.Pop(q).(*task)
		f.queuedN--
		f.running[q.host]++
		f.active++
		switch {
		case q.Len() == 0:
			delete(f.hosts, q.host)
		case f.running[q.host] >= f.perHost:
			// Full: placed again when one of its downloads ends.
		case f.throttle == nil:
			heap.Push(&f.ready, q)
		default:
			// Its next request waits for the throttle's delay after this
			// one, which starts once the download takes its slot.
			q.at = now.Add(busyRecheck)
			heap.Push(&f.delayed, q)
		}
		return t
	}
	if len(f.delayed) > 0 {
		f.arm(f.delayed[0].at)
	}
	return nil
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
		handed := false
		var once sync.Once
		free := func(early bool) {
			once.Do(func() {
				h := newspaper.ThrottleHost(t.url)
				f.mu.Lock()
				if f.running[h]--; f.running[h] <= 0 {
					delete(f.running, h)
				}
				f.active--
				if q := f.hosts[h]; q != nil {
					f.place(q, time.Now()) // a site that was full can take another
				}
				if early && f.ctx != nil {
					// This worker carries the task on: another takes its
					// place in the frontier, and this one ends with it.
					handed = true
					f.wg.Go(func() { f.work(f.ctx) })
				}
				f.mu.Unlock()
				f.signal()
			})
		}
		f.runTask(t, func() { free(true) })
		free(false)
		t.owner.wg.Done()
		f.signal()
		if handed {
			return
		}
	}
}

// runTask runs one download; a panic in it ends that download only.
func (f *frontier) runTask(t *task, release func()) {
	defer func() {
		if v := recover(); v != nil {
			if f.onPanic == nil {
				panic(v)
			}
			f.onPanic(t.url, v)
		}
	}()
	t.run(release)
}

// saturated reports whether downloads are waiting while every slot the
// limit allows is taken.
func (f *frontier) saturated() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.limit != nil && f.queuedN > 0 && f.active >= f.limit()
}

// drop removes owner's queued tasks without running them and returns how
// many there were.
func (f *frontier) drop(owner *crawlTasks) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for h, q := range f.hosts {
		kept := q.tasks[:0]
		for _, t := range q.tasks {
			if t.owner == owner {
				n++
				t.owner.wg.Done()
				continue
			}
			kept = append(kept, t)
		}
		clear(q.tasks[len(kept):])
		q.tasks = kept
		heap.Init(q)
		if q.Len() == 0 {
			delete(f.hosts, h)
		}
	}
	f.queuedN -= n
	if n > 0 {
		f.rebuild()
	}
	return n
}

// rebuild files every site with work queued afresh. f.mu held.
func (f *frontier) rebuild() {
	f.ready, f.delayed = f.ready[:0], f.delayed[:0]
	now := time.Now()
	for _, q := range f.hosts {
		q.ri, q.di = -1, -1
	}
	for _, q := range f.hosts {
		f.place(q, now)
	}
}

func (f *frontier) dropAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for h, q := range f.hosts {
		for _, t := range q.tasks {
			t.owner.wg.Done()
		}
		delete(f.hosts, h)
	}
	f.queuedN = 0
	f.ready, f.delayed = nil, nil
}

func (f *frontier) busy(rawURL string) bool {
	h := newspaper.ThrottleHost(rawURL)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[h] > 0 || f.hosts[h] != nil
}

// busyHosts are the hosts with downloads queued or running.
func (f *frontier) busyHosts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.hosts)+len(f.running))
	for h := range f.hosts {
		out = append(out, h)
	}
	for h, n := range f.running {
		if n > 0 && f.hosts[h] == nil {
			out = append(out, h)
		}
	}
	return out
}

// queued is how many tasks are waiting, for metrics and tests.
func (f *frontier) queued() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queuedN
}

// stats are the frontier's sizes now: downloads queued and running, and
// sites free to take one, waiting out the throttle's delay, or full.
func (f *frontier) stats() (queued, active, ready, delayed, sites int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queuedN, f.active, len(f.ready), len(f.delayed), len(f.hosts)
}

// collectors export stats as gauges, read at each scrape.
func (f *frontier) collectors() []prometheus.Collector {
	gauge := func(name, help string, pick func(q, a, r, d, h int) int) prometheus.Collector {
		return prometheus.NewGaugeFunc(prometheus.GaugeOpts{Namespace: "newspaper", Name: name, Help: help},
			func() float64 { return float64(pick(f.stats())) })
	}
	return []prometheus.Collector{
		gauge("frontier_queued", "Downloads queued in the frontier.", func(q, _, _, _, _ int) int { return q }),
		gauge("frontier_active", "Downloads the frontier is running now.", func(_, a, _, _, _ int) int { return a }),
		gauge("frontier_ready_sites", "Sites with downloads queued that may take one now.", func(_, _, r, _, _ int) int { return r }),
		gauge("frontier_delayed_sites", "Sites with downloads queued waiting out the delay between requests.", func(_, _, _, d, _ int) int { return d }),
		gauge("frontier_sites", "Sites with downloads queued.", func(_, _, _, _, h int) int { return h }),
	}
}

func (f *frontier) setPerHost(n int) {
	f.mu.Lock()
	f.perHost = max(n, 1)
	f.rebuild() // a larger limit may free a site now
	f.mu.Unlock()
	f.signal()
}
