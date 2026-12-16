// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/rangertaha/newspaper/store"
)

// ClientJob is the job name runs saving articles sent by clients are
// recorded under.
const ClientJob = "client"

// maxLinks is the most articles one AddArticles call takes.
const maxLinks = 1000

// ArticleLink is an article a client found, e.g. in a news search, not
// downloaded yet.
type ArticleLink struct {
	Title        string    `json:"title,omitempty"`
	URL          string    `json:"url"`
	Published    time.Time `json:"published,omitzero"`
	Publisher    string    `json:"publisher,omitempty"`
	PublisherURL string    `json:"publisher_url,omitempty"`
	Country      string    `json:"country,omitempty"`
	Language     string    `json:"language,omitempty"`
}

// AddOutcome is what AddArticles did.
type AddOutcome struct {
	Sources    []store.NewsSource // the news sources the articles come from
	NewSources int                // seen for the first time
	Activated  int                // candidates made active
	Run        *store.JobRun      // the run saving the articles
}

// AddArticles saves articles a client sent, in a run started in the
// background, and records each one's site as a news source, crawled once
// enough of its articles have been sent (sources.activate_after). query says
// what found them, e.g. "google-news: heat pumps".
func (s *Service) AddArticles(query string, links []ArticleLink, nlp *bool) (*AddOutcome, error) {
	switch {
	case len(links) == 0:
		return nil, fmt.Errorf("%w: no articles", ErrInvalidRequest)
	case len(links) > maxLinks:
		return nil, fmt.Errorf("%w: at most %d articles", ErrInvalidRequest, maxLinks)
	}
	urls := make([]string, len(links))
	for i := range links {
		links[i].URL = strings.TrimSpace(links[i].URL)
		if !isHTTP(links[i].URL) {
			return nil, fmt.Errorf("%w: article %d: url %q must be http(s)", ErrInvalidRequest, i+1, links[i].URL)
		}
		urls[i] = links[i].URL
	}
	out, err := s.recordSites(query, links)
	if err != nil {
		return nil, err
	}
	if out.Run, err = s.startURLs(urls, nlp); err != nil {
		return out, err
	}
	return out, nil
}

func isHTTP(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
}

// recordSites records the news sources the links come from and activates
// those with enough articles.
func (s *Service) recordSites(query string, links []ArticleLink) (*AddOutcome, error) {
	skip := map[string]bool{}
	for _, d := range s.conf().Sources.Exclude {
		if d, err := store.SiteDomain(d); err == nil {
			skip[d] = true
		}
	}
	for _, j := range s.conf().Jobs { // crawled by their own jobs already
		if d, err := store.SiteDomain(j.Site); err == nil {
			skip[d] = true
		}
	}
	byDomain := map[string]*store.Sighting{}
	var order []string
	for _, l := range links {
		from := l.PublisherURL
		if from == "" {
			from = l.URL
		}
		d, err := store.SiteDomain(from)
		if err != nil || excluded(d, skip) {
			continue
		}
		sg, ok := byDomain[d]
		if !ok {
			sg = &store.Sighting{Domain: d, Name: l.Publisher, URL: homePage(from), Country: l.Country}
			byDomain[d] = sg
			order = append(order, d)
		}
		sg.Articles = append(sg.Articles, l.URL)
	}
	seen := make([]store.Sighting, len(order))
	for i, d := range order {
		seen[i] = *byDomain[d]
	}
	sites, added, err := s.store.RecordSightings(query, seen, s.now())
	if err != nil {
		return nil, err
	}
	activated, err := s.store.ActivateCandidates(*s.conf().Sources.ActivateAfter)
	if err != nil {
		return nil, err
	}
	for _, a := range activated {
		s.log.Info("source made active", "source", a.Domain, "articles", a.Sent)
		for i := range sites {
			if sites[i].Domain == a.Domain {
				sites[i].Status = store.SourceActive
			}
		}
	}
	return &AddOutcome{Sources: sites, NewSources: added, Activated: len(activated)}, nil
}

// homePage is the root of the site raw is on, keeping its scheme and port.
func homePage(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme == "" {
		u.Scheme = "https"
	}
	return u.Scheme + "://" + u.Host + "/"
}

// excluded reports whether domain d is in skip, or under a domain in it.
func excluded(d string, skip map[string]bool) bool {
	for {
		if skip[d] {
			return true
		}
		_, rest, ok := strings.Cut(d, ".")
		if !ok || !strings.Contains(rest, ".") {
			return false
		}
		d = rest
	}
}

// startURLs starts a run saving the article URLs, in the background.
func (s *Service) startURLs(urls []string, nlp *bool) (*store.JobRun, error) {
	j := Job{Name: ClientJob, urls: urls, JobOptions: JobOptions{NLP: nlp}}
	s.conf().jobDefaults(&j)
	j.Limit = len(urls)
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
