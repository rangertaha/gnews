// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// startFrontier runs f's workers until the test ends.
func startFrontier(t *testing.T, f *frontier, workers int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	f.start(ctx, workers, &wg)
	t.Cleanup(func() { cancel(); wg.Wait() })
}

// With one worker, downloads run best first, whichever site they are on.
func TestFrontierPriority(t *testing.T) {
	f := newFrontier(1, nil)
	owner := &crawlTasks{}
	var mu sync.Mutex
	var order []string
	for _, x := range []struct {
		url  string
		prio float64
	}{{"https://a.example/1", 0.1}, {"https://b.example/1", 0.9}, {"https://a.example/2", 0.5}, {"https://c.example/1", 1.4}} {
		f.submit(owner, x.url, x.prio, func() {
			mu.Lock()
			order = append(order, x.url)
			mu.Unlock()
		})
	}
	startFrontier(t, f, 1)
	owner.wg.Wait()
	want := []string{"https://c.example/1", "https://b.example/1", "https://a.example/2", "https://a.example/1"}
	if fmt.Sprint(order) != fmt.Sprint(want) {
		t.Errorf("order %v, want %v", order, want)
	}
}

// No site gets more than perHost downloads at once, and a site with a long
// queue doesn't hold back the others: they run beside it.
func TestFrontierSpreadsAcrossSites(t *testing.T) {
	f := newFrontier(1, nil)
	owner := &crawlTasks{}
	var mu sync.Mutex
	running, most := map[string]int{}, map[string]int{}
	var bDone time.Time
	run := func(site string) func() {
		return func() {
			mu.Lock()
			running[site]++
			most[site] = max(most[site], running[site])
			mu.Unlock()
			time.Sleep(20 * time.Millisecond)
			mu.Lock()
			running[site]--
			if site == "b" {
				bDone = time.Now()
			}
			mu.Unlock()
		}
	}
	for i := range 10 {
		f.submit(owner, fmt.Sprintf("https://a.example/%d", i), 1, run("a")) // a is better, and has 10
	}
	f.submit(owner, "https://b.example/1", 0, run("b"))
	start := time.Now()
	startFrontier(t, f, 4)
	owner.wg.Wait()
	if most["a"] != 1 || most["b"] != 1 {
		t.Errorf("most at once per site: %v, want 1", most)
	}
	// b's one link ran beside a's ten, not after them (~200 ms).
	if took := bDone.Sub(start); took > 120*time.Millisecond {
		t.Errorf("b finished after %v, waiting behind a", took)
	}
}

// Dropping a crawl's tasks removes only its own, and its waiters return.
func TestFrontierDrop(t *testing.T) {
	f := newFrontier(1, nil)
	mine, theirs := &crawlTasks{}, &crawlTasks{}
	ran := 0
	for i := range 3 {
		f.submit(mine, fmt.Sprintf("https://a.example/%d", i), 1, func() { ran++ })
	}
	f.submit(theirs, "https://b.example/1", 1, func() {})
	if n := f.drop(mine); n != 3 {
		t.Errorf("dropped %d, want 3", n)
	}
	mine.wg.Wait() // returns: dropped tasks are done
	if f.queued() != 1 || ran != 0 {
		t.Errorf("queued %d, ran %d", f.queued(), ran)
	}
	startFrontier(t, f, 1)
	theirs.wg.Wait()
}

// Stopping the workers drops what is still queued, so crawls return.
func TestFrontierStopDropsQueued(t *testing.T) {
	f := newFrontier(1, nil)
	owner := &crawlTasks{}
	for i := range 5 {
		f.submit(owner, fmt.Sprintf("https://a.example/%d", i), 1, func() { time.Sleep(10 * time.Millisecond) })
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	f.start(ctx, 1, &wg)
	cancel()
	done := make(chan struct{})
	go func() { owner.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a crawl waiting on the frontier never returned after it stopped")
	}
	wg.Wait()
}

// The sources job crawls sources.at_once sources at the same time.
func TestSourcesCrawledAtOnce(t *testing.T) {
	for _, atOnce := range []int{1, 3} {
		var mu sync.Mutex
		active, most := map[string]int{}, 0
		var urls []string
		for _, ip := range []string{"127.0.0.1", "127.0.0.2", "127.0.0.3"} {
			l, err := net.Listen("tcp", ip+":0")
			if err != nil {
				t.Skipf("no loopback address %s: %v", ip, err)
			}
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				active[ip]++
				n := 0
				for _, c := range active {
					if c > 0 {
						n++
					}
				}
				most = max(most, n)
				mu.Unlock()
				time.Sleep(60 * time.Millisecond)
				mu.Lock()
				active[ip]--
				mu.Unlock()
				_, _ = w.Write([]byte(`<html><body><p>Home</p></body></html>`))
			}))
			srv.Listener = l
			srv.Start()
			t.Cleanup(srv.Close)
			urls = append(urls, srv.URL)
		}
		cfg := testConfig(t, "  []")
		cfg.Sources.AtOnce, cfg.Sources.OnlyHomepage = atOnce, true
		// No probes: the probe loop could fetch a homepage between a
		// source's adding and its marking as probed below, and that
		// fetch counted as a second site at once.
		cfg.Sources.Schedule = Off
		s, st := newTestService(t, cfg)
		for _, u := range urls {
			src, err := st.AddNewsSource(u, "", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			// Already probed: the probe loop's homepage fetches would
			// otherwise count as crawls running together.
			if err := st.RecordProbe(src.Domain, time.Now().Add(-time.Minute), "", 1, time.Time{}); err != nil {
				t.Fatal(err)
			}
		}
		rec := &store.JobRun{}
		s.crawlSources(context.Background(), Job{Name: SourcesJob, sources: true}, rec)
		if atOnce == 1 && most != 1 || atOnce == 3 && most < 2 {
			t.Errorf("at_once %d: up to %d sites fetched at the same time", atOnce, most)
		}
	}
}

// The sources job crawls only the sources that are due, best ranked first,
// and sets each one's next crawl from its ranking.
func TestSourcesQueue(t *testing.T) {
	var urls []string
	for _, ip := range []string{"127.0.0.1", "127.0.0.2", "127.0.0.3"} {
		l, err := net.Listen("tcp", ip+":0")
		if err != nil {
			t.Skipf("no loopback address %s: %v", ip, err)
		}
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html><body><p>Home</p></body></html>`))
		}))
		srv.Listener = l
		srv.Start()
		t.Cleanup(srv.Close)
		urls = append(urls, srv.URL)
	}
	cfg := testConfig(t, "  []")
	cfg.Sources.AtOnce, cfg.Sources.OnlyHomepage = 1, true
	s, st := newTestService(t, cfg)
	now := time.Now()
	s.now = func() time.Time { return now }
	for _, u := range urls {
		if _, err := st.AddNewsSource(u, "", now); err != nil {
			t.Fatal(err)
		}
	}
	job := Job{Name: SourcesJob, sources: true}
	rec := &store.JobRun{}
	s.crawlSources(context.Background(), job, rec)
	all, _ := st.ListNewsSources(store.SourceActive)
	if len(all) != 3 {
		t.Fatalf("sources %+v", all)
	}
	for _, src := range all {
		// Crawled once, nothing saved: due again after max_interval.
		if src.Crawls != 1 || src.NextCrawl == nil || !src.NextCrawl.Equal(now.Add(cfg.Sources.MaxInterval.D())) {
			t.Errorf("after the first run %s: crawls %d, next %v", src.Domain, src.Crawls, src.NextCrawl)
		}
	}
	// Nothing is due: a second run crawls nothing.
	s.crawlSources(context.Background(), job, &store.JobRun{})
	if again, _ := st.ListNewsSources(store.SourceActive); again[0].Crawls != 1 {
		t.Errorf("crawled before due: %+v", again[0])
	}
	// One made due comes up alone.
	d := all[1].Domain
	if _, err := st.SetNewsSourceStatus(d, store.SourceActive); err != nil {
		t.Fatal(err)
	}
	if next, err := st.NextDueSource(now, nil); err != nil || next.Domain != d {
		t.Fatalf("next due %v %v", next, err)
	}
	if _, err := st.NextDueSource(now, []string{d}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("busy source handed out again: %v", err)
	}
}

func TestNextCrawlFollowsScore(t *testing.T) {
	s, _ := newTestService(t, testConfig(t, "  []"))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	wait := func(score float64) time.Duration { return s.nextCrawl(store.NewsSource{Score: score}).Sub(now) }
	if w := wait(0); w != 24*time.Hour {
		t.Errorf("score 0: %v", w)
	}
	if w := wait(5.5); w < 60*time.Minute || w > 65*time.Minute {
		t.Errorf("score 5.5: %v", w)
	}
	if w := wait(100); w != 15*time.Minute {
		t.Errorf("score 100: %v", w)
	}
	if !(wait(0.5) > wait(1) && wait(1) > wait(3)) {
		t.Error("higher score should come round sooner")
	}
}

// Sites imported as active into a running service are crawled at once, not
// at the next scheduled sources run (here a year away).
func TestImportWakesSources(t *testing.T) {
	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case hit <- struct{}{}:
		default:
		}
		_, _ = w.Write([]byte(`<html><body><p>Home</p></body></html>`))
	}))
	t.Cleanup(srv.Close)
	cfg := testConfig(t, "  []\nsources: {schedule: '@yearly', only_homepage: true}")
	s, _ := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	added, _, _, err := s.ImportSources([]store.SourceSeed{{URL: srv.URL}}, true)
	if err != nil || added != 1 {
		t.Fatalf("import: %d %v", added, err)
	}
	select {
	case <-hit:
	case <-time.After(10 * time.Second):
		t.Fatal("the imported site was not crawled")
	}
}

// A download that panics fails alone: the worker goes on to the next one
// and the service is told.
func TestFrontierRecoversPanic(t *testing.T) {
	f := newFrontier(2, nil)
	var mu sync.Mutex
	var panicked []string
	f.onPanic = func(url string, v any) {
		mu.Lock()
		panicked = append(panicked, url)
		mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	f.start(ctx, 1, &wg)
	owner := &crawlTasks{}
	ran := make(chan string, 2)
	f.submit(owner, "https://a.example/1", 2, func() { panic("bad page") })
	f.submit(owner, "https://a.example/2", 1, func() { ran <- "second" })
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker stopped after a panic")
	}
	owner.wg.Wait()
	cancel()
	wg.Wait()
	if len(panicked) != 1 || panicked[0] != "https://a.example/1" {
		t.Errorf("panics told: %v", panicked)
	}
}

// The governor can allow more downloads at once than the workers started
// with: the frontier grows its workers to match, so the limit is reached.
func TestFrontierGrowsWorkers(t *testing.T) {
	f := newFrontier(1, nil)
	var limit atomic.Int32
	limit.Store(2)
	f.limit = func() int { return int(limit.Load()) }
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); wg.Wait() })
	f.start(ctx, 2, &wg)
	release := make(chan struct{})
	var running atomic.Int32
	tasks := &crawlTasks{}
	for i := range 8 {
		f.submit(tasks, fmt.Sprintf("https://site%d.example/", i), 1, func() {
			running.Add(1)
			<-release
		})
	}
	until := func(n int32) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); running.Load() != n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("downloads at once = %d, want %d", running.Load(), n)
			}
		}
	}
	until(2)
	limit.Store(6)
	f.ensure(6)
	f.signal()
	until(6)
	close(release)
	tasks.wg.Wait()
}

// Imported sites are probed: one look at each homepage tells the live
// from the dead and ranks the live ones before any crawl.
func TestImportProbesSites(t *testing.T) {
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><link rel="alternate" type="application/rss+xml" href="/rss"></head><body>
<a href="/2026/12/16/storm-hits-the-coast-overnight">Storm</a>
<a href="/2026/12/15/council-votes-on-the-new-budget-plan">Budget</a></body></html>`))
	}))
	t.Cleanup(live.Close)
	// Nothing listens on 127.0.0.2, a host of its own (a site's domain
	// leaves out the port).
	dead := "http://127.0.0.2:9/"
	cfg := testConfig(t, "  []\nsources: {schedule: '@yearly'}")
	s, st := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.ImportSources([]store.SourceSeed{{URL: live.URL}, {URL: dead}}, true); err != nil {
		t.Fatal(err)
	}
	domain := func(u string) string { d, _ := store.SiteDomain(u); return d }
	deadline := time.Now().Add(10 * time.Second)
	for {
		a, _ := st.GetNewsSource(domain(live.URL))
		b, _ := st.GetNewsSource(domain(dead))
		if a != nil && b != nil && (a.Probed != nil || a.Crawls > 0) && (b.Probed != nil || b.Crawls > 0) {
			if b.LastError == "" {
				t.Errorf("dead site: no error: %+v", b)
			}
			if a.Probed != nil && (a.LastError != "" || a.Score <= 0) {
				t.Errorf("live site probed: %+v", a)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not probed: live %+v\ndead %+v", a, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Picking a download costs about the same at 14,000 sites as at 100: the
// frontier no longer looks at every site with work queued.
func BenchmarkFrontierNext(b *testing.B) {
	for _, sites := range []int{100, 1000, 14000} {
		b.Run(fmt.Sprint(sites), func(b *testing.B) {
			f := newFrontier(2, nil)
			own := &crawlTasks{}
			for i := range sites {
				for k := range 3 {
					f.submit(own, fmt.Sprintf("https://site%d.example/a%d", i, k), float64(k), func() {})
				}
			}
			for b.Loop() {
				t := f.next()
				if t == nil {
					b.Fatal("nothing to run")
				}
				f.mu.Lock()
				h := newspaper.ThrottleHost(t.url)
				if f.running[h]--; f.running[h] <= 0 {
					delete(f.running, h)
				}
				f.active--
				f.mu.Unlock()
				f.submitR(own, t.url, t.prio, t.run) // keep the queue's size
			}
		})
	}
}

// A download that releases its slot lets the next one start, on its site
// and with one worker, while it carries on (parsing, saving).
func TestFrontierRelease(t *testing.T) {
	f := newFrontier(1, nil)
	owner := &crawlTasks{}
	hold := make(chan struct{})
	second := make(chan struct{})
	f.submitR(owner, "https://a.example/1", 2, func(release func()) {
		release()
		release() // twice is harmless
		<-hold
	})
	f.submitR(owner, "https://a.example/2", 1, func(func()) { close(second) })
	startFrontier(t, f, 1)
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("the released slot was not used")
	}
	close(hold)
	owner.wg.Wait()
	if q, a, _, _, _ := f.stats(); q != 0 || a != 0 {
		t.Errorf("queued %d active %d", q, a)
	}
}
