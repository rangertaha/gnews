// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/store"
)

// errNotSaved is returned for an article no database or server has.
var errNotSaved = errors.New("article not saved")

// savedArticles is where the saved-article tools read and review: the
// service's database, or the client's servers.
type savedArticles interface {
	search(ctx context.Context, in searchSavedIn) (searchSavedOut, error)
	get(ctx context.Context, rawURL string) (*articleOut, error)
	review(ctx context.Context, in reviewIn) (reviewOut, error)
}

type reviewIn struct {
	URL     string `json:"url" jsonschema:"the article URL (or its canonical URL)"`
	Read    *bool  `json:"read,omitempty" jsonschema:"mark read (true) or unread (false); leave out to keep"`
	Starred *bool  `json:"starred,omitempty" jsonschema:"star (true) or unstar (false); leave out to keep"`
}

type reviewOut struct {
	URL     string   `json:"url"`
	Read    bool     `json:"read"`
	Starred bool     `json:"starred"`
	Servers []string `json:"servers,omitempty" jsonschema:"the servers whose copy was changed"`
}

func parseDay(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("date %q: want YYYY-MM-DD", v)
	}
	return t, nil
}

func searchLimit(n int) int {
	if n <= 0 {
		return 20
	}
	return min(n, 500)
}

// storeSaved reads the service's own database.
type storeSaved struct{ st *store.Store }

func (s storeSaved) search(_ context.Context, in searchSavedIn) (searchSavedOut, error) {
	q := store.Query{Search: in.Search, Site: in.Site, Language: in.Language, Limit: searchLimit(in.Limit),
		Unread: in.UnreadOnly, Starred: in.StarredOnly}
	var err error
	if q.Since, err = parseDay(in.Since); err != nil {
		return searchSavedOut{}, err
	}
	if q.Until, err = parseDay(in.Until); err != nil {
		return searchSavedOut{}, err
	}
	total, err := s.st.CountArticles(q)
	if err != nil {
		return searchSavedOut{}, err
	}
	recs, err := s.st.ListArticles(q)
	if err != nil {
		return searchSavedOut{}, err
	}
	out := searchSavedOut{Total: total, Articles: []savedSummary{}}
	for _, r := range recs {
		sum := savedSummary{URL: r.URL, Title: r.Title, Site: r.Site, Authors: r.Authors, Summary: r.Summary,
			SavedAt: r.UpdatedAt.UTC().Format(time.RFC3339), Read: r.Read, Starred: r.Starred}
		if r.PublishDate != nil {
			sum.PublishDate = r.PublishDate.Format(time.RFC3339)
		}
		out.Articles = append(out.Articles, sum)
	}
	return out, nil
}

func (s storeSaved) get(_ context.Context, rawURL string) (*articleOut, error) {
	r, err := s.st.GetArticle(rawURL)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", errNotSaved, rawURL)
	}
	if err != nil {
		return nil, err
	}
	a := r.Newspaper()
	out := &articleOut{
		URL: a.URL, Title: a.Title, Authors: nonNil(a.Authors), Language: a.Language,
		SiteName: a.SiteName, Description: a.Description, CanonicalURL: a.CanonicalURL,
		TopImage: a.TopImage, Tags: a.Tags, Keywords: a.Keywords, Summary: a.Summary,
		Text: a.Text, WordCount: r.WordCount, LooksComplete: true,
	}
	if r.PublishDate != nil {
		out.PublishDate = r.PublishDate.Format(time.RFC3339)
	}
	for _, e := range a.Entities {
		out.Entities = append(out.Entities, entityOut(e))
	}
	return out, nil
}

func (s storeSaved) review(_ context.Context, in reviewIn) (reviewOut, error) {
	r, err := s.st.GetArticle(in.URL)
	if errors.Is(err, store.ErrNotFound) {
		return reviewOut{}, fmt.Errorf("%w: %s", errNotSaved, in.URL)
	}
	if err != nil {
		return reviewOut{}, err
	}
	if err := s.st.SetFlags(r.ID, in.Read, in.Starred); err != nil {
		return reviewOut{}, err
	}
	out := reviewOut{URL: r.URL, Read: r.Read, Starred: r.Starred}
	if in.Read != nil {
		out.Read = *in.Read
	}
	if in.Starred != nil {
		out.Starred = *in.Starred
	}
	return out, nil
}

// poolSaved reads the client's servers.
type poolSaved struct{ p *client.Pool }

func (s poolSaved) servers(name string) ([]string, error) {
	if name == "" || name == "*" {
		return nil, nil // every server
	}
	for _, sv := range s.p.Servers() {
		if sv.Name == name {
			return []string{name}, nil
		}
	}
	return nil, fmt.Errorf("no server %q (see list_servers)", name)
}

func (s poolSaved) search(ctx context.Context, in searchSavedIn) (searchSavedOut, error) {
	names, err := s.servers(in.Server)
	if err != nil {
		return searchSavedOut{}, err
	}
	o := client.ListOptions{Search: in.Search, Site: in.Site, Language: in.Language,
		UnreadOnly: in.UnreadOnly, StarredOnly: in.StarredOnly}
	if o.Since, err = parseDay(in.Since); err != nil {
		return searchSavedOut{}, err
	}
	if o.Until, err = parseDay(in.Until); err != nil {
		return searchSavedOut{}, err
	}
	n := searchLimit(in.Limit)
	o.PageSize = n
	v := s.p.View(o, names...)
	items, err := v.Items(ctx, 0, n)
	if err != nil {
		return searchSavedOut{}, err
	}
	out := searchSavedOut{Articles: []savedSummary{}}
	for _, err := range v.Errors() {
		out.LeftOut = append(out.LeftOut, err.Error())
	}
	if len(items) == 0 && len(out.LeftOut) > 0 && (len(names) == 1 || len(out.LeftOut) == len(s.p.Servers())) {
		return searchSavedOut{}, fmt.Errorf("no server answered: %v", out.LeftOut)
	}
	total, exact := v.Total()
	out.Total, out.TotalEstimate = total, !exact
	for _, it := range items {
		sum := savedSummary{URL: it.URL, Title: it.Title, Site: it.Site, Authors: it.Authors, Summary: it.Summary,
			SavedAt: it.Saved.UTC().Format(time.RFC3339), Read: it.Read, Starred: it.Starred}
		if !it.Published.IsZero() {
			sum.PublishDate = it.Published.Format(time.RFC3339)
		}
		for _, cp := range it.Copies {
			sum.Servers = append(sum.Servers, cp.Server)
		}
		out.Articles = append(out.Articles, sum)
	}
	return out, nil
}

func clientArticleOut(a *client.Article) *articleOut {
	out := &articleOut{
		URL: a.URL, Title: a.Title, Authors: nonNil(a.Authors), Language: a.Language, SiteName: a.Site,
		Description: a.Description, CanonicalURL: a.CanonicalURL, TopImage: a.TopImage, Keywords: a.Keywords,
		Summary: a.Summary, Text: a.Text, WordCount: a.WordCount, LooksComplete: true,
	}
	if !a.Published.IsZero() {
		out.PublishDate = a.Published.Format(time.RFC3339)
	}
	for _, e := range a.Entities {
		out.Entities = append(out.Entities, entityOut{Text: e.Text, Type: e.Type, Count: e.Count})
	}
	return out
}

func (s poolSaved) lookup(ctx context.Context, rawURL string) (client.Item, error) {
	it, err := s.p.Lookup(ctx, rawURL)
	if errors.Is(err, client.ErrNotFound) {
		return client.Item{}, fmt.Errorf("%w: %w", errNotSaved, err)
	}
	return it, err
}

func (s poolSaved) get(ctx context.Context, rawURL string) (*articleOut, error) {
	it, err := s.lookup(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return clientArticleOut(&it.Article), nil
}

func (s poolSaved) review(ctx context.Context, in reviewIn) (reviewOut, error) {
	it, err := s.lookup(ctx, in.URL)
	if err != nil {
		return reviewOut{}, err
	}
	if err := s.p.SetFlags(ctx, it, in.Read, in.Starred); err != nil {
		return reviewOut{}, err
	}
	out := reviewOut{URL: it.URL, Read: it.Read, Starred: it.Starred}
	if in.Read != nil {
		out.Read = *in.Read
	}
	if in.Starred != nil {
		out.Starred = *in.Starred
	}
	for _, cp := range it.Copies {
		out.Servers = append(out.Servers, cp.Server)
	}
	return out, nil
}

// addSavedTools adds the tools that read and review saved articles.
func (t *mcpTools) addSavedTools(srv *mcp.Server) {
	where := "the database"
	if t.pool != nil {
		where = "the newspaper servers (all of them as one list, each article once, unless server is given)"
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "search_saved_articles",
		Title: "Search saved articles",
		Description: "Search the articles saved on " + where + ". Returns titles, URLs, dates, summaries " +
			"and read/starred state, newest first.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: searchSavedSchema(t.pool != nil),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in searchSavedIn) (*mcp.CallToolResult, searchSavedOut, error) {
		out, err := t.saved.search(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_saved_article",
		Title:       "Get a saved article",
		Description: "Return a saved article in full, by URL, without downloading it again.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: getSavedSchema(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getSavedIn) (*mcp.CallToolResult, *articleOut, error) {
		out, err := t.saved.get(ctx, in.URL)
		if err != nil {
			return nil, nil, err
		}
		limitText(out, in.MaxChars)
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "review_article",
		Title: "Mark read or star",
		Description: "Mark a saved article read or unread, and star or unstar it, on every server that has it. " +
			"Leave a field out to keep it as it is.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[reviewIn](func(p map[string]*jsonschema.Schema) {
			uriFormat(p["url"])
			p["read"].Types, p["starred"].Types = nil, nil
			p["read"].Type, p["starred"].Type = "boolean", "boolean"
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in reviewIn) (*mcp.CallToolResult, reviewOut, error) {
		if in.Read == nil && in.Starred == nil {
			return nil, reviewOut{}, errors.New("give read, starred or both")
		}
		out, err := t.saved.review(ctx, in)
		return nil, out, err
	})
}

// Server tools, for newspaper mcp.

type serverIn struct {
	Server string `json:"server,omitempty" jsonschema:"a server's name from list_servers; default: the default server"`
}

type serverOut struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Default   bool   `json:"default"`
	Up        bool   `json:"up"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

type listServersOut struct {
	Servers []serverOut `json:"servers"`
}

type saveArticleIn struct {
	URL      string `json:"url" jsonschema:"the article URL (http or https)"`
	SkipNLP  bool   `json:"skip_nlp,omitempty" jsonschema:"skip keywords, summary and named entities"`
	MaxChars int    `json:"max_chars,omitempty" jsonschema:"truncate the returned text to this many characters (default 20000, -1 for no limit)"`
	serverIn
}

type collectIn struct {
	Site     string `json:"site,omitempty" jsonschema:"a news site's home or section URL to crawl"`
	Keyword  string `json:"gnews_keyword,omitempty" jsonschema:"instead of site: a Google News search"`
	Topic    string `json:"gnews_topic,omitempty" jsonschema:"instead of site: a Google News topic"`
	Period   string `json:"gnews_period,omitempty" jsonschema:"with a Google News search: only the last N hours/days, e.g. 12h, 7d"`
	Limit    int    `json:"limit,omitempty" jsonschema:"at most this many new articles (default: the server's)"`
	Homepage bool   `json:"only_homepage,omitempty" jsonschema:"with site: links from the homepage only (faster)"`
	serverIn
}

type runOut struct {
	ID       uint64 `json:"id"`
	Job      string `json:"job"`
	Started  string `json:"started"`
	Finished string `json:"finished,omitempty"`
	Found    int    `json:"found"`
	New      int    `json:"new"`
	Saved    int    `json:"saved"`
	Failed   int    `json:"failed"`
	Skipped  int    `json:"skipped"`
	Error    string `json:"error,omitempty"`
}

type jobOut struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind" jsonschema:"site or gnews"`
	Target   string  `json:"target"`
	Schedule string  `json:"schedule"`
	Running  bool    `json:"running"`
	NextRun  string  `json:"next_run,omitempty"`
	LastRun  *runOut `json:"last_run,omitempty"`
}

type listJobsOut struct {
	Server string   `json:"server"`
	Jobs   []jobOut `json:"jobs"`
}

type runJobIn struct {
	Name string `json:"name" jsonschema:"the job's name from list_jobs"`
	serverIn
}

type runJobOut struct {
	Server  string `json:"server"`
	Job     string `json:"job"`
	Started bool   `json:"started"`
}

func fromRun(r *client.Run) *runOut {
	if r == nil {
		return nil
	}
	out := &runOut{ID: r.ID, Job: r.Job, Started: r.Started.UTC().Format(time.RFC3339), Found: r.Found,
		New: r.New, Saved: r.Saved, Failed: r.Failed, Skipped: r.Skipped, Error: r.Error}
	if r.Finished != nil {
		out.Finished = r.Finished.UTC().Format(time.RFC3339)
	}
	return out
}

// server returns the named server's client, or the default's.
func (t *mcpTools) server(name string) (*client.Client, string, error) {
	if name == "" {
		name = t.pool.Current().Name
	}
	c, err := t.pool.Client(name)
	if err != nil {
		return nil, "", fmt.Errorf("%w (see list_servers)", err)
	}
	return c, name, nil
}

// addServerTools adds the tools that act on the client's servers.
func (t *mcpTools) addServerTools(srv *mcp.Server) {
	serverSchema := func(p map[string]*jsonschema.Schema) {
		var names []any
		for _, s := range t.pool.Servers() {
			names = append(names, s.Name)
		}
		if len(names) > 0 {
			p["server"].Enum = names
		}
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_servers",
		Title:       "List newspaper servers",
		Description: "List the newspaper servers this client knows, which one is the default, and whether each answers.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, listServersOut, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cur := t.pool.Current().Name
		out := listServersOut{Servers: []serverOut{}}
		for _, st := range t.pool.Status(ctx) {
			s := serverOut{Name: st.Name, URL: st.URL, Default: st.Name == cur, Up: st.Up()}
			if st.Up() {
				s.LatencyMS = st.Latency.Milliseconds()
			} else {
				s.Error = st.Err.Error()
			}
			out.Servers = append(out.Servers, s)
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "save_article",
		Title: "Save an article on a server",
		Description: "Have a newspaper server download, extract and save an article, and return it. " +
			"Use extract_article instead to read an article without saving it.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(true)},
		InputSchema: schemaFor[saveArticleIn](func(p map[string]*jsonschema.Schema) {
			uriFormat(p["url"])
			p["max_chars"].Minimum = minimum(-1)
			serverSchema(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in saveArticleIn) (*mcp.CallToolResult, *articleOut, error) {
		if err := t.checkURL(in.URL); err != nil {
			return nil, nil, err
		}
		c, _, err := t.server(in.Server)
		if err != nil {
			return nil, nil, err
		}
		a, err := c.Fetch(ctx, in.URL, !in.SkipNLP)
		if err != nil {
			return nil, nil, err
		}
		out := clientArticleOut(a)
		limitText(out, in.MaxChars)
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "collect_articles",
		Title: "Collect new articles on a server",
		Description: "Have a newspaper server crawl a site, or run a Google News search, and save the articles it " +
			"has not saved yet. Waits until it is done and returns the counts. Give site, or a gnews_keyword or gnews_topic.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(true)},
		InputSchema: schemaFor[collectIn](func(p map[string]*jsonschema.Schema) {
			uriFormat(p["site"])
			var topics []any
			for _, tp := range newspaper.GoogleNewsTopics {
				topics = append(topics, tp)
			}
			p["gnews_topic"].Enum = topics
			p["gnews_period"].Pattern = `^[1-9][0-9]*[hdmy]$`
			p["limit"].Minimum = minimum(0)
			serverSchema(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in collectIn) (*mcp.CallToolResult, *runOut, error) {
		req := client.CollectRequest{Site: in.Site, OnlyHomepage: in.Homepage, Limit: in.Limit}
		switch {
		case in.Site != "" && (in.Keyword != "" || in.Topic != ""):
			return nil, nil, errors.New("give site or a Google News search, not both")
		case in.Site != "":
			if err := t.checkURL(in.Site); err != nil {
				return nil, nil, err
			}
		case in.Keyword != "" || in.Topic != "":
			req.GNews = &client.GNewsQuery{Keyword: in.Keyword, Topic: in.Topic, Period: in.Period}
		default:
			return nil, nil, errors.New("give site, gnews_keyword or gnews_topic")
		}
		c, _, err := t.server(in.Server)
		if err != nil {
			return nil, nil, err
		}
		run, err := c.Collect(ctx, req)
		if err != nil {
			return nil, nil, err
		}
		if run, err = c.Wait(ctx, run.ID); err != nil {
			return nil, nil, err
		}
		return nil, fromRun(run), nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_jobs",
		Title:       "List scheduled jobs",
		Description: "List a server's scheduled collection jobs, with their schedule, next run and last run.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[serverIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, listJobsOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, listJobsOut{}, err
		}
		jobs, err := c.Jobs(ctx)
		if err != nil {
			return nil, listJobsOut{}, err
		}
		out := listJobsOut{Server: name, Jobs: []jobOut{}}
		for _, j := range jobs {
			o := jobOut{Name: j.Name, Kind: j.Kind, Target: j.Target, Schedule: j.Schedule, Running: j.Running,
				LastRun: fromRun(j.LastRun)}
			if j.NextRun != nil {
				o.NextRun = j.NextRun.UTC().Format(time.RFC3339)
			}
			out.Jobs = append(out.Jobs, o)
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "run_job",
		Title:       "Run a job now",
		Description: "Start one of a server's scheduled jobs now, without waiting for it. Check it later with list_jobs.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(true)},
		InputSchema: schemaFor[runJobIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in runJobIn) (*mcp.CallToolResult, runJobOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, runJobOut{}, err
		}
		if err := c.RunJob(ctx, in.Name); err != nil {
			return nil, runJobOut{}, err
		}
		return nil, runJobOut{Server: name, Job: in.Name, Started: true}, nil
	})
}
