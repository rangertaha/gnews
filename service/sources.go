// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rangertaha/newspaper/store"
)

// sourceJobPrefix names the jobs of sources with their own schedule:
// "source:example.com". Configured job names cannot contain ":".
const sourceJobPrefix = "source:"

// job returns the named job.
func (s *Service) job(name string) (*jobState, bool) {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	js, ok := s.jobs[name]
	return js, ok
}

// jobOrder lists the jobs: the configured ones in order, the sources job,
// then the sources with their own schedule by domain.
func (s *Service) jobOrder() []Job {
	jobs := slices.Clone(s.conf().Jobs)
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	if js, ok := s.jobs[SourcesJob]; ok {
		jobs = append(jobs, js.job)
	}
	var own []Job
	for name, js := range s.jobs {
		if strings.HasPrefix(name, sourceJobPrefix) {
			own = append(own, js.job)
		}
	}
	slices.SortFunc(own, func(a, b Job) int { return strings.Compare(a.Name, b.Name) })
	return append(jobs, own...)
}

// syncSourceJobs gives each active source with its own schedule a job, and
// removes the jobs of the others. A run in progress finishes.
func (s *Service) syncSourceJobs() error {
	sources, err := s.store.ListNewsSources(store.SourceActive)
	if err != nil {
		return err
	}
	want := map[string]Job{}
	for _, src := range sources {
		if src.Schedule == "" {
			continue
		}
		j := Job{Name: sourceJobPrefix + src.Domain, Schedule: src.Schedule, Site: src.URL, source: src.Domain,
			JobOptions: JobOptions{Limit: s.conf().Sources.Limit}}
		s.conf().jobDefaults(&j)
		want[j.Name] = j
	}
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	for name, js := range s.jobs {
		if !strings.HasPrefix(name, sourceJobPrefix) {
			continue
		}
		if w, ok := want[name]; ok && w.Schedule == js.job.Schedule && w.Site == js.job.Site {
			delete(want, name) // unchanged
			continue
		}
		s.cron.Remove(js.entry)
		delete(s.jobs, name)
	}
	for name, j := range want {
		name := name
		id, err := s.cron.AddFunc(j.Schedule, func() { s.scheduled(name) })
		if err != nil {
			s.log.Error("bad source schedule", "job", name, "schedule", j.Schedule, "err", err)
			continue
		}
		s.jobs[name] = &jobState{job: j, entry: id}
	}
	return nil
}

// checkSchedule checks a source's own schedule: "" for the shared one.
func checkSchedule(schedule string) error {
	if schedule == "" {
		return nil
	}
	if _, err := cronParser.Parse(schedule); err != nil {
		return fmt.Errorf("%w: schedule %q: %w", ErrInvalidRequest, schedule, err)
	}
	return nil
}

// AddSource adds a news site to crawl, by its home page, any URL on it or
// its domain, on its own schedule or ("") the shared one. A known source is
// made active.
func (s *Service) AddSource(rawURL, name, schedule string) (*store.NewsSource, error) {
	if err := checkSchedule(schedule); err != nil {
		return nil, err
	}
	if !strings.Contains(rawURL, ".") {
		return nil, fmt.Errorf("%w: %q is not a site's URL or domain", ErrInvalidRequest, rawURL)
	}
	src, err := s.store.AddNewsSource(rawURL, name, s.now())
	if err != nil {
		return nil, err
	}
	if src, err = s.store.SetNewsSourceSchedule(src.Domain, schedule); err != nil {
		return nil, err
	}
	if err := s.syncSourceJobs(); err != nil {
		return src, err
	}
	if src.Status == store.SourceActive && schedule == "" {
		s.wakeSources("added")
	}
	return src, nil
}

// UpdateSource changes a source's status and schedule; nil leaves either
// as it is.
func (s *Service) UpdateSource(domain string, status, schedule *string) (*store.NewsSource, error) {
	if status == nil && schedule == nil {
		return nil, fmt.Errorf("%w: give a status or a schedule", ErrInvalidRequest)
	}
	var src *store.NewsSource
	var err error
	if schedule != nil {
		if err := checkSchedule(*schedule); err != nil {
			return nil, err
		}
		if src, err = s.store.SetNewsSourceSchedule(domain, *schedule); err != nil {
			return nil, err
		}
	}
	if status != nil {
		if src, err = s.store.SetNewsSourceStatus(domain, *status); err != nil {
			return nil, err
		}
	}
	return src, s.syncSourceJobs()
}

// RejectSource marks a site not valid; see store.RejectNewsSource. It
// returns the site and the articles deleted.
func (s *Service) RejectSource(domain, reason string, purge bool) (*store.NewsSource, int, error) {
	src, n, err := s.store.RejectNewsSource(domain, reason, purge, s.now())
	if err != nil {
		return nil, n, err
	}
	if n > 0 {
		s.log.Info("rejected site purged", "site", src.Domain, "articles", n)
	}
	return src, n, s.syncSourceJobs()
}

// DeleteSource forgets a source; its saved articles stay.
func (s *Service) DeleteSource(domain string) error {
	if err := s.store.DeleteNewsSource(domain); err != nil {
		return err
	}
	return s.syncSourceJobs()
}

// maxImport caps the sites one import call may carry.
const maxImport = 50000

// ImportSources adds a list of news sites as candidates: listed, not
// crawled until approved. Known sites are left as they are.
func (s *Service) ImportSources(seeds []store.SourceSeed, approve bool) (added, existing, invalid int, err error) {
	if len(seeds) > maxImport {
		return 0, 0, 0, fmt.Errorf("%w: at most %d sites per import", ErrInvalidRequest, maxImport)
	}
	added, existing, invalid, err = s.store.ImportNewsSources(seeds, s.now(), approve)
	if err == nil {
		s.log.Info("sources imported", "added", added, "existing", existing, "invalid", invalid, "approved", approve)
		if approve && added > 0 {
			s.wakeSources("imported")
		}
	}
	return added, existing, invalid, err
}

// wakeSources starts a sources run now, when new active sites arrive, rather
// than leaving them for the next scheduled one. A run in progress, or a
// service not started, is left alone.
func (s *Service) wakeSources(trigger string) {
	select { // new sites to look at first
	case s.probeWake <- struct{}{}:
	default:
	}
	s.jobsMu.Lock()
	started := s.started
	s.jobsMu.Unlock()
	if !started {
		return
	}
	if err := s.start(SourcesJob, trigger); err != nil && !errors.Is(err, ErrJobRunning) && !errors.Is(err, ErrNoSuchJob) {
		s.log.Debug("cannot start the sources job", "err", err)
	}
}
