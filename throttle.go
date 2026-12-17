// SPDX-License-Identifier: MIT

package newspaper

import (
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HostThrottle limits how hard the fetcher hits any one site: at most PerHost
// requests to a host at a time, and at least Delay between the start of one
// request to a host and the next. Set Config.Throttle to share one throttle
// between every fetch made with that Config and its clones, including the
// homepage, section, feed and article requests of a Source build.
type HostThrottle struct {
	PerHost int           // concurrent requests per host; <= 0 means 1
	Delay   time.Duration // minimum gap between request starts per host
	// Jitter adds a random wait of up to Jitter to each gap, so a site
	// does not see requests on a fixed beat.
	Jitter time.Duration
	// Adaptive spaces a host's requests further apart when it struggles
	// (see Observe): a 429 or 503 doubles its extra delay (or waits for
	// its Retry-After), slow answers add their own time over PerHost, and
	// healthy answers bring it back down to Delay.
	Adaptive bool

	mu    sync.Mutex
	hosts map[string]*hostSlot
}

type hostSlot struct {
	sem  chan struct{}
	mu   sync.Mutex
	next time.Time // earliest start of the next request

	extra time.Duration // added to the delay while the host struggles (Adaptive)
	lat   time.Duration // moving average of its response time
}

// Caps on the extra delay Observe adds: for a host asking to slow down
// (429, 503) and for one that is just slow.
const (
	maxBackoffDelay = 5 * time.Minute
	maxSlowDelay    = time.Minute
)

// NewHostThrottle returns a throttle allowing perHost concurrent requests to
// each host, spaced at least delay apart.
func NewHostThrottle(perHost int, delay time.Duration) *HostThrottle {
	return &HostThrottle{PerHost: perHost, Delay: delay}
}

// acquire blocks until a request to rawURL's host may start, and returns the
// function that releases the slot when the request is done.
func (t *HostThrottle) acquire(rawURL string) (release func()) {
	host := throttleHost(rawURL)
	if t == nil || host == "" {
		return func() {}
	}
	t.mu.Lock()
	if t.hosts == nil {
		t.hosts = map[string]*hostSlot{}
	}
	s, ok := t.hosts[host]
	if !ok {
		n := t.PerHost
		if n <= 0 {
			n = 1
		}
		s = &hostSlot{sem: make(chan struct{}, n)}
		t.hosts[host] = s
	}
	delay, jitter := t.Delay, t.Jitter
	t.mu.Unlock()
	s.sem <- struct{}{}
	s.mu.Lock()
	delay += s.extra
	s.mu.Unlock()
	if delay > 0 || jitter > 0 {
		s.mu.Lock()
		now := time.Now()
		start := s.next
		if start.Before(now) {
			start = now
		}
		s.next = start.Add(gap(delay, jitter))
		s.mu.Unlock()
		time.Sleep(time.Until(start))
	}
	return func() { <-s.sem }
}

// gap is the wait before a host's next request may start: delay plus up to
// jitter.
func gap(delay, jitter time.Duration) time.Duration {
	if jitter <= 0 {
		return delay
	}
	return delay + rand.N(jitter)
}

// Set changes the limits of a throttle in use: requests to a host at a
// time, and the gap between their starts plus up to jitter. Requests
// already waiting keep the limits they started with.
func (t *HostThrottle) Set(perHost int, delay, jitter time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if perHost != t.PerHost {
		// New slots with the new size; requests holding an old one
		// release it as before.
		t.hosts = nil
	}
	t.PerHost, t.Delay, t.Jitter = perHost, delay, jitter
}

// SetAdaptive turns Adaptive on or off on a throttle in use; off drops the
// extra delays hosts had built up.
func (t *HostThrottle) SetAdaptive(on bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Adaptive = on
	if !on {
		for _, s := range t.hosts {
			s.mu.Lock()
			s.extra, s.lat = 0, 0
			s.mu.Unlock()
		}
	}
}

// Free reports whether a request to rawURL's host could start now without
// waiting: fewer than PerHost requests to it in flight, and Delay since the
// last one started. A scheduler uses it to pick a site that is ready rather
// than queue behind a busy one; it reserves nothing.
func (t *HostThrottle) Free(rawURL string) bool {
	host := throttleHost(rawURL)
	if t == nil || host == "" {
		return true
	}
	t.mu.Lock()
	s, ok := t.hosts[host]
	t.mu.Unlock()
	if !ok {
		return true
	}
	if len(s.sem) >= cap(s.sem) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.next.After(time.Now())
}

// FreeAt is when a request to rawURL's host could start without waiting:
// now, or when its delay since the last start ends. ok is false while
// PerHost requests to it are in flight: it is free when one of them ends.
func (t *HostThrottle) FreeAt(rawURL string) (at time.Time, ok bool) {
	host := throttleHost(rawURL)
	if t == nil || host == "" {
		return time.Time{}, true
	}
	t.mu.Lock()
	s, found := t.hosts[host]
	t.mu.Unlock()
	if !found {
		return time.Time{}, true
	}
	if len(s.sem) >= cap(s.sem) {
		return time.Time{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next, true
}

// Observe tells an Adaptive throttle how a request to rawURL's host went:
// its HTTP status (0 when none came back), how long it took and the
// Retry-After the server sent (0 for none).
//
//   - 429 or 503: the extra delay doubles, to at least 1 s (or Delay) and
//     to Retry-After, up to 5 minutes, and the next request waits for it.
//   - Any other 5xx, or no answer: it grows by half, to at least Delay.
//   - An answer: the target is the host's average response time over
//     PerHost (a host taking 4 s with 2 at a time gets one request every
//     2 s), less Delay; the extra delay moves halfway to it, never below.
func (t *HostThrottle) Observe(rawURL string, status int, took, retryAfter time.Duration) {
	host := throttleHost(rawURL)
	if t == nil || host == "" {
		return
	}
	t.mu.Lock()
	s, ok := t.hosts[host]
	delay, perHost, on := t.Delay, max(t.PerHost, 1), t.Adaptive
	t.mu.Unlock()
	if !ok || !on {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable:
		s.extra = min(max(2*s.extra, delay, time.Second, retryAfter), maxBackoffDelay)
		if next := time.Now().Add(s.extra); s.next.Before(next) {
			s.next = next
		}
	case status == 0 || status >= 500:
		s.extra = min(max(s.extra*3/2, delay), maxSlowDelay)
	default:
		if s.lat == 0 {
			s.lat = took
		} else {
			s.lat = (s.lat*7 + took*3) / 10
		}
		target := min(max(s.lat/time.Duration(perHost)-delay, 0), maxSlowDelay)
		s.extra = max(target, (s.extra+target)/2)
		if s.extra < 10*time.Millisecond {
			s.extra = 0
		}
	}
}

// ParseRetryAfter reads a Retry-After header: seconds or an HTTP date;
// 0 when absent or unreadable.
func ParseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}

// ThrottleHost is the key HostThrottle limits requests by: rawURL's host,
// lowercased, without "www.". Empty for a URL that is not http(s).
func ThrottleHost(rawURL string) string { return throttleHost(rawURL) }

func throttleHost(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
