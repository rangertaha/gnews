// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/rangertaha/newspaper/store"
)

// Sites go down for minutes at a time: a deploy, an overloaded origin, a
// CDN hiccup. The service rides these out instead of burning retries on a
// dead host or waiting hours for a job's next run:
//
//   - outageAfter transient failures in a row (timeouts, connection
//     errors, 5xx, 429) mark a host down for outageWait, doubled for each
//     outage in a row, up to outageMax. Its queued links are put off until
//     then, without a request and without using up their retries.
//   - A site job whose start page fails that way runs again after
//     siteRetryWait, doubled each time, up to siteRetries times, instead
//     of waiting for its next scheduled run.
//
// Any success clears the host. Outages and recoveries are logged and
// counted, never notified.
const (
	outageAfter = 3
	outageWait  = time.Minute
	outageMax   = 30 * time.Minute
	siteRetries = 5
)

// siteRetryWait is the first wait before a site job runs again (a variable
// for tests).
var siteRetryWait = time.Minute

// errHostDown is returned for a link not fetched because its host is down.
var errHostDown = errors.New("host is down; trying again later")

type hostHealth struct {
	fails     int       // transient failures in a row
	outages   int       // outages in a row, for the backoff
	downUntil time.Time // zero when up
}

type outages struct {
	mu    sync.Mutex
	hosts map[string]*hostHealth
}

// hostDown reports whether rawURL's host is down, and until when.
func (s *Service) hostDown(rawURL string) (time.Time, bool) {
	s.outages.mu.Lock()
	defer s.outages.mu.Unlock()
	h := s.outages.hosts[host(rawURL)]
	if h == nil || !s.now().Before(h.downUntil) {
		return time.Time{}, false
	}
	return h.downUntil, true
}

// hostFailed counts a failed request to rawURL's host; one that is not
// transient says nothing about the host being up.
func (s *Service) hostFailed(rawURL string, err error) {
	if !outageError(err) {
		return
	}
	name := host(rawURL)
	if name == "" {
		return
	}
	s.outages.mu.Lock()
	defer s.outages.mu.Unlock()
	if s.outages.hosts == nil {
		s.outages.hosts = map[string]*hostHealth{}
	}
	h := s.outages.hosts[name]
	if h == nil {
		h = &hostHealth{}
		s.outages.hosts[name] = h
	}
	now := s.now()
	if now.Before(h.downUntil) {
		return // already down
	}
	if h.fails++; h.fails < outageAfter {
		return
	}
	h.fails = 0
	h.outages++
	wait := min(outageWait<<min(h.outages-1, 10), outageMax)
	h.downUntil = now.Add(wait)
	s.metrics.outages.Inc()
	s.log.Warn("site seems down; pausing it", "host", name, "cause", cause(err), "until", h.downUntil, "outages_in_a_row", h.outages)
}

// hostOK clears rawURL's host after a request to it worked.
func (s *Service) hostOK(rawURL string) {
	name := host(rawURL)
	s.outages.mu.Lock()
	defer s.outages.mu.Unlock()
	h := s.outages.hosts[name]
	if h == nil {
		return
	}
	if h.outages > 0 {
		s.log.Info("site is back", "host", name)
	}
	delete(s.outages.hosts, name)
}

// outageError reports whether err looks like the site being down rather
// than the page being wrong.
func outageError(err error) bool {
	return err != nil && transient(err)
}

// startPageOutage reports whether a site's start page failing with err may
// be a passing outage: what fails an article for good (a 404) does not mean
// the whole site is gone.
func startPageOutage(err error) bool {
	switch c := cause(err); {
	case transient(err):
		return true
	case c == "http_404", c == "http_410", strings.HasPrefix(c, "http_5"):
		return true
	}
	return false
}

// deferForOutage records that a link was put off because its host is down,
// to be tried once the host is due back. It does not count as an attempt.
func (s *Service) deferForOutage(j Job, rawURL string, until time.Time) {
	prev, _ := s.store.Failures([]string{rawURL})
	f, ok := prev[rawURL]
	if !ok {
		f = store.FetchFailure{URL: rawURL, Host: host(rawURL), Job: j.Name}
	}
	f.Cause, f.LastError = "host_down", errHostDown.Error()
	now := s.now().UTC()
	f.UpdatedAt = now
	if f.FailingSince == nil {
		f.FailingSince = &now
	}
	f.GaveUp = s.outageOver(*f.FailingSince, now)
	f.NextAttempt = until.UTC()
	if err := s.store.RecordFailure(&f); err != nil {
		s.log.Warn("cannot record failure", "url", rawURL, "err", err)
	}
}

// retrySiteSoon runs j again shortly after its start page failed with what
// may be a passing outage, up to siteRetries times in a row. It reports
// whether a retry was set.
func (s *Service) retrySiteSoon(j Job, err error) bool {
	js, ok := s.job(j.Name)
	if !ok || !startPageOutage(err) {
		return false
	}
	js.mu.Lock()
	if js.retries >= siteRetries {
		js.mu.Unlock()
		return false
	}
	js.retries++
	wait := siteRetryWait << (js.retries - 1)
	n := js.retries
	js.mu.Unlock()
	s.log.Info("site start page failed; trying again soon", "job", j.Name, "cause", cause(err), "in", wait.String(), "retry", n)
	var retry func()
	retry = func() {
		if s.runCtx.Err() != nil {
			return
		}
		switch err := s.start(j.Name, "retry"); {
		case errors.Is(err, ErrJobRunning):
			// The run that failed (or another) is still finishing: the
			// retry was set up from inside it. Try again after the same
			// wait rather than lose it.
			time.AfterFunc(wait, retry)
		case err != nil:
			s.log.Debug("site retry not started", "job", j.Name, "err", err)
		}
	}
	time.AfterFunc(wait, retry)
	return true
}

// outageOver reports whether, at now, something failing since since has
// been down longer than Retry.GiveUpAfter.
func (s *Service) outageOver(since, now time.Time) bool {
	limit := s.conf().Retry.GiveUpAfter
	return limit != DurationOff && now.Sub(since) >= limit.D()
}

// siteWorked resets j's run of start-page retries.
func (s *Service) siteWorked(j Job) {
	if js, ok := s.job(j.Name); ok {
		js.mu.Lock()
		js.retries = 0
		js.mu.Unlock()
	}
}
