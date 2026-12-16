// SPDX-License-Identifier: MIT

package newspaper

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHostThrottleSpacesRequests(t *testing.T) {
	th := NewHostThrottle(4, 40*time.Millisecond)
	start := time.Now()
	for range 3 {
		th.acquire("https://www.example.com/a")()
	}
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Errorf("three requests took %v, want at least two delays", d)
	}
	// Another host is not held up by the first.
	start = time.Now()
	th.acquire("https://other.example/a")()
	if d := time.Since(start); d > 20*time.Millisecond {
		t.Errorf("other host waited %v", d)
	}
}

func TestHostThrottleLimitsConcurrency(t *testing.T) {
	th := NewHostThrottle(2, 0)
	var cur, peak atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			release := th.acquire("https://example.com/x")
			n := cur.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			cur.Add(-1)
			release()
		})
	}
	wg.Wait()
	if p := peak.Load(); p != 2 {
		t.Errorf("peak concurrency %d, want 2", p)
	}
}

func TestHostThrottleNilAndFiles(t *testing.T) {
	var th *HostThrottle
	th.acquire("https://example.com")() // nil throttle: no-op
	NewHostThrottle(1, time.Hour).acquire("file:///tmp/x")()
}

// Free tells a scheduler whether a host would make a request wait.
func TestHostThrottleFree(t *testing.T) {
	th := NewHostThrottle(1, 50*time.Millisecond)
	u := "https://www.example.com/a"
	if !th.Free(u) {
		t.Fatal("an unseen host is not free")
	}
	release := th.acquire(u)
	if th.Free("https://example.com/b") {
		t.Error("a host with its one slot taken is free")
	}
	release()
	if th.Free(u) {
		t.Error("free before the delay has passed")
	}
	time.Sleep(60 * time.Millisecond)
	if !th.Free(u) {
		t.Error("not free after the delay")
	}
	if !th.Free("https://other.example.org/") || !(*HostThrottle)(nil).Free(u) {
		t.Error("other hosts and a nil throttle are always free")
	}
}

func TestHostThrottleJitter(t *testing.T) {
	th := NewHostThrottle(1, 100*time.Millisecond)
	if gap(th.Delay, th.Jitter) != 100*time.Millisecond {
		t.Fatal("no jitter: want the fixed delay")
	}
	th.Jitter = 50 * time.Millisecond
	seen := map[time.Duration]bool{}
	for range 200 {
		g := gap(th.Delay, th.Jitter)
		if g < th.Delay || g >= th.Delay+th.Jitter {
			t.Fatalf("gap %v outside [%v, %v)", g, th.Delay, th.Delay+th.Jitter)
		}
		seen[g] = true
	}
	if len(seen) < 50 {
		t.Errorf("only %d distinct gaps in 200", len(seen))
	}
}
