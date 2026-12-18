// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// ErrInvalidRequest wraps errors in a collection or fetch request.
var ErrInvalidRequest = errors.New("invalid request")

// CollectJob is the job name one-off collections are recorded under.
const CollectJob = "collect"

// CollectRequest is a one-off crawl of a site, run once outside the
// schedule.
type CollectRequest struct {
	Site         string `json:"site,omitempty"`
	OnlyHomepage bool   `json:"only_homepage,omitempty"`
	OnlyInPath   bool   `json:"only_in_path,omitempty"`
	Language     string `json:"language,omitempty"`
	NLP          *bool  `json:"nlp,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

func (s *Service) collectJob(req CollectRequest) (Job, error) {
	j := Job{
		Name: CollectJob, Site: strings.TrimSpace(req.Site), OnlyHomepage: req.OnlyHomepage,
		OnlyInPath: req.OnlyInPath,
		JobOptions: JobOptions{Language: req.Language, NLP: req.NLP, Limit: req.Limit},
	}
	if j.Limit > 500 {
		return j, fmt.Errorf("%w: limit: at most 500", ErrInvalidRequest)
	}
	s.conf().jobDefaults(&j)
	j.Jitter = 0
	if err := validateJob(j); err != nil {
		return j, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}
	return j, nil
}

// Collect runs a one-off collection and waits for it. Already-saved articles
// are skipped as in scheduled runs.
func (s *Service) Collect(ctx context.Context, req CollectRequest) (*store.JobRun, error) {
	j, err := s.collectJob(req)
	if err != nil {
		return nil, err
	}
	rec := s.run(ctx, j, "collect")
	if rec.Error != "" {
		return rec, errors.New(rec.Error)
	}
	return rec, nil
}

// StartCollect starts a one-off collection in the background and returns its
// run record, which GET /api/v1/runs/{id} reports on until it finishes.
func (s *Service) StartCollect(req CollectRequest) (*store.JobRun, error) {
	j, err := s.collectJob(req)
	if err != nil {
		return nil, err
	}
	if s.runCtx.Err() != nil {
		return nil, context.Canceled
	}
	rec, err := s.store.StartRun(j.Name, "api", s.now())
	if err != nil {
		return nil, err
	}
	started := *rec
	s.wg.Go(func() { s.runRecorded(s.runCtx, j, "api", rec) })
	return &started, nil
}

// Fetch downloads, parses and saves one article, whatever its length, and
// returns it as saved. It tries once: the caller is waiting.
func (s *Service) Fetch(ctx context.Context, rawURL string, nlp bool) (*store.Article, error) {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return nil, fmt.Errorf("%w: %q is not an http(s) URL", ErrInvalidRequest, rawURL)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg := s.base.Clone()
	if ext := s.extractor(); ext != nil {
		cfg.ContentExtractor = ext
	}
	a := newspaper.NewArticleWithConfig(rawURL, cfg)
	if err := a.Download(); err != nil {
		return nil, err
	}
	if err := a.Parse(); err != nil {
		return nil, err
	}
	if nlp {
		if err := a.NLP(); err != nil {
			return nil, err
		}
	}
	saved, err := s.store.SaveArticle(a)
	if err != nil {
		return nil, err
	}
	_ = s.matchSaved(a, saved)
	s.flushNotes()
	if err := s.store.ClearFailure(a.URL); err != nil {
		s.log.Warn("cannot clear failure", "url", a.URL, "err", err)
	}
	if _, err := s.recordSites("", []ArticleLink{{URL: a.URL, Publisher: a.Publisher}}); err != nil {
		s.log.Warn("cannot record the article's source", "url", a.URL, "err", err)
	}
	return s.store.GetArticle(a.URL)
}
