// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/internal/urls"
	"github.com/rangertaha/newspaper/store"
)

// run executes one job: discover URLs, keep those not saved yet and not
// waiting for a retry, download and save them.
func (s *Service) run(ctx context.Context, j Job, trigger string) *store.JobRun {
	rec, err := s.store.StartRun(j.Name, trigger, s.now())
	if err != nil {
		s.log.Error("cannot record run", "job", j.Name, "err", err)
		return &store.JobRun{Job: j.Name, Error: err.Error()}
	}
	return s.runRecorded(ctx, j, trigger, rec)
}

// runRecorded is run for a run already recorded with StartRun.
func (s *Service) runRecorded(ctx context.Context, j Job, trigger string, rec *store.JobRun) *store.JobRun {
	start := rec.StartedAt
	log := s.log.With("job", j.Name, "trigger", trigger)
	s.metrics.running.WithLabelValues(j.Name).Set(1)
	defer func() {
		s.flushNotes()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.retrainIfNew(true)
		}()
		s.metrics.running.WithLabelValues(j.Name).Set(0)
		end := s.now()
		rec.FinishedAt = &end
		rec.Stopped = ctx.Err() != nil
		if err := s.store.FinishRun(rec); err != nil {
			log.Error("cannot record run", "err", err)
		}
		status := "success"
		if rec.Error != "" {
			status = "error"
		} else {
			s.metrics.lastSuccess.WithLabelValues(j.Name).Set(float64(end.Unix()))
		}
		s.metrics.runs.WithLabelValues(j.Name, status).Inc()
		s.metrics.duration.WithLabelValues(j.Name).Observe(end.Sub(start).Seconds())
		log.Info("run finished", "found", rec.Found, "new", rec.New, "saved", rec.Saved,
			"failed", rec.Failed, "skipped", rec.Skipped, "seconds", end.Sub(start).Seconds(), "err", rec.Error)
	}()
	log.Info("run started")

	if j.sources {
		s.crawlSources(ctx, j, rec)
		return rec
	}
	if j.source != "" { // a source with its own schedule
		site, err := s.store.GetNewsSource(j.source)
		switch {
		case err != nil:
			rec.Error = err.Error()
		case site.Status != store.SourceActive:
			log.Info("source not active, skipped", "status", site.Status)
		default:
			if err := s.crawlSource(ctx, j, *site, rec); err != nil {
				rec.Error = err.Error()
			}
		}
		return rec
	}
	if err := s.crawl(ctx, j, rec); err != nil {
		rec.Error = err.Error()
	}
	return rec
}

// crawl finds j's articles and saves those not saved yet, adding to rec's
// counts.
func (s *Service) crawl(ctx context.Context, j Job, rec *store.JobRun) error {
	cfg := s.base.Clone()
	if ext := s.extractor(); ext != nil {
		cfg.ContentExtractor = ext
	}
	if j.Language != "" {
		cfg.Language = j.Language
	}
	discoverFrom := time.Now()
	arts, err := s.discover(j, cfg)
	discoverTo := time.Now()
	if err != nil {
		if c := cause(err); c == "blocked" {
			s.blockHost(j.Site, err)
		}
		if j.Site != "" {
			s.hostFailed(j.Site, err)
			s.retrySiteSoon(j, err)
		}
		return err
	}
	if j.Site != "" {
		s.hostOK(j.Site)
		s.siteWorked(j)
	}
	rec.Found += len(arts)

	todo, err := s.pending(j, arts, rec)
	if err != nil {
		return err
	}

	var mu sync.Mutex
	var learned runLearning
	defer func() {
		if learned.examples == 0 {
			return
		}
		s.saveLinks()
		s.log.Info("link model learned", "job", j.Name, "examples", learned.examples, "hits", learned.hits,
			"predicted_hits", learned.predicted, "log_loss", learned.logLoss/float64(learned.examples),
			"total_examples", s.links.Examples())
	}()
	// The links go to the service's frontier, which downloads the most
	// promising ones first across every running crawl.
	tasks := &crawlTasks{}
	blocked := map[string]bool{} // hosts that blocked us during this run
	// Links in a row that saved nothing, per host: a site's streak running
	// out stops that site's links only, so one dead site in a run of many
	// (the feeds, a list of URLs) does not stop the others.
	dry := map[string]int{}
	dryHost := map[string]bool{}
	stopped := false // a site job's streak ran out
	stop := func() {
		// The site yields nothing: leave its other links for the next run.
		if n := s.frontier.drop(tasks); n > 0 {
			mu.Lock()
			rec.Skipped += n
			mu.Unlock()
			s.log.Info("crawl stopped: nothing saved", "job", j.Name, "in_a_row", s.conf().Politeness.DryStreak, "left", n)
		}
	}
	// Stories and watch matches are written in the background, so a
	// download slot is free as soon as its article is saved; the run
	// waits for its own before it ends.
	post := &sync.WaitGroup{}
	ctx = context.WithValue(ctx, postKey{}, post)
	defer post.Wait()
	now := s.now()
	for _, a := range todo {
		queued := time.Now()
		s.frontier.submitR(tasks, a.URL, s.priority(a, now), func(release func()) {
			h := host(a.URL)
			tr := s.tracer.start(a.URL, h, discoverFrom)
			tr.span("discover", discoverFrom, discoverTo, nil)
			tr.span("queue_wait", queued, time.Now(), nil)
			mu.Lock()
			skip := blocked[h] || dryHost[h] || stopped || ctx.Err() != nil || s.store.Rejected(h)
			if skip {
				rec.Skipped++
			}
			mu.Unlock()
			if skip {
				return
			}
			score := s.links.Score(learn.LinkFeatures(a.URL, a.Listed, now))
			saved, matched, err := s.fetchAndSave(context.WithValue(ctx, releaseKey{}, release), j, a)
			outcome := articleOutcome(saved, err)
			s.metrics.engine.articleDone(outcome, score)
			tr.finish(outcome, err != nil && outcome != "not_article" && outcome != "host_down")
			if errors.Is(err, errHostDown) {
				mu.Lock()
				rec.Skipped++ // put off until the site is back
				mu.Unlock()
				return
			}
			// Teach the link model, unless the fetch failed for reasons
			// that say nothing about the link (a block, a timeout).
			if saved || err != nil && !transient(err) && cause(err) != "blocked" {
				s.learnLink(j, a, saved, matched, &learned)
			}
			mu.Lock()
			if saved {
				dry[h] = 0
			} else if dry[h]++; s.conf().Politeness.DryStreak > 0 && dry[h] >= s.conf().Politeness.DryStreak && !dryHost[h] {
				dryHost[h] = true
				if j.Site != "" && !stopped { // one site: drop its queue at once
					stopped = true
					defer stop() // after unlocking
				} else {
					s.log.Info("site stopped in this run: nothing saved", "job", j.Name, "host", h, "in_a_row", dry[h])
				}
			}
			switch {
			case saved:
				rec.Saved++
				if matched {
					rec.Matched++
				}
			case err != nil:
				rec.Failed++
				if cause(err) == "blocked" {
					blocked[h] = true
				}
			}
			mu.Unlock()
		})
	}
	done := make(chan struct{})
	go func() { tasks.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		// Shutting down: what is still queued waits for the next run.
		n := s.frontier.drop(tasks)
		mu.Lock()
		rec.Skipped += n
		mu.Unlock()
		<-done
	}
	return nil
}

// crawlSources crawls the news sources on the shared schedule that are
// due, AtOnce at a time: whenever a slot is free it takes the best ranked
// due source (the sites table is the queue), until none is due. One
// failing does not stop the others; the run fails only if every one does.
func (s *Service) crawlSources(ctx context.Context, j Job, rec *store.JobRun) {
	var mu sync.Mutex
	var failed []string
	busy := map[string]bool{} // being crawled by this run
	crawled := 0
	var wg sync.WaitGroup
	slots := s.load.gateFor(func() int { return s.load.scaleNet(s.conf().Sources.AtOnce) })
	for ctx.Err() == nil {
		if !slots.enter(ctx) {
			break
		}
		mu.Lock()
		skip := make([]string, 0, len(busy))
		for d := range busy {
			skip = append(skip, d)
		}
		mu.Unlock()
		site, err := s.store.NextDueSource(s.now(), skip)
		if err != nil {
			slots.leave()
			if !errors.Is(err, store.ErrNotFound) {
				rec.Error = err.Error()
			}
			break
		}
		mu.Lock()
		busy[site.Domain] = true
		crawled++
		mu.Unlock()
		wg.Go(func() {
			defer slots.leave()
			// Each source counts into its own record, added to the run's.
			own := &store.JobRun{}
			err := s.guarded("site", site.Domain, func() error { return s.crawlSource(ctx, j, *site, own) })
			mu.Lock()
			defer mu.Unlock()
			delete(busy, site.Domain)
			rec.Found += own.Found
			rec.New += own.New
			rec.Saved += own.Saved
			rec.Failed += own.Failed
			rec.Skipped += own.Skipped
			rec.Matched += own.Matched
			if err != nil {
				failed = append(failed, site.Domain+": "+err.Error())
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	if crawled > 0 && len(failed) == crawled {
		rec.Error = fmt.Sprintf("all %d sources failed: %s", crawled, strings.Join(failed, "; "))
	}
}

// nextCrawl is when a source on the shared schedule is crawled next:
// MaxInterval / (1 + 4 × score), within MinInterval and MaxInterval. A
// site averaging 3 watch matches and 10 saved articles a crawl comes round
// about hourly; one that brings nothing waits MaxInterval.
func (s *Service) nextCrawl(src store.NewsSource) time.Time {
	lo, hi := s.conf().Sources.MinInterval.D(), s.conf().Sources.MaxInterval.D()
	wait := time.Duration(float64(hi) / (1 + 4*max(src.Score, 0)))
	return s.now().Add(min(max(wait, lo), hi))
}

// crawlSource crawls one news source and records the crawl.
func (s *Service) crawlSource(ctx context.Context, j Job, site store.NewsSource, rec *store.JobRun) error {
	sj := j
	sj.sources, sj.source, sj.Site = false, "", site.URL
	// A source whose articles matched watches gets up to twice the limit.
	sj.OnlyHomepage, sj.Limit = s.conf().Sources.OnlyHomepage, s.conf().Sources.Limit+min(site.Matches, s.conf().Sources.Limit)
	crawlErr := s.crawl(ctx, sj, rec)
	msg := ""
	if crawlErr != nil {
		msg = crawlErr.Error()
		s.log.Warn("source crawl failed", "source", site.Domain, "err", crawlErr)
	}
	var next func(store.NewsSource) time.Time
	if site.Schedule == "" { // a source with its own schedule has its own job
		next = s.nextCrawl
	}
	if err := s.store.RecordSourceCrawl(site.Domain, s.now(), msg, rec.Saved, rec.Matched, next); err != nil {
		s.log.Error("cannot record crawl", "source", site.Domain, "err", err)
	}
	return crawlErr
}

// discover lists the job's candidate articles, not yet downloaded: a site's,
// or the URLs given.
func (s *Service) discover(j Job, cfg *newspaper.Config) ([]*newspaper.Article, error) {
	if j.Site != "" {
		src := newspaper.NewSourceWithConfig(j.Site, cfg)
		domain := strings.TrimPrefix(strings.ToLower(src.Domain), "www.")
		known, err := s.store.FeedURLs(domain)
		if err != nil {
			s.log.Error("cannot read feeds", "site", domain, "err", err)
		}
		err = src.BuildWith(newspaper.BuildOptions{OnlyHomepage: j.OnlyHomepage, OnlyInPath: j.OnlyInPath, Limit: 5000,
			MaxAge: max(j.MaxAge.D(), 0), KnownFeeds: known, MaxCategories: max(j.MaxCategories, 0), Enough: j.Limit})
		if err != nil {
			return nil, err
		}
		s.saveFoundFeeds(domain, src)
		if _, err := s.store.SaveSource(src); err != nil {
			return nil, fmt.Errorf("saving source: %w", err)
		}
		return src.Articles, nil
	}
	arts := make([]*newspaper.Article, 0, len(j.urls))
	for _, u := range j.urls {
		arts = append(arts, newspaper.NewArticleWithConfig(u, cfg))
	}
	return arts, nil
}

// pending drops the articles already saved, those whose retry is not due,
// those that were given up on and those on blocked hosts, and keeps at most
// the job's limit of the rest.
func (s *Service) pending(j Job, arts []*newspaper.Article, rec *store.JobRun) ([]*newspaper.Article, error) {
	// One form per page: the same story linked with tracking parameters,
	// a fragment or a :443 is one article.
	uniq := arts[:0:0]
	seen := map[string]bool{}
	for _, a := range arts {
		a.URL = urls.Clean(a.URL)
		if !seen[a.URL] {
			seen[a.URL] = true
			uniq = append(uniq, a)
		}
	}
	arts = uniq
	list := make([]string, len(arts))
	for i, a := range arts {
		list[i] = a.URL
	}
	known, err := s.store.KnownURLs(list)
	if err != nil {
		return nil, err
	}
	failures, err := s.store.Failures(list)
	if err != nil {
		return nil, err
	}
	now := s.now()
	blocked, err := s.store.BlockedHosts(now)
	if err != nil {
		return nil, err
	}
	var due []*newspaper.Article
	for _, a := range arts {
		if known[a.URL] {
			continue
		}
		rec.New++
		f, failed := failures[a.URL]
		_, isBlocked := blocked[host(a.URL)]
		if failed && (f.GaveUp || f.NextAttempt.After(now)) || isBlocked || s.store.Rejected(host(a.URL)) {
			rec.Skipped++
			continue
		}
		due = append(due, a)
	}
	// The link model, watches and freshness decide what the limit keeps.
	if len(due) > j.Limit {
		rec.Skipped += len(due) - j.Limit
	}
	due = s.rank(due, j.Limit)
	return due, nil
}

// fetchAndSave downloads, parses and saves one article, retrying transient
// failures with exponential backoff. Failures are recorded so that later runs
// retry them when due.
func (s *Service) fetchAndSave(ctx context.Context, j Job, a *newspaper.Article) (saved, matched bool, err error) {
	saved, err = s.fetchSave(ctx, j, a, &matched)
	return saved, matched, err
}

func (s *Service) fetchSave(ctx context.Context, j Job, a *newspaper.Article, matched *bool) (bool, error) {
	if until, down := s.hostDown(a.URL); down {
		s.deferForOutage(j, a.URL, until)
		return false, errHostDown
	}
	var err error
	wait := s.conf().Retry.Backoff.D()
	for attempt := 1; attempt <= s.conf().Retry.Attempts; attempt++ {
		err = a.Download()
		if err == nil {
			s.hostOK(a.URL)
			break
		}
		s.hostFailed(a.URL, err)
		if _, down := s.hostDown(a.URL); down || !transient(err) || attempt == s.conf().Retry.Attempts {
			break
		}
		s.metrics.retries.WithLabelValues(j.Name).Inc()
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			// Shutting down: count it as a failure to retry next time.
			return false, s.fail(j, a, err)
		}
		wait *= 2
	}
	if err != nil {
		// Known at once: the crawl counts it before the slot frees, so a
		// failing site's streak stops its links in order.
		return false, s.fail(j, a, err)
	}
	if release, ok := ctx.Value(releaseKey{}).(func()); ok {
		release() // the page is here: the slot is the next download's
	}
	tr := s.tracer.lookup(a.URL)
	var perr error
	tr.stage("extract", s.pipe.extract, func() { perr = a.Parse() })
	if err := perr; err != nil {
		return false, s.fail(j, a, err)
	}
	if !a.IsValidBody() && !paywalledStory(a) {
		s.keepForTraining(a, "not_article")
		return false, s.fail(j, a, errNotArticle)
	}
	s.keepForTraining(a, "sample")
	s.autoLabel(a)
	if *j.NLP {
		var nerr error
		tr.stage("enrich", s.pipe.extract, func() { nerr = a.NLP() })
		if nerr != nil {
			return false, s.fail(j, a, nerr)
		}
	}
	var saved *store.Article
	var err2 error
	tr.step("save", func() { saved, err2 = s.saveArticle(context.WithoutCancel(ctx), a) })
	if err2 != nil {
		return false, fmt.Errorf("saving %s: %w", a.URL, err2)
	}
	tr.step("match", func() {
		found := s.watchMatches(a)
		*matched = len(found) > 0
		s.postSave(ctx, func() { s.recordSaved(a, saved, found) })
	})
	s.metrics.saved.WithLabelValues(j.Name).Inc()
	s.metrics.engine.saved(a, host(a.URL), s.now())
	s.metrics.entity.saved(a, host(a.URL))
	if err := s.store.ClearFailure(a.URL); err != nil {
		s.log.Warn("cannot clear failure", "url", a.URL, "err", err)
	}
	return true, nil
}

// releaseKey holds a download's release func in its context.
type releaseKey struct{}

var errNotArticle = errors.New("page is not a full article")

// articleOutcome names what an article fetch came to, for
// article_outcomes_total: new, host_down, or the error's cause.
func articleOutcome(saved bool, err error) string {
	switch {
	case saved:
		return "new"
	case errors.Is(err, errHostDown):
		return "host_down"
	case err != nil:
		return cause(err)
	}
	return "not_saved"
}

// onFetch is every fetch's report (newspaper.Config.OnFetch).
func (s *Service) onFetch(ev newspaper.FetchEvent) {
	s.metrics.engine.fetched(ev)
	if tr := s.tracer.lookup(ev.URL); tr != nil {
		cache := ev.Cache
		if cache == "" {
			cache = "miss"
		}
		reqFrom := ev.Start.Add(ev.Wait)
		tr.span("throttle_wait", ev.Start, reqFrom, map[string]string{"page_type": ev.Kind})
		tr.span("fetch", reqFrom, reqFrom.Add(ev.Took), map[string]string{"page_type": ev.Kind, "cache": cache})
	}
}

// fail records a failed URL and when to try it again, and returns err.
func (s *Service) fail(j Job, a *newspaper.Article, err error) error {
	c := cause(err)
	s.metrics.failures.WithLabelValues(j.Name, c).Inc()
	s.log.Debug("article failed", "job", j.Name, "url", a.URL, "cause", c, "err", err)
	if c == "blocked" {
		s.blockHost(a.URL, err)
	}

	prev, _ := s.store.Failures([]string{a.URL})
	f := prev[a.URL]
	f.URL, f.Host, f.Job = a.URL, host(a.URL), j.Name
	f.Attempts++
	f.Cause, f.LastError = c, err.Error()
	now := s.now().UTC()
	f.UpdatedAt = now
	if f.FailingSince == nil {
		f.FailingSince = &now
	}
	// Permanent failures are not retried. A site that is down is retried,
	// at least daily, until Retry.GiveUpAfter has passed; other failures
	// back off from Retry.Later, up to Retry.MaxAttempts runs.
	backoff := s.conf().Retry.Later.D() << min(f.Attempts-1, 10)
	switch {
	case permanent(c):
		f.GaveUp = true
	case outageError(err):
		f.GaveUp = s.outageOver(*f.FailingSince, now)
		backoff = min(backoff, 24*time.Hour)
	default:
		f.GaveUp = f.Attempts >= s.conf().Retry.MaxAttempts
	}
	f.NextAttempt = now.Add(min(backoff, 7*24*time.Hour))
	if rerr := s.store.RecordFailure(&f); rerr != nil {
		s.log.Warn("cannot record failure", "url", a.URL, "err", rerr)
	}
	return err
}

func (s *Service) blockHost(rawURL string, err error) {
	var he *newspaper.HTTPError
	protection := "unknown"
	if errors.As(err, &he) && he.Protection != "" {
		protection = he.Protection
	}
	until := s.now().Add(s.conf().Politeness.BlockFor.D())
	if berr := s.store.BlockHost(host(rawURL), protection, until); berr != nil {
		s.log.Warn("cannot record blocked host", "host", host(rawURL), "err", berr)
	}
	s.log.Warn("host blocked us; skipping it for now", "host", host(rawURL), "protection", protection, "until", until)
}

// cause classifies an error for metrics and retry decisions.
func cause(err error) string {
	var he *newspaper.HTTPError
	var ne net.Error
	msg := strings.ToLower(err.Error())
	switch {
	case errors.As(err, &he) && he.Protection != "":
		return "blocked"
	case errors.As(err, &he):
		return fmt.Sprintf("http_%d", he.StatusCode)
	case errors.Is(err, errNotArticle), errors.Is(err, newspaper.ErrNoContent), errors.Is(err, newspaper.ErrNotArticleHead):
		return "not_article"
	case errors.Is(err, newspaper.ErrBinaryContent):
		return "binary"
	case strings.Contains(msg, "robots.txt"):
		return "robots"
	case errors.As(err, &ne) && ne.Timeout(), strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "timeout"
	case errors.As(err, &ne), strings.Contains(msg, "connection"), strings.Contains(msg, "no such host"), strings.Contains(msg, "eof"):
		return "network"
	}
	return "other"
}

// transient reports whether retrying soon may succeed.
func transient(err error) bool {
	switch c := cause(err); c {
	case "timeout", "network", "http_408", "http_425", "http_429":
		return true
	default:
		return strings.HasPrefix(c, "http_5")
	}
}

// permanent reports whether a failure will not go away by itself.
func permanent(c string) bool {
	switch c {
	case "not_article", "binary", "robots", "http_404", "http_410", "http_451":
		return true
	}
	return false
}

func host(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// paywalledStory reports whether a page that fails the full-article check
// is a story behind a paywall: it declares it is not free, and shows a
// headline and a lead of at least 40 words. Such stories are saved, flagged
// paywalled: their headline, date and lead still tell a reader what
// happened and where to read it.
func paywalledStory(a *newspaper.Article) bool {
	return a.Paywalled && len(strings.Fields(a.Title)) >= 2 && len(strings.Fields(a.Text)) >= 40
}
