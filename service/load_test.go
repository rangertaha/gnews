// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
)

const gib = 1 << 30

// steps takes n readings and returns scale(n0) after them.
func steps(g *governor, c LoadLimits, busy bool, n, n0 int) int {
	for range n {
		g.step(c, busy)
	}
	return g.scale(n0)
}

func TestGovernor(t *testing.T) {
	// 4 cores, max_load_per_core 1.5: the CPU target is 4.5 tasks running.
	cur := sysLoad{avail: 8 * gib, total: 16 * gib, load1: 1, running: 2, cores: 4}
	g := newGovernor(func() (sysLoad, bool) { return cur, true })
	c := LoadLimits{MaxLoadPerCore: 1.5, MaxScale: 4} // floor: 1.6 GiB
	if got := steps(g, c, false, 5, 32); got != 32 {
		t.Fatalf("healthy, nothing waiting: scale(32) = %d", got)
	}
	cur.avail = 2 * gib // under twice the floor, and not for its own use: yields
	if got := steps(g, c, false, 30, 32); got >= 16 {
		t.Errorf("short of memory: scale(32) = %d, want under 16", got)
	}
	cur.avail = gib / 2 // under half the floor: pause
	if !g.step(c, false) {
		t.Error("critically low memory did not pause")
	}
	if got := g.scale(32); got != 0 {
		t.Errorf("paused: scale(32) = %d", got)
	}
	cur.avail = 1 * gib // still under the floor: stays paused
	if got := steps(g, c, false, 1, 32); got != 0 {
		t.Errorf("under the floor after a pause: scale(32) = %d", got)
	}
	cur.avail = 8 * gib
	if got := steps(g, c, false, 1, 32); got == 0 || got == 32 {
		t.Errorf("recovering: scale(32) = %d, want between", got)
	}
	if got := steps(g, c, false, 60, 32); got != 32 {
		t.Errorf("recovered: scale(32) = %d", got)
	}
	cur.running = 9 // twice the CPU target, others' load: yields
	if got := steps(g, c, true, 60, 32); got >= 16 || got == 0 {
		t.Errorf("busy CPU: scale(32) = %d, want under 16, still running", got)
	}
	// Both checks off: never backs off.
	off := LoadLimits{MinFreeMemoryMB: -1, MaxLoadPerCore: -1}
	cur = sysLoad{avail: 1, total: 16 * gib, load1: 100, cores: 4}
	g2 := newGovernor(func() (sysLoad, bool) { return cur, true })
	g2.step(off, false)
	if got := g2.scale(8); got != 8 {
		t.Errorf("off: scale(8) = %d", got)
	}
	// An explicit floor.
	if f := (LoadLimits{MinFreeMemoryMB: 500}).floor(sysLoad{total: 16 * gib}); f != 500<<20 {
		t.Errorf("floor = %d", f)
	}
}

// With work waiting and room on the machine it grows past the configured
// numbers, up to max_scale; it settles where the CPU is at its target, not
// at a fixed cap; idle, it drifts back to the configured numbers.
func TestGovernorGrowsPastConfigWithRoom(t *testing.T) {
	cur := sysLoad{avail: 12 * gib, total: 16 * gib, running: 1, cores: 4}
	g := newGovernor(func() (sysLoad, bool) { return cur, true })
	c := LoadLimits{MaxLoadPerCore: 1.5, MaxScale: 2}
	if got := steps(g, c, false, 30, 10); got != 10 {
		t.Fatalf("idle: scale(10) = %d, want the configured 10", got)
	}
	if got := steps(g, c, true, 60, 10); got != 20 {
		t.Fatalf("busy with room: scale(10) = %d, want 20 (max_scale 2)", got)
	}
	// The crawl itself loads the CPU: tasks running grow with the share.
	g = newGovernor(func() (sysLoad, bool) { cur.running = 0.5 + 0.4*g.share; return cur, true })
	c.MaxScale = 16
	got := steps(g, c, true, 200, 10)
	if got < 80 || got > 120 { // 0.5 + 0.4 × share = 4.5 at share 10
		t.Errorf("busy, CPU-bound: scale(10) = %d, want about 100 (the CPU target)", got)
	}
	g = newGovernor(func() (sysLoad, bool) { return cur, true })
	cur.running = 1
	steps(g, c, true, 100, 10)
	if got := steps(g, c, false, 100, 10); got != 10 {
		t.Errorf("idle after growing: scale(10) = %d, want back to 10", got)
	}
}

func TestGateFollowsLimit(t *testing.T) {
	limit := 1
	changed := make(chan struct{})
	g := newGate(func() int { return limit }, func() <-chan struct{} { return changed })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !g.enter(ctx) {
		t.Fatal("first enter failed")
	}
	in := make(chan bool)
	go func() { in <- g.enter(ctx) }()
	select {
	case <-in:
		t.Fatal("second holder got in past a limit of 1")
	case <-time.After(50 * time.Millisecond):
	}
	g.leave()
	if !<-in {
		t.Fatal("waiting holder did not get in after a leave")
	}
	short, stop := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer stop()
	if g.enter(short) {
		t.Error("entered past the limit")
	}
}

func TestFrontierLimit(t *testing.T) {
	f := newFrontier(4, nil)
	n := 1
	f.limit = func() int { return n }
	owner := &crawlTasks{}
	f.submit(owner, "https://a.example/1", 1, func() {})
	f.submit(owner, "https://b.example/1", 1, func() {})
	if f.next() == nil {
		t.Fatal("no task under the limit")
	}
	if f.next() != nil {
		t.Error("a second download started past a limit of 1")
	}
	n = 0
	f.active = 0
	if f.next() != nil {
		t.Error("a download started while paused")
	}
}

func TestFeedsFromConfig(t *testing.T) {
	cfg := testConfig(t, "  - {name: a, site: 'https://a.invalid', schedule: '@yearly'}")
	cfg.Feeds.URLs = []string{"https://a.invalid/rss", "https://b.invalid/atom.xml"}
	s, st := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	f, err := st.GetFeed("https://b.invalid/atom.xml")
	if err != nil || f.Origin != "config" {
		t.Fatalf("feed from the config: %+v, %v", f, err)
	}
	// Known feeds keep their state.
	added, err := st.AddFeedIfNew("https://a.invalid/rss", s.now())
	if err != nil || added {
		t.Errorf("a known feed was added again: %v %v", added, err)
	}
	bad := testConfig(t, "")
	bad.Feeds.URLs = []string{"ftp://x"}
	if err := bad.validate(); err == nil {
		t.Error("an ftp feed URL passed validation")
	}
}

// With both limits off the governor stays out of the way: a cap of 1
// stays 1 however busy the work is.
func TestGovernorOff(t *testing.T) {
	g := newGovernor(func() (sysLoad, bool) { return sysLoad{avail: 8 << 30, total: 16 << 30, load1: 0.1, cores: 4}, true })
	off := LoadLimits{MinFreeMemoryMB: -1, MaxLoadPerCore: -1, MaxScale: 4}
	for range 30 {
		g.step(off, true)
	}
	if got := g.scale(1); got != 1 {
		t.Errorf("off: scale(1) = %d, want 1", got)
	}
	on := LoadLimits{MaxLoadPerCore: 1.5, MaxScale: 4}
	g.step(on, true)
	if got := g.scale(1); got != 1 { // share 1.1: not yet a whole slot
		t.Errorf("share 1.1: scale(1) = %d, want 1", got)
	}
}

// Every concurrency limit follows the machine. CPU pressure shrinks the
// CPU share (the stages' budget) but not the network share: downloads,
// sites, feed checks and requests per site mostly wait. Memory pressure
// shrinks both. With room, the network limits grow past the configured
// numbers, while a site's requests at once never exceed per_host.
func TestLoadStepScalesEveryLimit(t *testing.T) {
	cfg := testConfig(t, "")
	cfg.Load = LoadLimits{MinFreeMemoryMB: 1024, MaxLoadPerCore: 1.5, MaxScale: 2}
	cfg.Politeness.Workers, cfg.Sources.AtOnce, cfg.Politeness.Concurrency, cfg.Politeness.PerHost = 32, 16, 8, 4
	s, _ := newTestService(t, cfg)
	cur := sysLoad{avail: 8 * gib, total: 16 * gib, load1: 1, cores: 4}
	s.load.read = func() (sysLoad, bool) { return cur, true } // the loop runs only after Start
	limits := func() (int, int, int, int, int) {
		s.frontier.mu.Lock()
		ph := s.frontier.perHost
		s.frontier.mu.Unlock()
		return s.downloads(), s.load.scaleNet(16), s.load.scaleNet(8), ph, s.load.scale(32)
	}

	s.loadStep()
	if r, si, f, ph, cpu := limits(); r != 32 || si != 16 || f != 8 || ph != 4 || cpu != 32 {
		t.Fatalf("healthy: %d %d %d %d %d, want 32 16 8 4 32", r, si, f, ph, cpu)
	}
	cur.running = 40 // far over the CPU target: the CPU share shrinks to one
	for range 80 {
		s.loadStep()
	}
	if r, si, f, ph, cpu := limits(); r != 32 || si != 16 || f != 8 || ph != 4 || cpu != 1 {
		t.Errorf("busy CPU: %d %d %d %d %d, want 32 16 8 4 1", r, si, f, ph, cpu)
	}
	cur.avail = 1536 << 20 // under twice the floor: memory shrinks both
	for range 80 {
		s.loadStep()
	}
	if r, si, f, ph, _ := limits(); r >= 32 || si >= 16 || f >= 8 {
		t.Errorf("low memory: %d %d %d %d, want all under 32 16 8", r, si, f, ph)
	}
	cur.running, cur.avail = 0.5, 8*gib // room again, with work waiting: grow past the config
	s.load.waiting.Add(1)
	defer s.load.waiting.Add(-1)
	for range 160 {
		s.loadStep()
	}
	if r, si, f, ph, cpu := limits(); r != 64 || si != 32 || f != 16 || ph != 4 || cpu != 64 {
		t.Errorf("room: %d %d %d %d %d, want 64 32 16 4 64 (per_host capped)", r, si, f, ph, cpu)
	}
}

// A memory limit on the service's cgroup (a container, a systemd scope)
// is its memory, whatever the machine has free.
func TestCgroupMemoryCaps(t *testing.T) {
	dir := t.TempDir()
	self := dir + "/cgroup"
	root := dir + "/fs"
	write := func(p, v string) {
		t.Helper()
		if err := os.MkdirAll(root+p, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(root+p+"/memory.max", []byte(v), 0o600)
	}
	write("/user.slice", "max\n")
	write("/user.slice/run.scope", "4294967296\n")
	_ = os.WriteFile(root+"/user.slice/run.scope/memory.current", []byte("3758096384\n"), 0o600)                            // 3.5 GiB,
	_ = os.WriteFile(root+"/user.slice/run.scope/memory.stat", []byte("anon 3221225472\ninactive_file 536870912\n"), 0o600) // half a GiB of it cache
	_ = os.WriteFile(self, []byte("0::/user.slice/run.scope\n"), 0o600)
	limit, used := cgroupMemory(self, root)
	if limit != 4*gib || used != 3*gib {
		t.Fatalf("limit %d used %d", limit, used)
	}
	l := sysLoad{avail: 10 * gib, total: 16 * gib}
	l.capTo(limit, used)
	if l.total != 4*gib || l.avail != gib {
		t.Errorf("capped: total %d avail %d, want 4 GiB and 1 GiB", l.total, l.avail)
	}
	if f := (LoadLimits{}).floor(l); f != 4*gib/10 {
		t.Errorf("floor in a 4 GiB scope = %d, want a tenth of it", f)
	}
	l = sysLoad{avail: 10 * gib, total: 16 * gib}
	l.capTo(cgroupMemory(dir+"/none", root))
	if f := (LoadLimits{}).floor(l); f != 16*gib/10 {
		t.Errorf("floor on the machine = %d, want a tenth of 16 GiB", f)
	}
	if l.avail != 10*gib {
		t.Error("no cgroup changed the reading")
	}
}

// ownLoad simulates a machine where others keep `others` tasks running and
// this service uses perShare cores for each unit of its share; it returns
// a reader that advances the clock 2 s per reading.
func ownLoad(g **governor, others, perShare float64) func() (sysLoad, bool) {
	return ownLoadBase(g, others, 0, perShare)
}

// ownLoadBase is ownLoad with base cores of the process's own CPU that do
// not change with the share.
func ownLoadBase(g **governor, others, base, perShare float64) func() (sysLoad, bool) {
	at, cpu := time.Unix(1e9, 0), 0.0
	return func() (sysLoad, bool) {
		own := base + perShare*(*g).share
		at, cpu = at.Add(loadTick), cpu+own*loadTick.Seconds()
		return sysLoad{avail: 12 * gib, total: 16 * gib, cores: 4, running: others + own, cpu: cpu, at: at}, true
	}
}

// Others loading the machine do not stop a crawl that waits on the
// network: it yields the CPU it uses, keeping at least minOwnCPU, and
// still grows while its own use fits; a crawl that is itself the load
// settles where it uses the room the others leave.
func TestGovernorYieldsOwnCPUOnly(t *testing.T) {
	c := LoadLimits{MaxLoadPerCore: 1.5, MaxScale: 16} // CPU target 4.5 tasks
	var g *governor
	g = newGovernor(ownLoad(&g, 10, 0.06)) // others at load 10, 0.06 cores a share
	got := steps(g, c, true, 300, 10)
	if got < 60 || got > 110 { // own CPU settles at minOwnCPU 0.5: share ≈ 8.3
		t.Errorf("busy machine, network-bound crawl: scale(10) = %d, want about 83", got)
	}
	g = newGovernor(ownLoad(&g, 1, 0.5)) // the crawl itself is the load
	got = steps(g, c, true, 300, 10)
	if got < 60 || got > 80 { // room 4.5 - 1 = 3.5 cores at 0.5 a share: 7
		t.Errorf("CPU-bound crawl: scale(10) = %d, want about 70", got)
	}
	g = newGovernor(ownLoad(&g, 10, 0.06))
	if got := steps(g, c, false, 300, 10); got != 10 {
		t.Errorf("nothing waiting: scale(10) = %d, want the configured 10", got)
	}
}

func TestProcessCPU(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stat")
	_ = os.WriteFile(p, []byte("1234 (gnews (x) y) S 1 1234 1234 0 -1 4194560 100 0 0 0 250 50 0 0 20 0 9 0 100 1 1 0\n"), 0o600)
	if cpu, ok := processCPU(p); !ok || cpu != 3 {
		t.Errorf("processCPU = %v %v, want 3 s (250 + 50 ticks)", cpu, ok)
	}
	if cpu, ok := processCPU("/proc/self/stat"); runtime.GOOS == "linux" && (!ok || cpu <= 0) {
		t.Errorf("own /proc/self/stat: %v %v", cpu, ok)
	}
}

// Pages waiting to be saved hold downloads back, as pages waiting to be
// parsed do: to eight at once, then to two.
func TestDownloadsFollowBacklog(t *testing.T) {
	cfg := testConfig(t, "")
	cfg.Politeness.Workers = 32
	s, _ := newTestService(t, cfg)
	if n := s.downloads(); n != 32 {
		t.Fatalf("no backlog: %d", n)
	}
	block := make(chan struct{})
	defer close(block)
	go func() { _ = s.pipe.save.Do(context.Background(), func() { <-block }) }()
	for s.pipe.save.Stats().Busy == 0 { // the one replica is held first
		time.Sleep(time.Millisecond)
	}
	for range 4*maxParseBacklog + 1 {
		go func() { _ = s.pipe.save.Do(context.Background(), func() {}) }()
	}
	for s.pipe.save.Stats().Waiting < 4*maxParseBacklog+1 {
		time.Sleep(time.Millisecond)
	}
	if n := s.downloads(); n != 2 {
		t.Errorf("far behind: %d downloads, want 2", n)
	}
}

// A swapping machine shrinks the network share though MemAvailable looks
// healthy: PSI's memory stall says every task is waiting.
func TestMemoryStallShrinksNetShare(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/memory"
	if err := os.WriteFile(p, []byte("some avg10=40.21 avg60=27.31 avg300=16.96 total=1\nfull avg10=10.29 avg60=9.76 avg300=6.01 total=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := memoryStall(p); got != 10.29 {
		t.Fatalf("memoryStall = %v", got)
	}
	if got := memoryStall(dir + "/none"); got != -1 {
		t.Fatalf("no file: %v", got)
	}
	g := newGovernor(nil)
	c := LoadLimits{MinFreeMemoryMB: 1024, MaxLoadPerCore: 1.5, MaxScale: 4}
	healthy := sysLoad{avail: 8 * gib, total: 16 * gib, cores: 4, memStall: 0}
	stalled := healthy
	stalled.memStall = 20
	if n := g.nextNet(c, healthy, 1<<30, true); n < 1 {
		t.Errorf("healthy: %v", n)
	}
	g.netShare = 1
	for range 40 {
		g.netShare = g.nextNet(c, stalled, 1<<30, true)
	}
	if g.netShare > 0.05 {
		t.Errorf("stalled at 20%%: share %v, want it shrunk toward 0.01", g.netShare)
	}
}

// A save still queued when its context ends returns at once, unqueued: a
// stopping service no longer waits on saves no batch will take.
func TestQueuedSaveCancels(t *testing.T) {
	s, _ := newTestService(t, testConfig(t, ""))
	block := make(chan struct{})
	defer close(block)
	go func() { _ = s.pipe.save.Do(context.Background(), func() { <-block }) }()
	for s.pipe.save.Stats().Busy == 0 {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.saveArticle(ctx, newspaper.NewArticle("https://q.example/a"))
		done <- err
	}()
	for s.pipe.save.Stats().Waiting == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("cancelled save reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled save still waiting")
	}
	s.saves.mu.Lock()
	n := len(s.saves.q)
	s.saves.mu.Unlock()
	if n != 0 {
		t.Errorf("%d saves left queued", n)
	}
}

// Without Ollama, a lone surname saved before its full name is merged
// into it on entityLoop's timer.
func TestEntityLoopMergesSurname(t *testing.T) {
	s, _ := newTestService(t, testConfig(t, ""))
	save := func(url string, ents ...newspaper.Entity) {
		a := newspaper.NewArticle(url)
		a.Title, a.Text, a.Entities = "t", "x", ents
		if _, err := s.store.SaveArticle(a); err != nil {
			t.Fatal(err)
		}
	}
	save("https://e.example/1", newspaper.Entity{Text: "Starmer", Type: "PERSON", Count: 1})
	for i := range 2 {
		save(fmt.Sprintf("https://e.example/full%d", i), newspaper.Entity{Text: "Keir Starmer", Type: "PERSON", Count: 1})
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.entityLoop(ctx, 20*time.Millisecond); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ents, err := s.store.TopEntities("PERSON", time.Time{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(ents) == 1 && ents[0].Name == "Keir Starmer" && ents[0].Articles == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not merged: %+v", ents)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
}

// Shrinking the share must lower the service's own CPU: when most of it
// does not follow the share (here 1.4 cores of parsing and database work
// against 0.06 a share), others' load no longer drives the share to its
// least. It goes back to where it was and stays, and still yields when
// the CPU does follow it.
func TestGovernorHoldsWhenCuttingDoesNotHelp(t *testing.T) {
	c := LoadLimits{MaxLoadPerCore: 1.5, MaxScale: 16} // CPU target 4.5 tasks
	var g *governor
	g = newGovernor(ownLoadBase(&g, 10, 1.4, 0.06))
	for i := range 300 {
		g.step(c, true)
		if g.share < 0.4 { // the cutting begins near 1, once its own CPU is known
			t.Fatalf("reading %d: share %.2f, below half where it began", i, g.share)
		}
	}
	if g.share < 0.85 {
		t.Errorf("share %.2f after 300 readings, want back near 1: halving it saved no CPU", g.share)
	}
	// Memory still binds whatever the CPU says.
	tight := LoadLimits{MaxLoadPerCore: 1.5, MaxScale: 16, MinFreeMemoryMB: 16 << 10}
	g = newGovernor(ownLoadBase(&g, 10, 1.4, 0.06))
	for range 300 {
		g.step(tight, true)
	}
	if g.share > 0.5 {
		t.Errorf("memory short: share %.2f, want it shrunk", g.share)
	}
}
