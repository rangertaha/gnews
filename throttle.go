// SPDX-License-Identifier: MIT

package newspaper

import (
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
	t.mu.Unlock()

	s.sem <- struct{}{}
	if t.Delay > 0 {
		s.mu.Lock()
		now := time.Now()
		start := s.next
		if start.Before(now) {
			start = now
		}
		s.next = start.Add(t.Delay)
		s.mu.Unlock()
		time.Sleep(time.Until(start))
	}
	return func() { <-s.sem }
}

func throttleHost(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
