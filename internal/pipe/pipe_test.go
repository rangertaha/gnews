// SPDX-License-Identifier: MIT

package pipe

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStageLimitsReplicas(t *testing.T) {
	s := NewStage("cpu", 2, 2)
	var now, peak atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_ = s.Do(context.Background(), func() {
				n := now.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				now.Add(-1)
			})
		})
	}
	wg.Wait()
	if p := peak.Load(); p != 2 {
		t.Errorf("ran %d at once, want 2", p)
	}
	if st := s.Stats(); st.Arrivals != 10 || st.Done != 10 || st.Busy != 0 || st.Waiting != 0 {
		t.Errorf("stats %+v", st)
	}
}

func TestStageGrowsWhileRunning(t *testing.T) {
	s := NewStage("io", 1, 8)
	block := make(chan struct{})
	started := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_ = s.Do(context.Background(), func() { started <- struct{}{}; <-block })
		})
	}
	<-started
	s.SetReplicas(4) // the waiting three start at once
	for range 3 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("a resize did not start waiting work")
		}
	}
	close(block)
	wg.Wait()
}

func TestStageCancelledWhileWaiting(t *testing.T) {
	s := NewStage("one", 1, 1)
	block := make(chan struct{})
	go func() { _ = s.Do(context.Background(), func() { <-block }) }()
	for s.Stats().Busy == 0 {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	if err := s.Do(ctx, func() { ran = true }); err == nil || ran {
		t.Errorf("err %v ran %v", err, ran)
	}
	if st := s.Stats(); st.Waiting != 0 {
		t.Errorf("waiting %d", st.Waiting)
	}
	close(block)
}

func TestWant(t *testing.T) {
	prev := Stats{Replicas: 2, Min: 1, Max: 64}
	// 100 a second at 0.1 s each: 10 busy on average, 13 with headroom.
	cur := Stats{Replicas: 2, Min: 1, Max: 64, Arrivals: 100, Done: 100, BusyTime: 10 * time.Second}
	if n := Want(cur, prev, 1); n != 13 {
		t.Errorf("want %d, want 13", n)
	}
	cur.Waiting = 5
	cur.Replicas = 20
	if n := Want(cur, prev, 1); n != 21 {
		t.Errorf("behind: %d, want 21", n)
	}
	idle := Stats{Replicas: 5, Min: 1, Max: 64}
	if n := Want(idle, idle, 1); n != 4 {
		t.Errorf("idle: %d, want 4", n)
	}
}

func TestControllerBudget(t *testing.T) {
	a, b := NewStage("a", 1, 100), NewStage("b", 1, 100)
	c := &Controller{Stages: []*Stage{a, b}, Budget: func() int { return 10 }}
	t0 := time.Now()
	c.Step(t0)
	// Both fall behind with work waiting, and keep growing: the budget
	// holds the total.
	for i := range 40 {
		a.mu.Lock()
		a.waiting, a.arrivals = 1, a.arrivals+50
		a.mu.Unlock()
		b.mu.Lock()
		b.waiting, b.arrivals = 1, b.arrivals+50
		b.mu.Unlock()
		c.Step(t0.Add(time.Duration(i+1) * time.Second))
	}
	if n := a.Stats().Replicas + b.Stats().Replicas; n > 10 {
		t.Errorf("%d replicas over a budget of 10", n)
	}
}

func TestFan(t *testing.T) {
	var n atomic.Int32
	Fan(func() { n.Add(1) }, func() { n.Add(2) }, func() { n.Add(4) })
	if n.Load() != 7 {
		t.Errorf("n %d", n.Load())
	}
}

// A stage that waits is left out of the budget: with the budget at one, a
// backed-up waiting stage still grows while the CPU stage is held.
func TestControllerBudgetSkipsWaits(t *testing.T) {
	cpu, db := NewStage("cpu", 1, 100), NewStage("db", 1, 16)
	db.Waits = true
	c := &Controller{Stages: []*Stage{cpu, db}, Budget: func() int { return 1 }}
	t0 := time.Now()
	c.Step(t0)
	for i := range 40 {
		for _, s := range []*Stage{cpu, db} {
			s.mu.Lock()
			s.waiting, s.arrivals = 1, s.arrivals+50
			s.mu.Unlock()
		}
		c.Step(t0.Add(time.Duration(i+1) * time.Second))
	}
	if n := cpu.Stats().Replicas; n != 1 {
		t.Errorf("cpu stage: %d replicas over a budget of 1", n)
	}
	if n := db.Stats().Replicas; n != 16 {
		t.Errorf("waiting stage: %d replicas, want its max 16", n)
	}
}
