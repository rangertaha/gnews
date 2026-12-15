// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"sync"
	"time"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

// Filter selects the articles in the list.
type Filter struct {
	Site     string
	Language string
	Since    time.Time
	Search   string
	Unread   bool
	Starred  bool
	Limit    int
	Offset   int
}

// Backend is where the reader gets its articles: a local database or a
// running service's API.
type Backend interface {
	List(ctx context.Context, f Filter) ([]service.ArticleSummary, int64, error)
	Get(ctx context.Context, id uint) (*store.Article, error)
	Sites(ctx context.Context) ([]store.SiteSummary, error)
	SetFlags(ctx context.Context, id uint, read, starred *bool) error
	Delete(ctx context.Context, id uint) error
	// Fetch downloads, saves and returns one article.
	Fetch(ctx context.Context, rawURL string) (*store.Article, error)
	// Collect builds a site or runs a Google News search, saves the new
	// articles, and returns when it is done.
	Collect(ctx context.Context, req service.CollectRequest) (*store.JobRun, error)
	// Location says where the articles come from, for the status bar.
	Location() string
	Close() error
}

// Local reads and writes a SQLite database directly.
type Local struct {
	st   *store.Store
	svc  *service.Service
	path string
}

// NewLocal opens the reader on a database. cfg carries the network settings
// for fetching; nil uses the defaults.
func NewLocal(st *store.Store, path string, cfg *newspaper.Config) *Local {
	return &Local{st: st, svc: service.New(service.Defaults(), st, cfg, nil), path: path}
}

func (l *Local) List(_ context.Context, f Filter) ([]service.ArticleSummary, int64, error) {
	q := store.Query{Site: f.Site, Language: f.Language, Since: f.Since, Search: f.Search,
		Unread: f.Unread, Starred: f.Starred, Limit: f.Limit, Offset: f.Offset}
	total, err := l.st.CountArticles(q)
	if err != nil {
		return nil, 0, err
	}
	recs, err := l.st.ListArticles(q)
	if err != nil {
		return nil, 0, err
	}
	out := make([]service.ArticleSummary, len(recs))
	for i := range recs {
		out[i] = service.Summarize(&recs[i])
	}
	return out, total, nil
}

func (l *Local) Get(_ context.Context, id uint) (*store.Article, error) {
	return l.st.GetArticleByID(id)
}
func (l *Local) Sites(context.Context) ([]store.SiteSummary, error) { return l.st.Sites() }
func (l *Local) SetFlags(_ context.Context, id uint, read, starred *bool) error {
	return l.st.SetFlags(id, read, starred)
}

func (l *Local) Delete(_ context.Context, id uint) error {
	ok, err := l.st.DeleteArticleByID(id)
	if err == nil && !ok {
		err = store.ErrNotFound
	}
	return err
}

func (l *Local) Fetch(ctx context.Context, rawURL string) (*store.Article, error) {
	return l.svc.Fetch(ctx, rawURL, true)
}

func (l *Local) Collect(ctx context.Context, req service.CollectRequest) (*store.JobRun, error) {
	return l.svc.Collect(ctx, req)
}

func (l *Local) Location() string { return l.path }
func (l *Local) Close() error     { return l.svc.Stop(context.Background()) }

// Remote reads from a newspaper server through the client.
type Remote struct {
	c    *client.Client
	name string

	// The API pages with tokens and the reader with offsets; the reader
	// loads pages in order, so remember where the last one ended.
	mu        sync.Mutex
	lastQuery Filter
	nextAt    int
	nextToken string
}

// NewRemote reads from the server c is connected to; name is what the
// status bar calls it. Close closes c.
func NewRemote(c *client.Client, name string) *Remote { return &Remote{c: c, name: name} }

// id converts a reader ID to the API's.
func id(v uint) uint64 { return uint64(v) }

// localID converts an API ID to the reader's; article IDs fit in a uint.
func localID(v uint64) uint {
	if v > uint64(^uint(0)) {
		return 0
	}
	return uint(v)
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (r *Remote) List(ctx context.Context, f Filter) ([]service.ArticleSummary, int64, error) {
	o := client.ListOptions{Site: f.Site, Language: f.Language, Since: f.Since, Search: f.Search,
		UnreadOnly: f.Unread, StarredOnly: f.Starred, PageSize: f.Limit}
	query := f
	query.Offset, query.Limit = 0, 0
	r.mu.Lock()
	if f.Offset > 0 && query == r.lastQuery && f.Offset == r.nextAt {
		o.PageToken = r.nextToken
	}
	r.mu.Unlock()
	if f.Offset > 0 && o.PageToken == "" {
		// Jumped somewhere new: step over the pages before it.
		skip := client.ListOptions{Site: o.Site, Language: o.Language, Since: o.Since, Search: o.Search,
			UnreadOnly: o.UnreadOnly, StarredOnly: o.StarredOnly}
		for left := f.Offset; left > 0; {
			skip.PageSize = min(left, 500)
			p, err := r.c.ListArticles(ctx, skip)
			if err != nil {
				return nil, 0, err
			}
			if p.NextPageToken == "" {
				return nil, p.Total, nil
			}
			left -= len(p.Articles)
			skip.PageToken = p.NextPageToken
		}
		o.PageToken = skip.PageToken
	}
	p, err := r.c.ListArticles(ctx, o)
	if err != nil {
		return nil, 0, err
	}
	r.mu.Lock()
	r.lastQuery, r.nextAt, r.nextToken = query, f.Offset+len(p.Articles), p.NextPageToken
	r.mu.Unlock()
	out := make([]service.ArticleSummary, len(p.Articles))
	for i, a := range p.Articles {
		out[i] = service.ArticleSummary{ID: localID(a.ID), URL: a.URL, Title: a.Title, Site: a.Site, Authors: a.Authors,
			PublishDate: timePtr(a.Published), Language: a.Language, Summary: a.Summary, Keywords: a.Keywords,
			TopImage: a.TopImage, WordCount: a.WordCount, SavedAt: a.Saved, Read: a.Read, Starred: a.Starred}
	}
	return out, p.Total, nil
}

func (r *Remote) Get(ctx context.Context, articleID uint) (*store.Article, error) {
	a, err := r.c.Article(ctx, id(articleID))
	if err != nil {
		return nil, err
	}
	out := &store.Article{ID: localID(a.ID), URL: a.URL, CanonicalURL: a.CanonicalURL, Title: a.Title, Site: a.Site,
		Authors: a.Authors, PublishDate: timePtr(a.Published), Language: a.Language, Description: a.Description,
		Summary: a.Summary, Keywords: a.Keywords, TopImage: a.TopImage, WordCount: a.WordCount, Text: a.Text,
		Read: a.Read, Starred: a.Starred}
	out.UpdatedAt = a.Saved
	for _, e := range a.Entities {
		out.Entities = append(out.Entities, newspaper.Entity{Text: e.Text, Type: e.Type, Count: e.Count})
	}
	return out, nil
}

func (r *Remote) Sites(ctx context.Context) ([]store.SiteSummary, error) {
	sites, err := r.c.Sites(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.SiteSummary, len(sites))
	for i, s := range sites {
		out[i] = store.SiteSummary{Site: s.Site, Articles: s.Articles, Unread: s.Unread, Latest: s.Latest}
	}
	return out, nil
}

func (r *Remote) SetFlags(ctx context.Context, articleID uint, read, starred *bool) error {
	_, err := r.c.SetFlags(ctx, id(articleID), read, starred)
	return err
}

func (r *Remote) Delete(ctx context.Context, articleID uint) error {
	return r.c.DeleteArticle(ctx, id(articleID))
}

func (r *Remote) Fetch(ctx context.Context, rawURL string) (*store.Article, error) {
	a, err := r.c.Fetch(ctx, rawURL, true)
	if err != nil {
		return nil, err
	}
	return r.Get(ctx, localID(a.ID))
}

func (r *Remote) Collect(ctx context.Context, req service.CollectRequest) (*store.JobRun, error) {
	in := client.CollectRequest{Site: req.Site, OnlyHomepage: req.OnlyHomepage, OnlyInPath: req.OnlyInPath,
		Language: req.Language, NoNLP: req.NLP != nil && !*req.NLP, Limit: req.Limit}
	if q := req.GNews; q != nil {
		in.GNews = &client.GNewsQuery{Keyword: q.Keyword, Topic: q.Topic, Location: q.Location, Site: q.Site,
			Country: q.Country, Language: q.Language, Period: q.Period, MaxResults: q.MaxResults, ExcludeWebsites: q.Exclude}
	}
	run, err := r.c.Collect(ctx, in)
	if err != nil {
		return nil, err
	}
	if run, err = r.c.Wait(ctx, run.ID); err != nil {
		return nil, err
	}
	return &store.JobRun{ID: localID(run.ID), Job: run.Job, Trigger: run.Trigger, StartedAt: run.Started,
		FinishedAt: run.Finished, Found: run.Found, New: run.New, Saved: run.Saved, Failed: run.Failed,
		Skipped: run.Skipped, Error: run.Error}, nil
}

func (r *Remote) Location() string {
	if r.name == "" || r.name == r.c.Target() {
		return r.c.Target()
	}
	return r.name + " · " + r.c.Target()
}
func (r *Remote) Close() error { return r.c.Close() }
