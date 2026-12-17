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

func TestAdaptiveThrottle(t *testing.T) {
	th := NewHostThrottle(2, 100*time.Millisecond)
	th.Adaptive = true
	u := "https://slow.example/a"
	th.acquire(u)() // creates the host's slot
	extra := func() time.Duration {
		s := th.hosts["slow.example"]
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.extra
	}
	th.Observe(u, 429, 0, 0)
	if got := extra(); got != time.Second {
		t.Fatalf("after a 429: extra %v, want 1s", got)
	}
	th.Observe(u, 503, 0, 30*time.Second)
	if got := extra(); got != 30*time.Second {
		t.Fatalf("Retry-After 30s: extra %v", got)
	}
	for range 40 { // fast answers bring it back down
		th.Observe(u, 200, 50*time.Millisecond, 0)
	}
	if got := extra(); got != 0 {
		t.Errorf("after fast answers: extra %v, want 0", got)
	}
	for range 40 { // 4 s answers with 2 at a time: one every 2 s
		th.Observe(u, 200, 4*time.Second, 0)
	}
	if got := extra(); got < 1800*time.Millisecond || got > 2*time.Second {
		t.Errorf("slow host: extra %v, want about 1.9s", got)
	}
	th.SetAdaptive(false)
	th.Observe(u, 429, 0, 0)
	if got := extra(); got != 0 {
		t.Errorf("adaptive off: extra %v", got)
	}
	if d := ParseRetryAfter("120", time.Now()); d != 2*time.Minute {
		t.Errorf("ParseRetryAfter = %v", d)
	}
}

func TestThrottleFreeAt(t *testing.T) {
	th := NewHostThrottle(1, time.Hour)
	if _, ok := th.FreeAt("https://a.example/x"); !ok {
		t.Fatal("unseen host: not free")
	}
	release := th.acquire("https://a.example/x")
	if _, ok := th.FreeAt("https://a.example/y"); ok {
		t.Error("host at its limit: reported free")
	}
	release()
	at, ok := th.FreeAt("https://a.example/y")
	if !ok || time.Until(at) < 50*time.Minute {
		t.Errorf("after one request: free at %v (ok %v), want about an hour from now", at, ok)
	}
	var nilT *HostThrottle
	if _, ok := nilT.FreeAt("https://a.example/"); !ok {
		t.Error("nil throttle: not free")
	}
}
