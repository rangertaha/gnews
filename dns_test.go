// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The resolver keeps answers, IPv4 first, and names that do not exist,
// and asks once per name.
func TestResolverCaches(t *testing.T) {
	var calls atomic.Int32
	r := newResolver(func(_ context.Context, host string) ([]string, error) {
		calls.Add(1)
		if host == "gone.example" {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return []string{"2001:db8::1", "192.0.2.1"}, nil
	})
	ctx := context.Background()
	for range 3 {
		ips, err := r.resolve(ctx, "news.example")
		if err != nil || len(ips) != 2 || ips[0] != "192.0.2.1" {
			t.Fatalf("resolve = %v %v, want IPv4 first", ips, err)
		}
		if _, err := r.resolve(ctx, "gone.example"); err == nil {
			t.Fatal("a name that does not exist resolved")
		}
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("lookups = %d, want 2 (one per name)", n)
	}
	if st := r.stats; st.Answers != 1 || st.NoName != 1 || st.Cached != 4 {
		t.Errorf("stats = %+v, want 1 answer, 1 no-name, 4 cached", st)
	}
}

// Lookups in flight stay under the limit, which halves when the resolver
// fails and grows back while it answers.
func TestResolverAdapts(t *testing.T) {
	var active, peak atomic.Int32
	failing := atomic.Bool{}
	r := newResolver(func(ctx context.Context, host string) ([]string, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(2 * time.Millisecond)
		if failing.Load() {
			return nil, &net.DNSError{Err: "i/o timeout", Name: host, IsTimeout: true}
		}
		return []string{"192.0.2.1"}, nil
	})
	run := func(prefix string, n int) {
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				_, _ = r.resolve(context.Background(), prefix+string(rune('a'+i%26))+string(rune('a'+i/26))+".example")
			})
		}
		wg.Wait()
	}
	run("ok", 300)
	if p := peak.Load(); p > 70 { // 64, grown by 1/limit per answer: ~4.7 for 300
		t.Errorf("peak lookups at once = %d, over the limit", p)
	}
	failing.Store(true)
	for i := range 6 { // failures in successive rounds: each one cuts
		_, _ = r.resolve(context.Background(), "bad"+string(rune('a'+i))+".example")
	}
	r.mu.Lock()
	low := r.limit
	r.mu.Unlock()
	if low > 8 {
		t.Errorf("limit after the resolver failed = %.1f, want it cut toward %d", low, minLookups)
	}
	failing.Store(false)
	run("back", 400)
	r.mu.Lock()
	back := r.limit
	r.mu.Unlock()
	if back <= low {
		t.Errorf("limit did not grow back while answers came: %.1f", back)
	}
	// A failed lookup is not kept: asked again, it can succeed.
	if _, err := r.resolve(context.Background(), "bada.example"); err != nil {
		t.Errorf("a name whose lookup failed stays failed: %v", err)
	}
}

func TestResolverDial(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	r := newResolver(func(_ context.Context, host string) ([]string, error) {
		if host == "gone.example" {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return []string{"127.0.0.2", "127.0.0.1"}, nil // the first refuses: the next is tried
	})
	c, err := r.dial(context.Background(), "tcp", "site.example:"+port)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = c.Close()
	_, err = r.dial(context.Background(), "tcp", "gone.example:"+port)
	var de *net.DNSError
	if !errors.As(err, &de) || !de.IsNotFound {
		t.Errorf("dial a name that does not exist: %v, want a DNS not-found error", err)
	}
}

// Lookups failing together cut the limit once, not once each: 30 lookups
// in flight that all time out halve 64 to 32, not to the floor.
func TestResolverCutsOncePerRound(t *testing.T) {
	release := make(chan struct{})
	var started sync.WaitGroup
	r := newResolver(func(ctx context.Context, host string) ([]string, error) {
		started.Done()
		<-release
		return nil, &net.DNSError{Err: "i/o timeout", Name: host, IsTimeout: true}
	})
	var wg sync.WaitGroup
	started.Add(30)
	for i := range 30 {
		wg.Go(func() {
			_, _ = r.resolve(context.Background(), string(rune('a'+i%26))+string(rune('a'+i/26))+".example")
		})
	}
	started.Wait()
	close(release)
	wg.Wait()
	if r.limit != 32 {
		t.Errorf("limit after 30 failures in one round = %.1f, want 32", r.limit)
	}
}
