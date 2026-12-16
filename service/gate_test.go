// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"testing"
	"time"
)

func TestPriorityGate(t *testing.T) {
	g := &priorityGate{maxWait: 300 * time.Millisecond, tick: 5 * time.Millisecond}
	// Nothing watched waiting: no wait.
	start := time.Now()
	g.wait(context.Background())
	if d := time.Since(start); d > 20*time.Millisecond {
		t.Errorf("waited %v with nothing watched", d)
	}
	// Watched links waiting: held until they are fetched.
	g.add(2)
	go func() {
		time.Sleep(40 * time.Millisecond)
		g.add(-2)
	}()
	start = time.Now()
	g.wait(context.Background())
	if d := time.Since(start); d < 30*time.Millisecond || d > 200*time.Millisecond {
		t.Errorf("waited %v, want about 40ms", d)
	}
	// Never more than maxWait.
	g.add(1)
	start = time.Now()
	g.wait(context.Background())
	if d := time.Since(start); d < 250*time.Millisecond || d > 600*time.Millisecond {
		t.Errorf("waited %v, want about maxWait", d)
	}
	// A nil gate never waits.
	var none *priorityGate
	none.wait(context.Background())
}
