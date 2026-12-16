// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"os"
	"testing"
	"time"
)

const gib = 1 << 30

func TestGovernor(t *testing.T) {
	cur := sysLoad{avail: 8 * gib, total: 16 * gib, load1: 1, cores: 4}
	g := newGovernor(func() (sysLoad, bool) { return cur, true })
	c := LoadLimits{MaxLoadPerCore: 1.5} // floor: max(1.5 GiB, 1.6 GiB) = 1.6 GiB
	g.step(c, false)
	if got := g.scale(32); got != 32 {
		t.Fatalf("healthy: scale(32) = %d", got)
	}
	cur.avail = 1 * gib // under the floor, over half of it
	g.step(c, false)
	if got := g.scale(32); got != 16 {
		t.Errorf("short of memory: scale(32) = %d, want 16", got)
	}
	cur.avail = gib / 2 // under half the floor: pause
	if !g.step(c, false) {
		t.Error("critically low memory did not pause")
	}
	if got := g.scale(32); got != 0 {
		t.Errorf("paused: scale(32) = %d", got)
	}
	cur.avail = 1 * gib // still under the floor: stays paused
	g.step(c, false)
	if got := g.scale(32); got != 0 {
		t.Errorf("under the floor after a pause: scale(32) = %d", got)
	}
	cur.avail = 8 * gib
	g.step(c, false)
	if got := g.scale(32); got == 0 || got == 32 {
		t.Errorf("recovering: scale(32) = %d, want between", got)
	}
	for range 20 {
		g.step(c, false)
	}
	if got := g.scale(32); got != 32 {
		t.Errorf("recovered: scale(32) = %d", got)
	}
	cur.load1 = 7 // over 1.5 × 4 cores
	g.step(c, false)
	if got := g.scale(32); got != 16 {
		t.Errorf("busy CPU: scale(32) = %d, want 16", got)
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

func TestGovernorGrowsPastConfigWithRoom(t *testing.T) {
	cur := sysLoad{avail: 12 * gib, total: 16 * gib, load1: 1, cores: 4}
	g := newGovernor(func() (sysLoad, bool) { return cur, true })
	c := LoadLimits{MaxLoadPerCore: 1.5, MaxScale: 2}
	for range 30 {
		g.step(c, false)
	}
	if got := g.scale(10); got != 10 {
		t.Fatalf("idle: scale(10) = %d, want the configured 10", got)
	}
	for range 30 {
		g.step(c, true)
	}
	if got := g.scale(10); got != 20 {
		t.Fatalf("busy with room: scale(10) = %d, want 20 (max_scale 2)", got)
	}
	cur.avail = 2 * gib // above the 1.6 GiB floor, under twice it: no room
	for range 30 {
		g.step(c, true)
	}
	if got := g.scale(10); got != 10 {
		t.Errorf("no room: scale(10) = %d, want back to 10", got)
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

// Every concurrency limit follows the machine: requests in total, sites,
// feed checks and requests per site shrink under pressure; the first three
// grow past the configured numbers with room to spare, while a site's
// requests at once never exceed per_host.
func TestLoadStepScalesEveryLimit(t *testing.T) {
	cfg := testConfig(t, "")
	cfg.Load = LoadLimits{MinFreeMemoryMB: 1024, MaxLoadPerCore: 1.5, MaxScale: 2}
	cfg.Politeness.Workers, cfg.Sources.AtOnce, cfg.Politeness.Concurrency, cfg.Politeness.PerHost = 32, 16, 8, 4
	s, _ := newTestService(t, cfg)
	cur := sysLoad{avail: 8 * gib, total: 16 * gib, load1: 1, cores: 4}
	s.load.read = func() (sysLoad, bool) { return cur, true } // the loop runs only after Start
	limits := func() (int, int, int, int) {
		s.frontier.mu.Lock()
		ph := s.frontier.perHost
		s.frontier.mu.Unlock()
		return s.load.scale(32), s.load.scale(16), s.load.scale(8), ph
	}

	s.loadStep()
	if r, si, f, ph := limits(); r != 32 || si != 16 || f != 8 || ph != 4 {
		t.Fatalf("healthy: %d %d %d %d, want 32 16 8 4", r, si, f, ph)
	}
	cur.load1 = 20 // busy: every limit halves each tick, to one
	for range 3 {
		s.loadStep()
	}
	if r, si, f, ph := limits(); r != 4 || si != 2 || f != 1 || ph != 1 {
		t.Errorf("busy: %d %d %d %d, want 4 2 1 1", r, si, f, ph)
	}
	cur.load1 = 0.5 // room again, with work waiting: grow past the config
	s.load.waiting.Add(1)
	defer s.load.waiting.Add(-1)
	for range 40 {
		s.loadStep()
	}
	if r, si, f, ph := limits(); r != 64 || si != 32 || f != 16 || ph != 4 {
		t.Errorf("room: %d %d %d %d, want 64 32 16 4 (per_host capped)", r, si, f, ph)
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
	_ = os.WriteFile(root+"/user.slice/run.scope/memory.current", []byte("3221225472\n"), 0o600)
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
