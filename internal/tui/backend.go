// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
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
	Watch    string // only articles this server watch matched
	Limit    int
	Offset   int
}

// AllServers is the scope that reads every server at once.
const AllServers = "*"

// Backend is where the reader gets its articles.
type Backend interface {
	List(ctx context.Context, f Filter) ([]service.ArticleSummary, int64, error)
	Get(ctx context.Context, id uint) (*store.Article, error)
	Sites(ctx context.Context) ([]store.SiteSummary, error)
	SetFlags(ctx context.Context, id uint, read, starred *bool) error
	Delete(ctx context.Context, id uint) error
	// Fetch downloads, saves and returns one article.
	Fetch(ctx context.Context, rawURL string) (*store.Article, error)
	// Collect crawls a site, saves the new articles, and returns when it is
	// done.
	Collect(ctx context.Context, req service.CollectRequest) (*store.JobRun, error)
	// Find searches the news here with the configured provider and sends
	// the results to the server, which saves them and makes their sites
	// news sources. It returns when they are saved, with how many sources
	// were new.
	Find(ctx context.Context, words string) (*store.JobRun, int, error)
	// Servers lists the servers and their state, and the scope in use: a
	// server's name or AllServers.
	Servers(ctx context.Context) ([]client.Status, string)
	// Use reads from the server called name, or from every server with
	// AllServers.
	Use(name string) error
	// Location says where the articles come from, for the status bar.
	Location() string
	// Skipped lists the servers the last List left out because they did
	// not answer.
	Skipped() []string
	Close() error
}

// Pool reads from the servers of a client configuration through the
// client library: one server, or all of them as one de-duplicated list.
type Pool struct {
	p *client.Pool

	mu      sync.Mutex
	scope   string
	view    *client.View
	viewFor Filter // the view's filter, without paging
	skipped []string
	ids     map[client.Copy]uint
	items   map[uint]client.Item
	nextID  uint
}

// NewPool reads from p's current server. Close closes p.
func NewPool(p *client.Pool) *Pool {
	return &Pool{p: p, scope: p.Current().Name, ids: map[client.Copy]uint{}, items: map[uint]client.Item{}}
}

// id gives an item a stable reader ID, by any of its copies: a copy found
// on a later page can become the item's first.
func (b *Pool) id(it client.Item) uint {
	var id uint
	for _, cp := range it.Copies {
		if have, ok := b.ids[cp]; ok {
			id = have
			break
		}
	}
	if id == 0 {
		b.nextID++
		id = b.nextID
	}
	for _, cp := range it.Copies {
		b.ids[cp] = id
	}
	b.items[id] = it
	return id
}

func (b *Pool) item(id uint) (client.Item, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	it, ok := b.items[id]
	if !ok {
		return client.Item{}, fmt.Errorf("%w: article %d", client.ErrNotFound, id)
	}
	return it, nil
}

func (b *Pool) servers() []string {
	if b.scope == AllServers {
		return nil // every server
	}
	return []string{b.scope}
}

func (b *Pool) List(ctx context.Context, f Filter) ([]service.ArticleSummary, int64, error) {
	key := f
	key.Offset, key.Limit = 0, 0
	b.mu.Lock()
	if b.view == nil || f.Offset == 0 || key != b.viewFor {
		b.view = b.p.View(client.ListOptions{Site: f.Site, Language: f.Language, Since: f.Since, Search: f.Search,
			UnreadOnly: f.Unread, StarredOnly: f.Starred, Watch: f.Watch}, b.servers()...)
		b.viewFor = key
	}
	v := b.view
	b.mu.Unlock()

	items, err := v.Items(ctx, f.Offset, f.Limit)
	if err != nil {
		return nil, 0, err
	}
	errs := v.Errors()
	if len(errs) > 0 && (b.scope != AllServers || len(errs) == len(b.p.Servers())) {
		return nil, 0, errors.Join(errs...)
	}
	skipped := make([]string, len(errs))
	for i, err := range errs {
		skipped[i], _, _ = strings.Cut(err.Error(), ":")
	}
	total, _ := v.Total()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.skipped = skipped
	out := make([]service.ArticleSummary, len(items))
	for i, it := range items {
		a := it.Article
		out[i] = service.ArticleSummary{ID: b.id(it), URL: a.URL, Title: a.Title, Site: a.Site, Authors: a.Authors,
			PublishDate: timePtr(a.Published), Language: a.Language, Summary: a.Summary, Keywords: a.Keywords,
			TopImage: a.TopImage, WordCount: a.WordCount, SavedAt: a.Saved, Read: it.Read, Starred: it.Starred}
	}
	return out, total, nil
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func toStore(a *client.Article, id uint) *store.Article {
	out := &store.Article{ID: id, URL: a.URL, CanonicalURL: a.CanonicalURL, Title: a.Title, Site: a.Site,
		Authors: a.Authors, PublishDate: timePtr(a.Published), Language: a.Language, Description: a.Description,
		Summary: a.Summary, Keywords: a.Keywords, TopImage: a.TopImage, WordCount: a.WordCount, Text: a.Text,
		Read: a.Read, Starred: a.Starred}
	out.UpdatedAt = a.Saved
	for _, e := range a.Entities {
		out.Entities = append(out.Entities, newspaper.Entity{Text: e.Text, Type: e.Type, Count: e.Count})
	}
	return out
}

func (b *Pool) Get(ctx context.Context, id uint) (*store.Article, error) {
	it, err := b.item(id)
	if err != nil {
		return nil, err
	}
	a, err := b.p.Article(ctx, it)
	if err != nil {
		return nil, err
	}
	out := toStore(a, id)
	out.Read, out.Starred = out.Read || it.Read, out.Starred || it.Starred
	return out, nil
}

func (b *Pool) Sites(ctx context.Context) ([]store.SiteSummary, error) {
	names := b.servers()
	if names == nil {
		for _, s := range b.p.Servers() {
			names = append(names, s.Name)
		}
	}
	bySite := map[string]*store.SiteSummary{}
	var order []string
	var errs []error
	for _, name := range names {
		c, err := b.p.Client(name)
		var sites []client.Site
		if err == nil {
			sites, err = c.Sites(ctx)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		for _, s := range sites {
			have, ok := bySite[s.Site]
			if !ok {
				have = &store.SiteSummary{Site: s.Site}
				bySite[s.Site] = have
				order = append(order, s.Site)
			}
			have.Articles += s.Articles
			have.Unread += s.Unread
			if s.Latest.After(have.Latest) {
				have.Latest = s.Latest
			}
		}
	}
	if len(errs) == len(names) && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	out := make([]store.SiteSummary, len(order))
	for i, site := range order {
		out[i] = *bySite[site]
	}
	return out, nil
}

func (b *Pool) SetFlags(ctx context.Context, id uint, read, starred *bool) error {
	it, err := b.item(id)
	if err != nil {
		return err
	}
	if err := b.p.SetFlags(ctx, it, read, starred); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if read != nil {
		it.Read = *read
	}
	if starred != nil {
		it.Starred = *starred
	}
	b.items[id] = it
	if b.view != nil {
		if i := b.view.Find(it.Copies[0]); i >= 0 {
			b.view.Update(i, func(x *client.Item) { x.Read, x.Starred = it.Read, it.Starred })
		}
	}
	return nil
}

func (b *Pool) Delete(ctx context.Context, id uint) error {
	it, err := b.item(id)
	if err != nil {
		return err
	}
	if err := b.p.Delete(ctx, it); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.items, id)
	if b.view != nil {
		if i := b.view.Find(it.Copies[0]); i >= 0 {
			b.view.Remove(i)
		}
	}
	return nil
}

// writerName is the server new articles are saved on: the one in use, or
// the first in client.yaml when reading them all.
func (b *Pool) writerName() string {
	b.mu.Lock()
	scope := b.scope
	b.mu.Unlock()
	if scope != AllServers {
		return scope
	}
	if servers := b.p.Servers(); len(servers) > 0 {
		return servers[0].Name
	}
	return ""
}

func (b *Pool) writer() (*client.Client, error) { return b.p.Client(b.writerName()) }

func (b *Pool) Fetch(ctx context.Context, rawURL string) (*store.Article, error) {
	c, err := b.writer()
	if err != nil {
		return nil, err
	}
	a, err := c.Fetch(ctx, rawURL, true)
	if err != nil {
		return nil, err
	}
	server := b.writerName()
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.id(client.Item{Article: *a, Copies: []client.Copy{{Server: server, ID: a.ID}}})
	return toStore(a, id), nil
}

func (b *Pool) Collect(ctx context.Context, req service.CollectRequest) (*store.JobRun, error) {
	c, err := b.writer()
	if err != nil {
		return nil, err
	}
	in := client.CollectRequest{Site: req.Site, OnlyHomepage: req.OnlyHomepage, OnlyInPath: req.OnlyInPath,
		Language: req.Language, NoNLP: req.NLP != nil && !*req.NLP, Limit: req.Limit}
	run, err := c.Collect(ctx, in)
	if err != nil {
		return nil, err
	}
	return waitRun(ctx, c, run)
}

// findResults is how many search results Find sends.
const findResults = 30

func (b *Pool) Find(ctx context.Context, words string) (*store.JobRun, int, error) {
	c, err := b.writer()
	if err != nil {
		return nil, 0, err
	}
	cfg := b.p.Config()
	provider, q := cfg.SearchQuery("", newspaper.SearchQuery{Keyword: words, MaxResults: findResults})
	found, err := newspaper.SearchNews(ctx, provider, nil, q)
	if err != nil {
		return nil, 0, err
	}
	if len(found) == 0 {
		return &store.JobRun{}, 0, nil
	}
	added, err := c.AddArticles(ctx, client.QueryLabel(provider, q), client.Links(found), false)
	if err != nil {
		return nil, 0, err
	}
	run, err := waitRun(ctx, c, added.Run)
	return run, added.NewSources, err
}

func waitRun(ctx context.Context, c *client.Client, run *client.Run) (*store.JobRun, error) {
	run, err := c.Wait(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	return &store.JobRun{ID: uint(min(run.ID, uint64(^uint32(0)))), Job: run.Job, Trigger: run.Trigger, StartedAt: run.Started,
		FinishedAt: run.Finished, Found: run.Found, New: run.New, Saved: run.Saved, Failed: run.Failed,
		Skipped: run.Skipped, Error: run.Error}, nil
}

func (b *Pool) Servers(ctx context.Context) ([]client.Status, string) {
	b.mu.Lock()
	scope := b.scope
	b.mu.Unlock()
	return b.p.Status(ctx), scope
}

func (b *Pool) Use(name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if name != AllServers {
		s, err := b.p.Use(name)
		if err != nil {
			return err
		}
		name = s.Name
	}
	b.scope, b.view = name, nil
	return nil
}

func (b *Pool) Location() string {
	b.mu.Lock()
	scope := b.scope
	b.mu.Unlock()
	if scope == AllServers {
		return "all servers (" + strconv.Itoa(len(b.p.Servers())) + ")"
	}
	for _, s := range b.p.Servers() {
		if s.Name == scope {
			if s.URL == s.Name || strings.HasPrefix(s.URL, "unix:") || s.URL == "local" {
				return s.Name
			}
			return s.Name + " · " + s.URL
		}
	}
	return scope
}

func (b *Pool) Skipped() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.skipped)
}

func (b *Pool) Close() error { return b.p.Close() }
