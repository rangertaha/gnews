// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/store"
)

// ErrJobRunning is returned when a job is asked to run while it already is.
var ErrJobRunning = errors.New("job is already running")

// ErrNoSuchJob is returned for a job name the configuration does not have.
var ErrNoSuchJob = errors.New("no such job")

// Service schedules and runs the configured jobs.
type Service struct {
	probeWake chan struct{} // new sites to probe (see probeLoop)
	// frontier is the one queue of article downloads, shared by every
	// running crawl.
	frontier *frontier
	load     *governor // backs off when the machine is short of memory or CPU
	outages  outages   // hosts that are down for now
	tracer   *tracer   // nil: no tracing

	watchMu sync.RWMutex
	watches []Watch                // in force: the configuration file's and clients' (see watchList)
	config  atomic.Pointer[Config] // in force; swapped whole by UpdateConfig (see conf)

	configMu   sync.Mutex // serializes configuration changes
	configFile string     // the file the configuration came from ("" when none)
	configText string     // its text: the defaults overrides apply to
	bootConfig *Config    // as the service started, for restart-only settings
	asked      *Config    // as last asked for, restart-only settings included
	started    bool       // Start has run (under jobsMu)
	store      *store.Store
	links      *learn.LinkModel // which links give wanted articles, learned from crawls
	general    *learn.LinkModel // the same from features naming no site: what can ship in the binary

	bodyMu   sync.Mutex
	body     *learn.Model // the body model the service trained; nil for the shipped one
	bodyInfo struct {
		at            time.Time
		pages         int64   // labelled pages it was trained on
		f1, shippedF1 float64 // text F1 on held-out labelled pages
		labels        int64   // labelled pages when it was trained
	}
	bodyExt newspaper.ContentExtractor // the retrained model's extractor; nil for the default
	trainMu sync.Mutex                 // one retraining at a time
	feedMu  sync.Mutex                 // one round of feed checks at a time
	base    *newspaper.Config          // network settings shared by every job
	log     *slog.Logger
	metrics *metrics
	cron    *cron.Cron
	now     func() time.Time

	// Watch matches waiting to be notified, and the notifications sent in
	// the last hour.
	noteMu       sync.Mutex
	notes        []store.WatchMatch
	sent         []time.Time
	desktopFound bool               // a desktop session was found at start (see desktopOn)
	notifyHook   func(Notification) // for tests

	jobsMu sync.Mutex // guards jobs: sources with their own schedule come and go
	jobs   map[string]*jobState
	wg     sync.WaitGroup // running jobs

	// runCtx is cancelled by Stop: jobs finish the article they are on and
	// leave the rest for the next run.
	post      postState // writes after saves, off the download path
	pipe      stages    // the article path after a download
	saves     saveBatch // saves waiting to be written together
	runCtx    context.Context
	cancelRun context.CancelFunc
}

type jobState struct {
	job     Job
	entry   cron.EntryID
	mu      sync.Mutex
	running bool
	started time.Time
	retries int // start-page retries in a row (see retrySiteSoon)
	idle    int // runs in a row that found no new links (see idleRun)
	skip    int // scheduled runs still to skip for idleness
}

// idleRun updates js after a run: a site job's run that found no new links
// makes the job skip its next 1, 3, 7... scheduled runs, up to
// idle_backoff times its interval; a run that found any resets it.
func (js *jobState) idleRun(rec *store.JobRun) {
	j := js.job
	if j.Site == "" || rec == nil || rec.Error != "" || rec.Stopped {
		return
	}
	js.mu.Lock()
	defer js.mu.Unlock()
	if rec.New > 0 {
		js.idle, js.skip = 0, 0
		return
	}
	js.idle++
	js.skip = min(1<<min(js.idle, 20)-1, max(j.IdleBackoff, 1)-1)
}

// New prepares a service. base carries the network settings (proxy, headers,
// cookies…); nil uses the defaults. Nothing runs until Start.
func New(cfg *Config, st *store.Store, base *newspaper.Config, log *slog.Logger) *Service {
	if base == nil {
		base = newspaper.DefaultConfig()
	}
	base = base.Clone()
	base.MemoizeArticles = false // the database decides what is new
	base.MaxConcurrency = cfg.Politeness.Concurrency
	base.RequestTimeout = cfg.Politeness.Timeout.D()
	base.IgnoreRobotsTxt = !cfg.Politeness.ObeyRobots
	if c := cfg.HTTPCache; c.Enabled != nil || c.Dir != "" || c.MinTTL != 0 || c.MaxTTL != 0 {
		if c.Enabled != nil {
			base.HTTPCache = new(*c.Enabled)
		}
		if c.Dir != "" {
			base.HTTPCacheDir = c.Dir
		}
		if c.MinTTL != 0 {
			base.HTTPCacheMinTTL = c.MinTTL.D()
		}
		if c.MaxTTL != 0 {
			base.HTTPCacheMaxTTL = c.MaxTTL.D()
		}
	}
	if cfg.Politeness.UserAgent != "" {
		base.UserAgent = cfg.Politeness.UserAgent
	}
	base.Throttle = newspaper.NewHostThrottle(cfg.Politeness.PerHost, cfg.Politeness.Delay.D())
	base.SkipNonArticles = *cfg.Articles.CheckHead
	base.Throttle.Jitter = max(cfg.Politeness.DelayJitter.D(), 0) // off is negative
	base.Throttle.Adaptive = *cfg.Politeness.Adaptive
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	loc := time.Local
	if cfg.Timezone != "" {
		loc, _ = time.LoadLocation(cfg.Timezone) // validated by Parse
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{frontier: newFrontier(cfg.Politeness.PerHost, base.Throttle), probeWake: make(chan struct{}, 1), pipe: newStages(),
		store: st, base: base, log: log, metrics: newMetrics(),
		cron: cron.New(cron.WithParser(cronParser), cron.WithLocation(loc)),
		now:  time.Now, jobs: map[string]*jobState{},
		runCtx: ctx, cancelRun: cancel,
	}
	s.config.Store(cfg)
	s.metrics.entity = newEntityMetrics(st)
	s.metrics.reg.MustRegister(s.metrics.entity.collectors()...)
	s.metrics.reg.MustRegister(s.frontier.collectors()...)
	s.metrics.reg.MustRegister(s.pipe.collectors()...)
	for _, j := range cfg.Jobs {
		s.jobs[j.Name] = &jobState{job: j}
	}
	// base is this service's own clone: every fetch reports to its metrics.
	base.OnFetch = s.onFetch
	if tr, err := newTracer(cfg.Tracing); err != nil {
		s.log.Error("tracing off", "err", err)
	} else {
		s.tracer = tr
	}
	s.load = newGovernor(readSysLoad)
	s.frontier.limit = s.downloads
	s.frontier.onPanic = func(url string, v any) { s.panicked("download", url, v) }
	s.frontier.start(ctx, cfg.Politeness.Workers, &s.wg)
	// The stages after a download share the CPU the governor allows.
	s.pipe.start(ctx, &s.wg, func() int { return s.load.scale(4 * runtime.NumCPU()) })
	s.wg.Go(func() { s.loadLoop(ctx) })
	s.loadLinks()
	s.loadBody()
	s.wg.Go(func() { s.probeLoop(ctx) }) // after loadLinks: probes rank with the link model
	if err := s.loadWatches(); err != nil {
		s.log.Error("cannot load watches", "err", err)
		for _, w := range cfg.Watches {
			w.Origin = "config"
			s.watches = append(s.watches, w)
		}
	}
	// Clients may add watches at any time, so notifications are set up
	// whether or not the configuration file has any.
	s.desktopFound = desktopReachable()
	if cfg.Sources.Schedule != Off {
		sj := Job{Name: SourcesJob, Schedule: cfg.Sources.Schedule, sources: true}
		cfg.jobDefaults(&sj)
		s.jobs[SourcesJob] = &jobState{job: sj}
	}
	return s
}

// Start schedules the jobs. It returns at once; jobs run in the background
// until Stop.
func (s *Service) Start() error {
	for _, u := range s.conf().Feeds.URLs {
		if added, err := s.store.AddFeedIfNew(u, s.now()); err != nil {
			s.log.Warn("cannot add feed", "url", u, "err", err)
		} else if added {
			s.log.Info("feed added from the config", "url", u)
		}
	}
	s.jobsMu.Lock()
	s.started = true
	for name, js := range s.jobs {
		name := name
		id, err := s.cron.AddFunc(js.job.Schedule, func() { s.scheduled(name) })
		if err != nil {
			s.jobsMu.Unlock()
			return err
		}
		js.entry = id
	}
	s.jobsMu.Unlock()
	if err := s.syncSourceJobs(); err != nil {
		return err
	}
	if r := s.conf().Training.Retrain; r != Off {
		if _, err := s.cron.AddFunc(r, func() { s.retrainIfNew(false) }); err != nil {
			return err
		}
	}
	s.cron.Start()
	if s.tracer != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.tracer.loop(s.runCtx)
		}()
	}
	// Both loops run always and read their settings each time, so
	// UpdateConfig can turn them on and off.
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.expireLoop(s.runCtx)
	}()
	{
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.feedLoop(s.runCtx)
		}()
	}
	if s.conf().Ollama.URL == "" || s.conf().Ollama.Every <= 0 {
		// Without Ollama the topic loop, which also merges short names,
		// never runs: merge the ones a single full name fits on a timer.
		s.wg.Go(func() { s.entityLoop(s.runCtx, entityEvery) })
	}
	if s.conf().Ollama.URL != "" && s.conf().Ollama.Every > 0 {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.topicLoop(s.runCtx)
		}()
	}
	s.log.Info("scheduler started", "jobs", len(s.jobOrder()))
	if *s.conf().RunOverdue {
		s.startOverdue()
	}
	return nil
}

// overdueGap spaces out the overdue jobs started with the service; at most
// the config's OverdueAtOnce of them run at once. A restart with thousands
// of sources neither opens them all together nor takes hours to start them.
var overdueGap = 200 * time.Millisecond

// startOverdue starts the jobs that never ran or missed a scheduled run
// while the service was down, in job order: one every overdueGap, at most
// OverdueAtOnce running at once.
func (s *Service) startOverdue() {
	last, err := s.store.LastRuns()
	if err != nil {
		s.log.Error("cannot read the last runs", "err", err)
		return
	}
	now := s.now()
	var due []string
	for _, j := range s.jobOrder() {
		sched, err := cronParser.Parse(j.Schedule)
		if err != nil {
			continue
		}
		// A run cut short by a shutdown, or never finished (the process
		// died), did not do its work: start the job again.
		if r, ran := last[j.Name]; ran && r.FinishedAt != nil && !r.Stopped && sched.Next(r.StartedAt).After(now) {
			continue
		}
		due = append(due, j.Name)
	}
	if len(due) == 0 {
		return
	}
	s.log.Info("starting overdue jobs", "jobs", due)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		slots := s.load.gateFor(func() int { return s.load.scale(s.conf().OverdueAtOnce) })
		for i, name := range due {
			if i > 0 {
				select {
				case <-time.After(overdueGap):
				case <-s.runCtx.Done():
					return
				}
			}
			if !slots.enter(s.runCtx) {
				return
			}
			release := slots.leave
			if err := s.startThen(name, "overdue", release); err != nil {
				release()
				if !errors.Is(err, ErrJobRunning) {
					s.log.Warn("cannot start overdue job", "job", name, "err", err)
				}
			}
		}
	}()
}

// Stop stops scheduling, asks running jobs to finish the article they are on,
// and waits for them up to ctx's deadline.
func (s *Service) Stop(ctx context.Context) error {
	<-s.cron.Stop().Done()
	s.cancelRun()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		s.tracer.close()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// scheduled runs a job from the cron schedule, after its jitter.
func (s *Service) scheduled(name string) {
	js, ok := s.job(name)
	if !ok {
		return
	}
	if s.load.scale(1) == 0 {
		s.log.Info("skipping run: memory is critically low", "job", name)
		return
	}
	js.mu.Lock()
	idle := js.skip > 0
	if idle {
		js.skip--
	}
	js.mu.Unlock()
	if idle {
		s.metrics.idleSkips.Inc()
		s.log.Debug("skipping run: the last ones found nothing new", "job", name)
		return
	}
	if d := js.job.Jitter.D(); d > 0 {
		wait := time.Duration(rand.Int64N(int64(d)))
		select {
		case <-time.After(wait):
		case <-s.runCtx.Done():
			return
		}
	}
	if err := s.start(name, "schedule"); errors.Is(err, ErrJobRunning) {
		s.metrics.overlaps.WithLabelValues(name).Inc()
		s.log.Warn("previous run still going, skipping this one", "job", name)
	}
}

// RunAll runs every job once, one after another, without the scheduler. It
// returns an error naming the jobs whose run failed.
func (s *Service) RunAll(ctx context.Context) error {
	var failed []string
	jobs := s.jobOrder()
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if rec := s.run(ctx, j, "once"); rec.Error != "" {
			failed = append(failed, j.Name+": "+rec.Error)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d jobs failed: %s", len(failed), len(jobs), strings.Join(failed, "; "))
	}
	return nil
}

// RunNow starts a job immediately in the background. It fails with
// ErrJobRunning if the job is already running.
func (s *Service) RunNow(name string) error { return s.start(name, "api") }

func (s *Service) start(name, trigger string) error { return s.startThen(name, trigger, nil) }

// startThen starts a job like start, and calls done (if not nil) when the
// job's run ends; not when it fails to start.
func (s *Service) startThen(name, trigger string, done func()) error {
	js, ok := s.job(name)
	if !ok {
		return ErrNoSuchJob
	}
	if s.runCtx.Err() != nil {
		return context.Canceled
	}
	js.mu.Lock()
	if js.running {
		js.mu.Unlock()
		return ErrJobRunning
	}
	js.running, js.started = true, s.now()
	js.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			js.mu.Lock()
			js.running = false
			js.mu.Unlock()
			if done != nil {
				done()
			}
		}()
		_ = s.guarded("job", js.job.Name, func() error {
			js.idleRun(s.run(s.runCtx, js.job, trigger))
			return nil
		})
	}()
	return nil
}

// guarded runs fn, turning a panic in it into an error: logged with its
// stack and counted, so one bad page or site never stops the service.
func (s *Service) guarded(where, what string, fn func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			s.panicked(where, what, v)
			err = fmt.Errorf("panic: %v", v)
		}
	}()
	return fn()
}

func (s *Service) panicked(where, what string, v any) {
	s.metrics.panics.WithLabelValues(where).Inc()
	s.log.Error("recovered from a panic", "where", where, "what", what, "panic", fmt.Sprint(v),
		"stack", string(debug.Stack()))
}

// JobStatus describes a job for the API.
type JobStatus struct {
	Name     string        `json:"name"`
	Kind     string        `json:"kind"` // site, sources, or source (one with its own schedule)
	Target   string        `json:"target"`
	Schedule string        `json:"schedule"`
	Running  bool          `json:"running"`
	Since    *time.Time    `json:"running_since,omitempty"`
	NextRun  *time.Time    `json:"next_run,omitempty"`
	LastRun  *store.JobRun `json:"last_run,omitempty"`
}

// Jobs returns every job's status, in configuration order.
func (s *Service) Jobs() ([]JobStatus, error) {
	last, err := s.store.LastRuns()
	if err != nil {
		return nil, err
	}
	jobs := s.jobOrder()
	out := make([]JobStatus, 0, len(jobs))
	for _, j := range jobs {
		js, ok := s.job(j.Name)
		if !ok {
			continue // removed meanwhile
		}
		st := JobStatus{Name: j.Name, Schedule: j.Schedule, Kind: "site", Target: j.Site}
		if j.source != "" {
			st.Kind = "source"
		}
		if j.sources {
			active, err := s.store.ListNewsSources(store.SourceActive)
			if err != nil {
				return nil, err
			}
			st.Kind, st.Target = "sources", fmt.Sprintf("%d active sources", len(active))
		}
		js.mu.Lock()
		if js.running {
			t := js.started
			st.Running, st.Since = true, &t
		}
		js.mu.Unlock()
		if js.entry != 0 {
			if next := s.cron.Entry(js.entry).Next; !next.IsZero() {
				st.NextRun = &next
			}
		}
		if r, ok := last[j.Name]; ok {
			st.LastRun = &r
		}
		out = append(out, st)
	}
	return out, nil
}

// conf is the configuration in force. UpdateConfig replaces it whole, so a
// caller that reads several settings should keep the pointer it got.
func (s *Service) conf() *Config { return s.config.Load() }
