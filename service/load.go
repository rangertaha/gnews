// SPDX-License-Identifier: MIT

package service

import (
	"bufio"
	"bytes"
	"context"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The load governor keeps the service from running the machine out of
// memory or CPU. Every loadTick it reads the memory still available and the
// load average:
//
//   - under pressure (available memory below the floor, or the 1-minute load
//     above max_load_per_core × cores) it halves its share of the configured
//     concurrency, down to one of each;
//   - with memory critically low (under half the floor) it pauses: no new
//     crawl or download starts until memory is back above the floor;
//   - otherwise it grows its share back by a tenth each tick, up to the
//     configured numbers; and past them, up to load.max_scale times, while
//     work is waiting for a slot and the machine has room to spare (twice
//     the memory floor available, load under 3/4 of the limit). Once the
//     room is gone it drifts back down to the configured numbers.
//
// The share scales the downloads at once (politeness.workers), the sources
// crawled at once (sources.at_once) and overdue jobs started at once. Work in
// progress is never cut off; it finishes, and fewer new pieces start.
// The defaults match Rust newspaperd's so the two compare fairly.

const loadTick = 2 * time.Second

// sysLoad is one reading of the machine's state.
type sysLoad struct {
	avail, total uint64  // bytes
	load1        float64 // 1-minute load average
	running      float64 // tasks running or ready to run right now (no average)
	cores        int
	limited      bool      // total is a cgroup's memory limit, not the machine's
	cpu          float64   // CPU seconds this process has used, user and system
	at           time.Time // when cpu was read (zero: no reading)
	// memStall is the share of the last 10 s in which every task waited
	// for memory (PSI "full avg10", in percent): the machine swapping or
	// reclaiming, however much MemAvailable says is free. -1: no reading.
	memStall float64
}

// readSysLoad reads /proc; ok is false where there is none (not Linux).
func readSysLoad() (l sysLoad, ok bool) {
	l.cores = runtime.NumCPU()
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return l, false
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			l.total = kb << 10
		case "MemAvailable:":
			l.avail = kb << 10
		}
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 3 {
			l.load1, _ = strconv.ParseFloat(f[0], 64)
			if n, _, ok := strings.Cut(f[3], "/"); ok {
				l.running, _ = strconv.ParseFloat(n, 64)
			}
		}
	}
	l.memStall = memoryStall("/proc/pressure/memory")
	l.capTo(cgroupMemory("/proc/self/cgroup", "/sys/fs/cgroup"))
	if cpu, ok := processCPU("/proc/self/stat"); ok {
		l.cpu, l.at = cpu, time.Now()
	}
	return l, l.total > 0
}

// memoryStall reads the "full avg10" figure of a PSI file, or -1.
func memoryStall(path string) float64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	for line := range strings.Lines(string(b)) {
		if !strings.HasPrefix(line, "full ") {
			continue
		}
		for _, f := range strings.Fields(line) {
			if v, ok := strings.CutPrefix(f, "avg10="); ok {
				if x, err := strconv.ParseFloat(v, 64); err == nil {
					return x
				}
			}
		}
	}
	return -1
}

// maxMemStall is the memory stall (percent of time every task waits for
// memory) above which the network share shrinks in proportion: past it the
// machine is swapping, and more downloads in flight only add to it.
const maxMemStall = 5.0

// processCPU is the CPU seconds a process has used, from its
// /proc/<pid>/stat: utime and stime, in clock ticks of 1/100 s.
func processCPU(path string) (float64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	i := bytes.LastIndexByte(b, ')') // the command name may hold ") " itself
	f := strings.Fields(string(b[i+1:]))
	if i < 0 || len(f) < 13 {
		return 0, false
	}
	user, err1 := strconv.ParseFloat(f[11], 64)
	sys, err2 := strconv.ParseFloat(f[12], 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return (user + sys) / 100, true
}

// capTo narrows the reading to a cgroup's memory limit: a service in a
// container or a systemd scope has only that much, however much the
// machine has free.
func (l *sysLoad) capTo(limit, used uint64) {
	if limit == 0 {
		return
	}
	free := uint64(0)
	if limit > used {
		free = limit - used
	}
	if l.total == 0 || limit < l.total {
		l.total, l.limited = limit, true
	}
	if free < l.avail {
		l.avail = free
	}
}

// statValue is one counter of a cgroup's memory.stat; 0 when missing.
func statValue(path, key string) uint64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for line := range strings.Lines(string(b)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok && k == key {
			n, _ := strconv.ParseUint(v, 10, 64)
			return n
		}
	}
	return 0
}

// cgroupMemory is the tightest memory.max of this process's cgroup (v2)
// and its parents, with that cgroup's memory.current; 0, 0 when there is
// no limit or no cgroup v2.
func cgroupMemory(self, root string) (limit, used uint64) {
	b, err := os.ReadFile(self)
	if err != nil {
		return 0, 0
	}
	var path string
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "0::"); ok {
			path = rest
			break
		}
	}
	if path == "" {
		return 0, 0
	}
	for dir := path; ; {
		raw, err := os.ReadFile(root + dir + "/memory.max")
		if err == nil {
			if v, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64); err == nil && (limit == 0 || v < limit) {
				cur, _ := os.ReadFile(root + dir + "/memory.current")
				limit = v
				used, _ = strconv.ParseUint(strings.TrimSpace(string(cur)), 10, 64)
				// Page cache the kernel can drop is not in use: count
				// memory.current less the inactive file pages.
				used -= min(used, statValue(root+dir+"/memory.stat", "inactive_file"))
			}
		}
		if dir == "/" || dir == "" {
			break
		}
		dir = dir[:strings.LastIndex(dir, "/")]
		if dir == "" {
			dir = "/"
		}
	}
	return limit, used
}

// governor turns readings into a share of the configured concurrency.
type governor struct {
	read func() (sysLoad, bool)

	mu    sync.Mutex
	share float64 // 0 < share <= max_scale
	// netShare is the share for work that waits on the network
	// (downloads, probes, feed checks, sites crawled at once): it follows
	// memory only, as their CPU work runs on the stages' own budget.
	netShare float64
	paused   bool
	busyCPU  float64 // runnable tasks, smoothed over ~10 s (0: no reading yet)
	ownCPU   float64 // cores this process uses, smoothed the same way (-1: no reading yet)
	// cut is where the share stood, and the CPU it used, when the CPU
	// last made it shrink: see yieldCPU.
	cut  cpuCut
	last sysLoad
	wake chan struct{} // closed and replaced whenever share or paused changes

	waiting atomic.Int32 // gate holders waiting for a slot: work is held back
}

func newGovernor(read func() (sysLoad, bool)) *governor {
	return &governor{read: read, share: 1, netShare: 1, ownCPU: -1, wake: make(chan struct{})}
}

// floor is the available memory below which the governor backs off.
func (c LoadLimits) floor(l sysLoad) uint64 {
	if c.MinFreeMemoryMB < 0 {
		return 0
	}
	if c.MinFreeMemoryMB > 0 {
		return uint64(c.MinFreeMemoryMB) << 20
	}
	if l.limited { // a container or scope: its limit is all there is
		return l.total / 10
	}
	return max(1536<<20, l.total/10)
}

// step takes one reading and updates the share; busy says work is waiting
// for a slot. It reports whether the governor just paused.
func (g *governor) step(c LoadLimits, busy bool) (paused bool) {
	l, ok := g.read()
	g.mu.Lock()
	defer g.mu.Unlock()
	share, net, wasPaused := g.share, g.netShare, g.paused
	if !ok || c.MinFreeMemoryMB < 0 && c.MaxLoadPerCore < 0 { // unreadable, or both limits off
		g.share, g.netShare, g.paused = 1, 1, false
	} else {
		prev := g.last
		g.last = l
		floor := c.floor(l)
		if floor > 0 && l.avail < floor/2 { // critically low: pause, the one hard rule
			g.paused = true
			g.share = math.Max(g.share/2, 0.01)
			g.netShare = math.Max(g.netShare/2, 0.01)
		} else {
			g.paused = g.paused && l.avail < floor
			g.share = g.next(c, prev, l, floor, busy)
			g.netShare = g.nextNet(c, l, floor, busy)
		}
	}
	if g.share != share || g.netShare != net || g.paused != wasPaused {
		close(g.wake)
		g.wake = make(chan struct{})
	}
	return g.paused && !wasPaused
}

// minOwnCPU is the CPU, in cores, the service keeps for itself however
// busy others keep the machine: enough to go on crawling slowly.
const minOwnCPU = 0.5

// next moves the share toward what the machine has room for: each
// resource gives a factor, its target over its use, and the share heads a
// fifth of the way to share × the smallest factor on each reading.
//
//   - Memory: the available memory over twice the floor.
//   - CPU: the cores this service may use over the cores it uses. It may
//     use what the CPU target (three quarters of max_load_per_core × cores)
//     leaves after the other tasks running, at least minOwnCPU; all of
//     them smoothed over ~10 s. A crawl mostly waits on the network, so
//     when others load the machine it yields the CPU it actually uses, not
//     its work: it does not stop because something else is busy. Before
//     its own use is known it takes the tasks running as its own.
//
// So it grows while there is room and work waiting, shrinks in proportion
// to how far a resource is over its target, and settles where it uses its
// room. Without work waiting it does not grow past the configured numbers
// (1).
func (g *governor) next(c LoadLimits, prev, l sysLoad, floor uint64, busy bool) float64 {
	memFactor := math.Inf(1)
	if floor > 0 {
		memFactor = float64(l.avail) / float64(2*floor)
	}
	factor, cpuFactor := memFactor, math.Inf(1)
	if c.MaxLoadPerCore > 0 {
		run := l.running
		if run <= 0 { // no instant reading: the 1-minute average
			run = l.load1
		}
		if g.busyCPU == 0 {
			g.busyCPU = run
		} else {
			g.busyCPU += (run - g.busyCPU) / 5
		}
		target := 0.75 * c.MaxLoadPerCore * float64(max(l.cores, 1))
		if dt := l.at.Sub(prev.at).Seconds(); !prev.at.IsZero() && !l.at.IsZero() && dt > 0 {
			own := max(l.cpu-prev.cpu, 0) / dt
			if g.ownCPU < 0 {
				g.ownCPU = own
			} else {
				g.ownCPU += (own - g.ownCPU) / 5
			}
		}
		if g.ownCPU >= 0 {
			others := max(g.busyCPU-g.ownCPU, 0)
			room := max(target-others, minOwnCPU)
			cpuFactor = room / math.Max(g.ownCPU, 0.02)
		} else {
			cpuFactor = target / math.Max(g.busyCPU, 0.05)
		}
		factor = math.Min(factor, cpuFactor)
	}
	if math.IsInf(factor, 1) {
		factor = 1
	}
	want := g.share * factor
	if lo := g.yieldCPU(cpuFactor, memFactor); lo > 0 {
		want = math.Max(want, math.Min(lo, g.share*memFactor))
	}
	if !busy {
		want = math.Min(want, math.Max(g.share, 1))
		if g.share > 1 { // idle above the configured numbers: drift back
			want = math.Min(want, 1)
		}
	}
	want = math.Min(math.Max(want, 0.01), math.Max(c.MaxScale, 1))
	if math.Abs(want-g.share) < 0.01*want { // close enough: arrive
		return want
	}
	return g.share + (want-g.share)/5
}

// cpuCut is the point the CPU last made the share shrink from, and
// what became of the cut.
type cpuCut struct {
	share, cpu float64 // the share then, and the cores this process used
	held       int     // readings held at half that share, waiting to judge it
	floor      float64 // the share kept while the CPU stays over: 0 none
}

// cutHold is how many readings a halved share is held before it is
// judged: ownCPU is smoothed over about five, so it has caught up.
const cutHold = 10

// yieldCPU is the least share the CPU may push the share down to, 0
// for no limit, while the CPU is what makes it shrink. Each halving of
// the share must cut the cores this process uses by a quarter or more:
// when it does, the share may keep shrinking from there; when it does
// not, the CPU goes on work the share does not size (parsing a backlog,
// database writes, merging entities), and shrinking further would only
// slow the crawl, so the share goes back to where the cutting began and
// stays there while the CPU stays over. In the live run others' load
// pushed the share from 1 to 0.01 that way while the service's CPU never
// fell, and downloads were held to two.
func (g *governor) yieldCPU(cpuFactor, memFactor float64) float64 {
	if cpuFactor >= 1 || memFactor <= cpuFactor || g.ownCPU < 0 {
		g.cut = cpuCut{} // room again, or memory is what binds
		return 0
	}
	c := &g.cut
	switch {
	case c.share == 0:
		*c = cpuCut{share: g.share, cpu: g.ownCPU}
	case c.floor == 0 && g.share <= c.share/2*1.02:
		if c.held++; c.held >= cutHold {
			if g.ownCPU <= 0.75*c.cpu {
				*c = cpuCut{share: g.share, cpu: g.ownCPU} // it helped: carry on from here
			} else {
				c.floor = c.share // it did not: back to where it began
			}
		}
	}
	if c.floor > 0 {
		return c.floor
	}
	return c.share / 2
}

// nextNet moves the network share toward what memory allows, as next does
// for the share: the available memory over twice the floor.
func (g *governor) nextNet(c LoadLimits, l sysLoad, floor uint64, busy bool) float64 {
	factor := 1.0
	if floor > 0 {
		factor = float64(l.avail) / float64(2*floor)
	}
	if l.memStall > maxMemStall {
		factor = math.Min(factor, maxMemStall/l.memStall)
	}
	want := g.netShare * factor
	if !busy {
		want = math.Min(want, math.Max(g.netShare, 1))
		if g.netShare > 1 {
			want = math.Min(want, 1)
		}
	}
	want = math.Min(math.Max(want, 0.01), math.Max(c.MaxScale, 1))
	if math.Abs(want-g.netShare) < 0.01*want {
		return want
	}
	return g.netShare + (want-g.netShare)/5
}

// scaleNet is n scaled by the network share, or 0 while paused, rounded
// as scale rounds.
func (g *governor) scaleNet(n int) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return scaleBy(n, g.netShare, g.paused)
}

func scaleBy(n int, share float64, paused bool) int {
	if paused {
		return 0
	}
	if share > 1 {
		return max(n, int(math.Floor(float64(n)*share)))
	}
	return max(1, int(math.Ceil(float64(n)*share)))
}

// scale is n scaled by the share, or 0 while paused. Shrunk, it rounds up
// and is at least 1; grown, it rounds down and is at least n, so growth
// adds a slot only once the share is enough for a whole one.
func (g *governor) scale(n int) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused {
		return 0
	}
	if g.share > 1 {
		return max(n, int(math.Floor(float64(n)*g.share)))
	}
	return max(1, int(math.Ceil(float64(n)*g.share)))
}

// changed is closed the next time share or paused changes.
func (g *governor) changed() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.wake
}

func (g *governor) state() (share float64, paused bool, l sysLoad) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.share, g.paused, g.last
}

// loadLoop runs the governor until the service stops.
func (s *Service) loadLoop(ctx context.Context) {
	t := time.NewTicker(loadTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.loadStep()
	}
}

// loadStep reads the machine once and puts the governor's limits in force:
// downloads, sites, feed checks and requests per site at once.
func (s *Service) loadStep() {
	busy := s.load.waiting.Load() > 0 || s.frontier.saturated()
	if s.load.step(s.conf().Load, busy) {
		s.metrics.loadPauses.Inc()
		_, _, l := s.load.state()
		s.log.Warn("memory critically low: pausing new crawls and downloads",
			"available_mb", l.avail>>20, "floor_mb", s.conf().Load.floor(l)>>20)
		debug.FreeOSMemory()
	}
	share, paused, l := s.load.state()
	c := s.conf()
	// A site's requests at once follow the share down, never above
	// the configured number: politeness to the site does not grow
	// with the machine's room.
	perHost := max(min(c.Politeness.PerHost, s.load.scaleNet(c.Politeness.PerHost)), 1)
	s.frontier.setPerHost(perHost)
	s.frontier.ensure(s.downloads())
	s.metrics.limits.WithLabelValues("requests").Set(float64(s.downloads()))
	s.metrics.limits.WithLabelValues("sites").Set(float64(s.load.scaleNet(c.Sources.AtOnce)))
	s.metrics.limits.WithLabelValues("feeds").Set(float64(s.load.scaleNet(c.Politeness.Concurrency)))
	s.metrics.netShare.Set(s.load.netShareNow())
	s.metrics.limits.WithLabelValues("per_host").Set(float64(perHost))
	s.metrics.loadShare.Set(share)
	if paused {
		s.metrics.loadShare.Set(0)
	}
	s.metrics.memAvailable.Set(float64(l.avail))
	s.metrics.memStall.Set(l.memStall)
	s.frontier.signal()
}

// gate lets at most limit() holders in at once; limit may change at any
// time (wake on its change via changed).
type gate struct {
	limit   func() int
	changed func() <-chan struct{}

	mu      sync.Mutex
	n       int
	free    chan struct{} // closed and replaced when a holder leaves
	waiting *atomic.Int32 // nil, or counts holders waiting
}

func newGate(limit func() int, changed func() <-chan struct{}) *gate {
	return &gate{limit: limit, changed: changed, free: make(chan struct{})}
}

// gateFor is a gate limited by the governor, counting its waiters as
// work held back.
func (g *governor) gateFor(limit func() int) *gate {
	gt := newGate(limit, g.changed)
	gt.waiting = &g.waiting
	return gt
}

// enter waits for room; false when ctx ends first.
func (g *gate) enter(ctx context.Context) bool {
	for {
		g.mu.Lock()
		if g.n < g.limit() {
			g.n++
			g.mu.Unlock()
			return true
		}
		free := g.free
		g.mu.Unlock()
		if g.waiting != nil {
			g.waiting.Add(1)
		}
		select {
		case <-ctx.Done():
		case <-free:
		case <-g.changed():
		}
		if g.waiting != nil {
			g.waiting.Add(-1)
		}
		if ctx.Err() != nil {
			return false
		}
	}
}

func (g *gate) leave() {
	g.mu.Lock()
	g.n--
	close(g.free)
	g.free = make(chan struct{})
	g.mu.Unlock()
}

func (g *governor) netShareNow() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused {
		return 0
	}
	return g.netShare
}

// maxParseBacklog is how many downloaded articles may wait in the stages
// after a download (extract, save and story) before downloads are held to
// eight at once, and four times that before two: each waiting article
// holds its page or text, so this is what bounds memory. A fixed floor,
// not the CPU share, as the stages wait on the database more than the
// CPU, and probes and feed checks share the downloads: at the CPU share
// of a busy machine, one download at a time starved them.
const maxParseBacklog = 256

// downloads is how many downloads may run at once: the configured number
// scaled by the network share, as a download mostly waits; held to a few
// once the stages after it fall behind, so articles do not pile up in
// memory.
func (s *Service) downloads() int {
	w := s.conf().Politeness.Workers
	n := s.load.scaleNet(w)
	if s.pipe.extract == nil {
		return n
	}
	backlog := s.pipe.extract.Stats().Waiting + s.pipe.save.Stats().Waiting + s.pipe.story.Stats().Waiting
	switch {
	case backlog > 4*maxParseBacklog:
		n = min(n, 2)
	case backlog > maxParseBacklog:
		n = min(n, 8)
	}
	return n
}
