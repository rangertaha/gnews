// SPDX-License-Identifier: MIT

package service

import (
	"testing"

	"github.com/rangertaha/newspaper/store"
)

func TestIdleBackoff(t *testing.T) {
	js := &jobState{job: Job{Name: "a", Site: "https://a.example", JobOptions: JobOptions{IdleBackoff: 8}}}
	idle, busy := &store.JobRun{New: 0}, &store.JobRun{New: 3}
	for i, want := range []int{1, 3, 7, 7} {
		js.idleRun(idle)
		if js.skip != want {
			t.Fatalf("after %d idle runs skip = %d, want %d", i+1, js.skip, want)
		}
	}
	js.idleRun(busy)
	if js.skip != 0 || js.idle != 0 {
		t.Errorf("a run with new links left skip %d idle %d", js.skip, js.idle)
	}
	// A failed run says nothing about the site having news.
	js.idleRun(&store.JobRun{Error: "timeout"})
	if js.skip != 0 {
		t.Error("a failed run counted as idle")
	}
	// idle_backoff 1 never skips.
	off := &jobState{job: Job{Name: "b", Site: "https://b.example", JobOptions: JobOptions{IdleBackoff: 1}}}
	off.idleRun(idle)
	off.idleRun(idle)
	if off.skip != 0 {
		t.Errorf("idle_backoff 1 skipped %d", off.skip)
	}
}

func TestScheduledSkipsIdleJob(t *testing.T) {
	cfg := testConfig(t, "  - {name: a, site: 'https://a.invalid', schedule: '@yearly'}")
	s, st := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	js, _ := s.job("a")
	js.skip = 1
	s.scheduled("a")
	if js.skip != 0 {
		t.Errorf("skip = %d after a skipped tick", js.skip)
	}
	if runs, _ := st.ListRuns("a", 10); len(runs) != 0 {
		t.Errorf("a skipped tick ran the job: %d runs", len(runs))
	}
}
