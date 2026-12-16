// SPDX-License-Identifier: MIT

package newspaper

import (
	"math/rand/v2"
	"net/url"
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

	mu    sync.Mutex
	hosts map[string]*hostSlot
}

type hostSlot struct {
	sem  chan struct{}
	mu   sync.Mutex
	next time.Time // earliest start of the next request
}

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
