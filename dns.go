// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
)

// The fetches share one resolver. A crawl of thousands of sites asks for
// thousands of names at once, and a home router's resolver answers that
// with timeouts and SERVFAIL, so live sites look dead. The resolver keeps
// a number of lookups in flight sized like a TCP window: it halves when
// the resolver fails (not the name: a timeout or SERVFAIL), at most once for
// the lookups that were in flight together, and grows by one per window of
// answers, between minLookups and maxLookups. Answers are
// kept for dnsTTL, names that do not exist too, so a site's sections,
// feeds and articles cost one lookup.

const (
	minLookups = 4
	maxLookups = 256
	dnsTTL     = 5 * time.Minute
)

type dnsEntry struct {
	ips []string
	err error // a name that does not exist
	at  time.Time
}

type resolver struct {
	lookup func(ctx context.Context, host string) ([]string, error)
	dialer *net.Dialer

	mu     sync.Mutex
	stats  DNSStats
	limit  float64 // lookups at once
	cuts   int     // times the limit was cut: a failure cuts it once per round
	active int
	free   chan struct{} // closed and replaced when a lookup ends
	cache  map[string]dnsEntry
}

func newResolver(lookup func(ctx context.Context, host string) ([]string, error)) *resolver {
	return &resolver{lookup: lookup, dialer: &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second},
		limit: 64, free: make(chan struct{}), cache: map[string]dnsEntry{}}
}

// sharedResolver serves every fetch of the process.
var sharedResolver = newResolver(net.DefaultResolver.LookupHost)

// resolve returns host's addresses, IPv4 first, from the cache or one
// lookup taken in turn.
func (r *resolver) resolve(ctx context.Context, host string) ([]string, error) {
	key := strings.ToLower(host)
	r.mu.Lock()
	for {
		if e, ok := r.cache[key]; ok && time.Since(e.at) < dnsTTL {
			r.stats.Cached++
			r.mu.Unlock()
			return e.ips, e.err
		}
		if float64(r.active) < r.limit {
			break
		}
		free := r.free
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-free:
		}
		r.mu.Lock()
	}
	r.active++
	round := r.cuts
	r.mu.Unlock()

	ips, err := r.lookup(ctx, host)
	slices.SortStableFunc(ips, func(a, b string) int { // IPv4 first: many hosts have no IPv6 route
		return boolCmp(strings.Contains(a, ":"), strings.Contains(b, ":"))
	})

	r.mu.Lock()
	r.active--
	var de *net.DNSError
	switch {
	case err == nil:
		r.stats.Answers++
		r.cache[key] = dnsEntry{ips: ips, at: time.Now()}
		r.limit = min(r.limit+1/r.limit, maxLookups)
	case errors.As(err, &de) && de.IsNotFound:
		r.stats.NoName++
		r.cache[key] = dnsEntry{err: err, at: time.Now()}
		r.limit = min(r.limit+1/r.limit, maxLookups) // the resolver answered
	case ctx.Err() == nil: // the resolver failed: ask less at once
		r.stats.ResolverFailures++
		// Once per round, as TCP does: lookups sent before the last cut
		// failing too say nothing new.
		if round == r.cuts {
			r.limit = max(r.limit/2, minLookups)
			r.cuts++
		}
	}
	if len(r.cache) > 100000 { // a very long crawl: start over
		clear(r.cache)
	}
	close(r.free)
	r.free = make(chan struct{})
	r.mu.Unlock()
	return ips, err
}

// DNSStats counts the shared resolver's lookups since the process
// started: Answers and NoName are answers from the resolver (a name that
// does not exist is one), ResolverFailures are lookups it failed (timeout,
// SERVFAIL), Cached are lookups served from the cache, and Window is how
// many lookups it may have in flight now.
type DNSStats struct {
	Answers, NoName, ResolverFailures, Cached uint64
	Window                                    float64
}

// ResolverStats reports the shared resolver's counts.
func ResolverStats() DNSStats {
	r := sharedResolver
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.stats
	st.Window = r.limit
	return st
}

// dial connects to addr, resolving its host through the shared resolver
// and trying its addresses in turn.
// dialTimeout is one address's connect time: a live server answers a
// connect in well under a second, and a dead one would otherwise hold a
// download slot 15 s for each of its addresses.
const dialTimeout = 5 * time.Second

// maxDialIPs is how many of a host's addresses a connect tries.
const maxDialIPs = 3

func (r *resolver) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) != nil {
		return r.dialer.DialContext(ctx, network, addr)
	}
	ips, err := r.resolve(ctx, host)
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: network, Err: err}
	}
	var first error
	if len(ips) > maxDialIPs {
		ips = ips[:maxDialIPs]
	}
	for _, ip := range ips {
		c, err := r.dialer.DialContext(ctx, network, net.JoinHostPort(ip, port))
		if err == nil {
			return c, nil
		}
		if first == nil {
			first = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	if first == nil {
		first = &net.OpError{Op: "dial", Net: network, Err: &net.DNSError{Err: "no addresses", Name: host, IsNotFound: true}}
	}
	return nil, first
}

func boolCmp(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
