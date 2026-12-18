// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

func TestHostOutagePausesAndRecovers(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  - {name: a, site: 'https://a.example', schedule: '@hourly'}"))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	const u = "https://a.example/2026/01/01/story"
	for range outageAfter - 1 {
		s.hostFailed(u, errTimeout{})
	}
	if _, down := s.hostDown(u); down {
		t.Fatal("down before outageAfter failures")
	}
	s.hostFailed(u, errors.New("parse: bad page")) // says nothing about the host
	if _, down := s.hostDown(u); down {
		t.Fatal("a non-transient error counted")
	}
	s.hostFailed(u, errTimeout{})
	until, down := s.hostDown(u)
	if !down || !until.Equal(now.Add(outageWait)) {
		t.Fatalf("down %v until %v", down, until)
	}
	// A link on a down host is put off without a request or an attempt.
	j := s.conf().Jobs[0]
	if _, _, err := s.fetchAndSave(context.Background(), j, newspaper.NewArticle(u)); !errors.Is(err, errHostDown) {
		t.Fatalf("fetch on a down host: %v", err)
	}
	f, _ := st.Failures([]string{u})
	if got := f[u]; got.Cause != "host_down" || got.Attempts != 0 || !got.NextAttempt.Equal(until) || got.GaveUp {
		t.Errorf("deferred failure %+v", got)
	}
	// A second outage in a row waits twice as long.
	now = until
	for range outageAfter {
		s.hostFailed(u, errTimeout{})
	}
	if until, _ := s.hostDown(u); !until.Equal(now.Add(2 * outageWait)) {
		t.Errorf("second outage until %v", until)
	}
	s.hostOK(u)
	if _, down := s.hostDown(u); down {
		t.Error("still down after a success")
	}
}

func TestSiteRetriedSoonAfterOutage(t *testing.T) {
	old := siteRetryWait
	siteRetryWait = 20 * time.Millisecond
	t.Cleanup(func() { siteRetryWait = old })
	var up atomic.Bool
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		if !up.Load() {
			http.Error(w, "down for maintenance", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`<html><body><p>Home</p></body></html>`))
	}))
	defer srv.Close()
	s, st := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: site, site: %q, schedule: '@daily', only_homepage: true}", srv.URL)))
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := s.RunNow("site"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for asked.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	up.Store(true)
	// The retry also reads robots.txt, sitemaps and feed paths: under -race
	// on a busy machine that alone can take seconds.
	deadline = time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := st.ListRuns("site", 10)
		if len(runs) > 0 && runs[0].Trigger == "retry" && runs[0].Error == "" && runs[0].FinishedAt != nil {
			if js, _ := s.job("site"); js.retries != 0 {
				t.Errorf("retries not reset: %d", js.retries)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	runs, _ := st.ListRuns("site", 10)
	t.Fatalf("no successful retry run; asked %d, runs %+v", asked.Load(), runs)
}

func TestFeedKeptThroughLongOutage(t *testing.T) {
	s, _ := newTestService(t, testConfig(t, "  - {name: a, site: 'https://a.example', schedule: '@hourly'}"))
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := &store.Feed{URL: "https://a.example/rss", Status: store.FeedActive}
	down := &newspaper.FeedResult{Status: http.StatusBadGateway}
	err := fmt.Errorf("feed: status 502")
	now := start
	for i := range 20 { // well past give_up_after errors, over ten days
		now = start.Add(time.Duration(i) * 12 * time.Hour)
		s.recordFeedCheck(f, down, err, now)
		if f.Status == store.FeedFailed {
			t.Fatalf("given up after %d errors over %v", f.Failures, now.Sub(start))
		}
		if wait := f.NextCheck.Sub(now); wait > 24*time.Hour {
			t.Fatalf("next check in %v; want at least daily", wait)
		}
	}
	s.recordFeedCheck(f, down, err, start.Add(31*24*time.Hour))
	if f.Status != store.FeedFailed {
		t.Error("want failed after give_up_after")
	}
	// A feed answering 404 (not an outage) still gives up after the count.
	g := &store.Feed{URL: "https://a.example/gone", Status: store.FeedActive, Checks: 3}
	for range 8 {
		s.recordFeedCheck(g, &newspaper.FeedResult{Status: 404}, errors.New("feed: status 404"), start)
	}
	if g.Status != store.FeedFailed {
		t.Error("want a 404 feed given up after give_up_after errors")
	}
}

func TestFreshBonus(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	got := func(ago time.Duration) float64 { return freshBonus(now.Add(-ago), now) }
	if b := got(0); b < 0.69 || b > 0.71 {
		t.Errorf("just listed %v", b)
	}
	if b := got(freshHalfLife); b < 0.39 || b > 0.41 {
		t.Errorf("one half-life %v", b)
	}
	if !(got(10*time.Minute) > got(time.Hour) && got(time.Hour) > got(12*time.Hour)) {
		t.Error("not decreasing with age")
	}
	if got(-time.Hour) != got(0) || got(49*time.Hour) != 0 || freshBonus(time.Time{}, now) != 0 {
		t.Error("future, old or undated")
	}
}
