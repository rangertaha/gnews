// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Pool is the servers of a client configuration. It reads from one server
// at a time, the current one, or from several at once as one list with the
// duplicates merged (View). Connections are opened on first use. A Pool is
// safe for concurrent use.
type Pool struct {
	mu      sync.Mutex
	servers []Server
	clients map[string]*Client
	current string
	cfg     *Config
}

// Config is the configuration the pool was made from.
func (p *Pool) Config() *Config { return p.cfg }

// NewPool returns a pool of cfg's servers. The current server is cfg's
// default (see Config.Server), when there is one.
func NewPool(cfg *Config) *Pool {
	p := &Pool{servers: slices.Clone(cfg.Servers), clients: map[string]*Client{}, cfg: cfg}
	if s, err := cfg.Server(""); err == nil {
		p.add(s)
		p.current = s.Name
	}
	return p
}

// add puts s in the pool if no server has its name. p.mu must be held, or
// p not yet shared.
func (p *Pool) add(s Server) {
	for _, have := range p.servers {
		if have.Name == s.Name {
			return
		}
	}
	p.servers = append(p.servers, s)
}

// Servers lists the servers, in the configuration's order.
func (p *Pool) Servers() []Server {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.servers)
}

// Current is the server reads go to. Its Name is empty when there is none.
func (p *Pool) Current() Server {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, _ := p.find(p.current)
	return s
}

func (p *Pool) find(name string) (Server, bool) {
	for _, s := range p.servers {
		if s.Name == name {
			return s, true
		}
	}
	return Server{}, false
}

// Use makes the server called name current. name may also be a URL,
// "unix:PATH" or "local" not in the configuration: the server is added to
// the pool under that name.
func (p *Pool) Use(name string) (Server, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.find(name)
	if !ok {
		if err := checkURL(name); err != nil || name == "" {
			return Server{}, fmt.Errorf("no server %q", name)
		}
		s = Server{Name: name, URL: name}
		p.add(s)
	}
	p.current = s.Name
	return s, nil
}

// Client returns the client for the server called name, or for the current
// server when name is empty.
func (p *Pool) Client(name string) (*Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if name == "" {
		name = p.current
	}
	if c, ok := p.clients[name]; ok {
		return c, nil
	}
	s, ok := p.find(name)
	if !ok {
		return nil, fmt.Errorf("%w: no server %q", ErrInvalidArgument, name)
	}
	c, err := New(s.URL)
	if err != nil {
		return nil, fmt.Errorf("server %s: %w", s.Name, err)
	}
	p.clients[name] = c
	return c, nil
}

// Close closes every connection.
func (p *Pool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.clients {
		_ = c.Close()
	}
	clear(p.clients)
	return nil
}

// Status is a server's state as Ping found it.
type Status struct {
	Server
	Target  string        // where the client connects: unix:PATH or the URL
	Err     error         // nil when the server answered
	Latency time.Duration // how long it took to answer
}

// Up reports whether the server answered.
func (s Status) Up() bool { return s.Err == nil }

// Status pings every server at once and returns their states, in the
// configuration's order.
func (p *Pool) Status(ctx context.Context) []Status {
	servers := p.Servers()
	out := make([]Status, len(servers))
	var wg sync.WaitGroup
	for i, s := range servers {
		out[i].Server = s
		wg.Go(func() {
			c, err := p.Client(s.Name)
			if err != nil {
				out[i].Err = err
				return
			}
			out[i].Target = c.Target()
			start := time.Now()
			out[i].Err = c.Ping(ctx)
			out[i].Latency = time.Since(start)
		})
	}
	wg.Wait()
	return out
}

// Copy is one server's copy of an article.
type Copy struct {
	Server string
	ID     uint64
}

// Item is an article in a combined view: its fullest copy (most words),
// and where every copy is, that one first. Read and Starred are set, and Watches merged, when
// any copy is.
type Item struct {
	Article
	Copies []Copy
}

// Article returns the item's article in full, from the first of its
// copies whose server answers.
func (p *Pool) Article(ctx context.Context, it Item) (*Article, error) {
	var errs []error
	for _, cp := range it.Copies {
		c, err := p.Client(cp.Server)
		if err == nil {
			var a *Article
			if a, err = c.Article(ctx, cp.ID); err == nil {
				return a, nil
			}
		}
		errs = append(errs, fmt.Errorf("%s: %w", cp.Server, err))
	}
	if len(errs) == 0 {
		return nil, fmt.Errorf("%w: the item has no copies", ErrNotFound)
	}
	return nil, errors.Join(errs...)
}

// Lookup finds the article saved from rawURL on each of the named servers,
// or on every server when none is named, and returns it as an item: the
// fullest copy, and every copy. Servers that do not answer are skipped; it
// fails with ErrNotFound when no server that answered has the article.
func (p *Pool) Lookup(ctx context.Context, rawURL string, servers ...string) (Item, error) {
	if len(servers) == 0 {
		for _, s := range p.Servers() {
			servers = append(servers, s.Name)
		}
	}
	var it Item
	var errs []error
	for _, name := range servers {
		c, err := p.Client(name)
		var a *Article
		if err == nil {
			a, err = c.ArticleByURL(ctx, rawURL)
		}
		switch {
		case errors.Is(err, ErrNotFound):
			continue
		case err != nil:
			if errors.Is(err, ErrInvalidArgument) {
				return Item{}, err
			}
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		cp := Copy{Server: name, ID: a.ID}
		read, starred, watches := it.Read || a.Read, it.Starred || a.Starred, mergeWatches(it.Watches, a.Watches)
		if len(it.Copies) == 0 || a.WordCount > it.WordCount {
			it.Article = *a
			it.Copies = append([]Copy{cp}, it.Copies...)
		} else {
			it.Copies = append(it.Copies, cp)
		}
		it.Read, it.Starred, it.Watches = read, starred, watches
	}
	if len(it.Copies) == 0 {
		errs = append([]error{fmt.Errorf("%w: no server has %s", ErrNotFound, rawURL)}, errs...)
		return Item{}, errors.Join(errs...)
	}
	return it, nil
}

// SetFlags sets the read and starred flags of every copy of the item; nil
// leaves a flag as it is.
func (p *Pool) SetFlags(ctx context.Context, it Item, read, starred *bool) error {
	return p.eachCopy(it, func(c *Client, id uint64) error {
		_, err := c.SetFlags(ctx, id, read, starred)
		return err
	})
}

// Delete deletes every copy of the item.
func (p *Pool) Delete(ctx context.Context, it Item) error {
	return p.eachCopy(it, func(c *Client, id uint64) error {
		err := c.DeleteArticle(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	})
}

func (p *Pool) eachCopy(it Item, f func(*Client, uint64) error) error {
	var errs []error
	for _, cp := range it.Copies {
		c, err := p.Client(cp.Server)
		if err == nil {
			err = f(c, cp.ID)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", cp.Server, err))
		}
	}
	return errors.Join(errs...)
}

// View returns the articles matching o on the named servers, or on every
// server when none is named, as one list: in o's order, with each article
// once however many servers have it. It loads as it is read. o.PageToken
// is ignored.
func (p *Pool) View(o ListOptions, servers ...string) *View {
	if len(servers) == 0 {
		for _, s := range p.Servers() {
			servers = append(servers, s.Name)
		}
	}
	o.PageToken = ""
	if o.PageSize == 0 {
		o.PageSize = 100
	}
	v := &View{pool: p, opts: o, byURL: map[string]int{}, byTitle: map[string][]int{}}
	for _, name := range servers {
		v.feeds = append(v.feeds, &feed{server: name})
	}
	return v
}

// View is a merged, de-duplicated list of articles from several servers.
// It is safe for concurrent use.
type View struct {
	pool *Pool
	opts ListOptions

	mu      sync.Mutex
	feeds   []*feed
	items   []Item
	byURL   map[string]int   // DedupeURL → index in items
	byTitle map[string][]int // DedupeTitle → indexes in items
	dups    int64
}

// feed is one server's pages, read in order.
type feed struct {
	server string
	buf    []Article
	token  string
	total  int64
	done   bool
	err    error
}

// Items returns up to limit items from offset, loading pages from the
// servers as needed. A server that fails is left out, and its error is in
// Errors; the others carry on.
func (v *View) Items(ctx context.Context, offset, limit int) ([]Item, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for len(v.items) < offset+limit {
		f, err := v.next(ctx)
		if err != nil {
			return nil, err
		}
		if f == nil {
			break
		}
		a := f.buf[0]
		f.buf = f.buf[1:]
		v.merge(f.server, a)
	}
	if offset >= len(v.items) {
		return nil, nil
	}
	return slices.Clone(v.items[offset:min(offset+limit, len(v.items))]), nil
}

// next fills each live feed's buffer and returns the feed whose head comes
// first, or nil when every feed is done.
func (v *View) next(ctx context.Context) (*feed, error) {
	var best *feed
	for _, f := range v.feeds {
		if len(f.buf) == 0 && !f.done {
			if err := v.fill(ctx, f); err != nil {
				return nil, err
			}
		}
		if len(f.buf) == 0 {
			continue
		}
		if best == nil || before(v.opts.Order, f.buf[0], best.buf[0]) {
			best = f
		}
	}
	return best, nil
}

func (v *View) fill(ctx context.Context, f *feed) error {
	c, err := v.pool.Client(f.server)
	if err == nil {
		o := v.opts
		o.PageToken = f.token
		var page *Page
		if page, err = c.ListArticles(ctx, o); err == nil {
			f.buf, f.token, f.total = page.Articles, page.NextPageToken, page.Total
			f.done = page.NextPageToken == ""
			return nil
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.err, f.done = fmt.Errorf("%s: %w", f.server, err), true
	return nil
}

// before reports whether a comes before b in order o.
func before(o Order, a, b Article) bool {
	switch o {
	case BySaved:
		return a.Saved.After(b.Saved)
	case ByTitle:
		return strings.ToLower(a.Title) < strings.ToLower(b.Title)
	}
	switch {
	case a.Published.IsZero() != b.Published.IsZero():
		return !a.Published.IsZero() // undated last
	case !a.Published.Equal(b.Published):
		return a.Published.After(b.Published)
	}
	return a.Saved.After(b.Saved)
}

// sameStoryWindow is how far apart two copies of a story with the same
// headline may be published.
const sameStoryWindow = 48 * time.Hour

func (v *View) merge(server string, a Article) {
	cp := Copy{Server: server, ID: a.ID}
	ukey, tkey := DedupeURL(a), DedupeTitle(a.Title)
	at := -1
	if i, ok := v.byURL[ukey]; ok && ukey != "" {
		at = i
	} else if tkey != "" {
		for _, i := range v.byTitle[tkey] {
			if sameDay(v.items[i].Published, a.Published) {
				at = i
				break
			}
		}
	}
	if at >= 0 {
		it := &v.items[at]
		read, starred, watches := it.Read || a.Read, it.Starred || a.Starred, mergeWatches(it.Watches, a.Watches)
		if a.WordCount > it.WordCount {
			// The fuller copy stands for the article, and is read first.
			it.Article = a
			it.Copies = append([]Copy{cp}, it.Copies...)
		} else {
			it.Copies = append(it.Copies, cp)
		}
		it.Read, it.Starred, it.Watches = read, starred, watches
		v.dups++
		return
	}
	v.items = append(v.items, Item{Article: a, Copies: []Copy{cp}})
	i := len(v.items) - 1
	if ukey != "" {
		v.byURL[ukey] = i
	}
	if tkey != "" {
		v.byTitle[tkey] = append(v.byTitle[tkey], i)
	}
}

func sameDay(a, b time.Time) bool {
	if a.IsZero() || b.IsZero() {
		return a.IsZero() && b.IsZero()
	}
	d := a.Sub(b)
	return d < sameStoryWindow && d > -sameStoryWindow
}

// Total is how many items the view holds: exact once every server has been
// read to the end, else an estimate (the servers' totals less the
// duplicates seen so far).
func (v *View) Total() (n int64, exact bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	exact = true
	for _, f := range v.feeds {
		n += f.total
		if !f.done || len(f.buf) > 0 {
			exact = false
		}
	}
	if exact {
		return int64(len(v.items)), true
	}
	return max(n-v.dups, int64(len(v.items))), false
}

// Errors returns the errors of servers left out of the view.
func (v *View) Errors() []error {
	v.mu.Lock()
	defer v.mu.Unlock()
	var errs []error
	for _, f := range v.feeds {
		if f.err != nil {
			errs = append(errs, f.err)
		}
	}
	return errs
}

// Update applies f to the view's item at i, e.g. after SetFlags, so the
// view shows the change without reloading.
func (v *View) Update(i int, f func(*Item)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if i >= 0 && i < len(v.items) {
		f(&v.items[i])
	}
}

// Find returns the index of the loaded item with copy c, or -1.
func (v *View) Find(c Copy) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i, it := range v.items {
		if slices.Contains(it.Copies, c) {
			return i
		}
	}
	return -1
}

// Remove drops the view's item at i, e.g. after Delete.
func (v *View) Remove(i int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if i < 0 || i >= len(v.items) {
		return
	}
	v.items = slices.Delete(v.items, i, i+1)
	clear(v.byURL)
	clear(v.byTitle)
	for j, it := range v.items {
		if k := DedupeURL(it.Article); k != "" {
			v.byURL[k] = j
		}
		if k := DedupeTitle(it.Title); k != "" {
			v.byTitle[k] = append(v.byTitle[k], j)
		}
	}
	for _, f := range v.feeds {
		f.total = max(f.total-1, 0)
	}
}

// trackingParams are query parameters that do not change which article a
// URL names.
var trackingParams = []string{"utm_", "fbclid", "gclid", "mc_cid", "mc_eid", "ref", "cmpid", "ocid", "smid", "taid"}

// DedupeURL is the key two copies of an article share: its canonical URL,
// or its URL, without the scheme, "www.", the fragment, tracking
// parameters and a trailing slash, in lower case.
func DedupeURL(a Article) string {
	raw := a.CanonicalURL
	if raw == "" {
		raw = a.URL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSpace(raw))
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	q := u.Query()
	for k := range q {
		lk := strings.ToLower(k)
		for _, t := range trackingParams {
			if lk == t || (strings.HasSuffix(t, "_") && strings.HasPrefix(lk, t)) {
				q.Del(k)
			}
		}
	}
	key := host + strings.TrimRight(u.EscapedPath(), "/")
	if enc := q.Encode(); enc != "" {
		key += "?" + enc
	}
	return strings.ToLower(key)
}

// DedupeTitle is the key two copies of a story with the same headline
// share: its letters and digits in lower case, one space between words.
// Headlines of fewer than four words give no key: too many stories share
// them.
func DedupeTitle(title string) string {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(words) < 4 {
		return ""
	}
	return strings.Join(words, " ")
}

// mergeWatches is the watches of two copies, each once, in order.
func mergeWatches(a, b []string) []string {
	out := slices.Clone(a)
	for _, w := range b {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return out
}
