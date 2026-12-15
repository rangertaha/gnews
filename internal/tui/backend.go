// SPDX-License-Identifier: MIT

package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rangertaha/newspaper"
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

// Remote talks to a newspaper serve API.
type Remote struct {
	base   string // e.g. http://localhost:8080
	token  string
	client *http.Client
	poll   time.Duration
}

// NewRemote reads from the service at baseURL, sending token as a bearer
// token when it is set.
func NewRemote(baseURL, token string) (*Remote, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("--api %q: want an http(s) URL such as http://localhost:8080", baseURL)
	}
	return &Remote{base: u.String(), token: token, client: &http.Client{Timeout: 60 * time.Second}, poll: time.Second}, nil
}

// apiError is an RFC 9457 problem from the service.
type apiError struct {
	Status int    `json:"status"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

func (e *apiError) Error() string {
	if e.Detail != "" {
		return e.Detail
	}
	return fmt.Sprintf("%d %s", e.Status, e.Title)
}

func (r *Remote) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	res, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		e := &apiError{Status: res.StatusCode, Title: http.StatusText(res.StatusCode)}
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(e)
		if res.StatusCode == http.StatusNotFound && strings.Contains(e.Detail, "no article") {
			return store.ErrNotFound
		}
		return e
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (r *Remote) List(ctx context.Context, f Filter) ([]service.ArticleSummary, int64, error) {
	v := url.Values{}
	for k, s := range map[string]string{"site": f.Site, "language": f.Language, "search": f.Search} {
		if s != "" {
			v.Set(k, s)
		}
	}
	if !f.Since.IsZero() {
		v.Set("since", f.Since.Format("2006-01-02"))
	}
	if f.Unread {
		v.Set("unread", "true")
	}
	if f.Starred {
		v.Set("starred", "true")
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	v.Set("limit", strconv.Itoa(limit))
	v.Set("offset", strconv.Itoa(f.Offset))
	var out service.ArticleList
	if err := r.do(ctx, "GET", "/api/v1/articles?"+v.Encode(), nil, &out); err != nil {
		return nil, 0, err
	}
	return out.Articles, out.Total, nil
}

func (r *Remote) Get(ctx context.Context, id uint) (*store.Article, error) {
	var a store.Article
	return &a, r.do(ctx, "GET", fmt.Sprintf("/api/v1/articles/%d", id), nil, &a)
}

func (r *Remote) Sites(ctx context.Context) ([]store.SiteSummary, error) {
	var out struct {
		Sites []store.SiteSummary `json:"sites"`
	}
	return out.Sites, r.do(ctx, "GET", "/api/v1/sites", nil, &out)
}

func (r *Remote) SetFlags(ctx context.Context, id uint, read, starred *bool) error {
	return r.do(ctx, "PATCH", fmt.Sprintf("/api/v1/articles/%d", id), service.ArticlePatch{Read: read, Starred: starred}, nil)
}

func (r *Remote) Delete(ctx context.Context, id uint) error {
	return r.do(ctx, "DELETE", fmt.Sprintf("/api/v1/articles/%d", id), nil, nil)
}

func (r *Remote) Fetch(ctx context.Context, rawURL string) (*store.Article, error) {
	var a store.Article
	return &a, r.do(ctx, "POST", "/api/v1/articles", service.FetchRequest{URL: rawURL}, &a)
}

// Collect starts the collection on the service and polls the run until it
// finishes.
func (r *Remote) Collect(ctx context.Context, req service.CollectRequest) (*store.JobRun, error) {
	var run store.JobRun
	if err := r.do(ctx, "POST", "/api/v1/collect", req, &run); err != nil {
		return nil, err
	}
	for run.FinishedAt == nil {
		select {
		case <-ctx.Done():
			return &run, ctx.Err()
		case <-time.After(r.poll):
		}
		if err := r.do(ctx, "GET", fmt.Sprintf("/api/v1/runs/%d", run.ID), nil, &run); err != nil {
			return &run, err
		}
	}
	if run.Error != "" {
		return &run, errors.New(run.Error)
	}
	return &run, nil
}

func (r *Remote) Location() string { return r.base }
func (r *Remote) Close() error     { return nil }
