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
