// SPDX-License-Identifier: MIT

// Package pipe runs work as a graph of stages. A stage is an operator with
// a queue and replicas: Do waits in the stage's queue for a free replica,
// runs there and leaves. Stages chain by calling Do one after another,
// fan out with Fan and fan in when Fan returns, so any DAG is plain code.
//
// Each stage counts its arrivals, completions, busy time and queue, and a
// Controller resizes every stage from those numbers while it runs: a stage
// needs about arrival rate × service time replicas (Little's law), one
// more while work waits, within the budget the caller allows in total.
package pipe

import (
	"context"
	"math"
	"sync"
	"time"
)

// Stage is one operator of the graph.
type Stage struct {
	Name     string
	min, max int
	// Waits marks a stage whose replicas mostly wait (on a lock, the
	// database, the network) rather than use the CPU: the controller's
	// budget, which shares out CPU, leaves it out.
	Waits bool

	mu       sync.Mutex
	free     chan struct{} // closed and replaced when a replica frees
	replicas int
	busy     int
	waiting  int
	arrivals uint64
	done     uint64
	busyTime time.Duration
	waitTime time.Duration
}

// NewStage makes a stage with replicas between min and max, starting at min.
func NewStage(name string, min, max int) *Stage {
	min = maxInt(min, 1)
	return &Stage{Name: name, min: min, max: maxInt(max, min), replicas: min, free: make(chan struct{})}
}

// Do runs fn on one of the stage's replicas, waiting in the queue for one
// to be free. It returns ctx's error, without running fn, if ctx ends first.
func (s *Stage) Do(ctx context.Context, fn func()) error {
	_, _, err := s.DoTimed(ctx, fn)
	return err
}

// DoTimed is Do that also reports how long fn waited in the queue and how
// long it ran, for a trace of the item through the graph.
func (s *Stage) DoTimed(ctx context.Context, fn func()) (wait, run time.Duration, err error) {
	queued := time.Now()
	s.mu.Lock()
	s.arrivals++
	s.waiting++
	for s.busy >= s.replicas {
		ch := s.free
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			s.mu.Lock()
			s.waiting--
			s.waitTime += time.Since(queued)
			s.mu.Unlock()
			return time.Since(queued), 0, ctx.Err()
		}
		s.mu.Lock()
	}
	start := time.Now()
	wait = start.Sub(queued)
	s.waiting--
	s.busy++
	s.waitTime += wait
	s.mu.Unlock()

	defer func() {
		run = time.Since(start)
		s.mu.Lock()
		s.busy--
		s.done++
		s.busyTime += run
		s.wakeLocked()
		s.mu.Unlock()
	}()
	fn()
	return wait, 0, nil
}

func (s *Stage) wakeLocked() {
	close(s.free)
	s.free = make(chan struct{})
}

// SetReplicas resizes the stage, within its min and max. Work already
// running finishes; a smaller stage only starts less.
func (s *Stage) SetReplicas(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n = minInt(maxInt(n, s.min), s.max)
	if n > s.replicas {
		s.wakeLocked()
	}
	s.replicas = n
}

// Stats is a stage's state and its counters since it started.
type Stats struct {
	Name                    string
	Replicas, Busy, Waiting int
	Min, Max                int
	Arrivals, Done          uint64
	BusyTime                time.Duration
	WaitTime                time.Duration // time items spent in the queue
}

// Stats reports the stage's state.
func (s *Stage) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Stats{Name: s.Name, Replicas: s.replicas, Busy: s.busy, Waiting: s.waiting, Min: s.min, Max: s.max,
		Arrivals: s.arrivals, Done: s.done, BusyTime: s.busyTime, WaitTime: s.waitTime}
}

// Fan runs each fn at once and returns when all have: a fan-out and its
// fan-in.
func Fan(fns ...func()) {
	if len(fns) == 1 {
		fns[0]()
		return
	}
	var wg sync.WaitGroup
	for _, fn := range fns[1:] {
		wg.Go(fn)
	}
	fns[0]()
	wg.Wait()
}

// Controller resizes stages from what they measure.
type Controller struct {
	Stages []*Stage
	// Budget is how many replicas all stages may have together; zero or
	// nil leaves each stage within its own min and max.
	Budget func() int
	// Every is how often stages are resized; zero means a second.
	Every time.Duration

	last map[*Stage]Stats
	at   time.Time
}

// Run resizes the stages until ctx is done.
func (c *Controller) Run(ctx context.Context) {
	every := c.Every
	if every <= 0 {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			c.Step(now)
		}
	}
}

// Step resizes every stage once, from what it measured since the last step.
func (c *Controller) Step(now time.Time) {
	if c.last == nil {
		c.last = map[*Stage]Stats{}
	}
	dt := now.Sub(c.at).Seconds()
	first := c.at.IsZero()
	c.at = now
	want := make([]int, len(c.Stages))
	total := 0 // of the stages that use the CPU
	for i, s := range c.Stages {
		cur := s.Stats()
		prev, seen := c.last[s]
		c.last[s] = cur
		want[i] = cur.Replicas
		if !first && seen && dt > 0 {
			want[i] = Want(cur, prev, dt)
		}
		if !s.Waits {
			total += want[i]
		}
	}
	if c.Budget != nil {
		if b := c.Budget(); b > 0 && total > b {
			// Over budget: every stage that uses the CPU gives up the
			// same share, none below its min. Holding back a stage that
			// waits saves no CPU; it only queues work behind it.
			f := float64(b) / float64(total)
			for i, s := range c.Stages {
				if !s.Waits {
					want[i] = maxInt(int(math.Floor(float64(want[i])*f)), s.min)
				}
			}
		}
	}
	for i, s := range c.Stages {
		s.SetReplicas(want[i])
	}
}

// Want is how many replicas a stage needs, from its stats now and at the
// last step dt seconds ago: arrival rate × mean service time with a
// quarter's headroom, one more while work waits, one fewer when idle.
func Want(cur, prev Stats, dt float64) int {
	arrivals := float64(cur.Arrivals - prev.Arrivals)
	done := float64(cur.Done - prev.Done)
	var service float64
	if done > 0 {
		service = (cur.BusyTime - prev.BusyTime).Seconds() / done
	}
	n := int(math.Ceil(arrivals / dt * service * 1.25))
	switch {
	case cur.Waiting > 0:
		n = maxInt(n, cur.Replicas+1) // still behind: grow until it is not
	case cur.Busy == 0 && arrivals == 0:
		n = cur.Replicas - 1 // idle: shrink slowly
	}
	return minInt(maxInt(n, cur.Min), cur.Max)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
