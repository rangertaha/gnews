// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/store"
)

// The mcp command serves the library as Model Context Protocol tools, so that
// AI agents can read news articles, crawl sites and search Google News.

func mcpCommand() *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "http", Usage: "serve streamable HTTP on `ADDR` (e.g. localhost:8080) instead of stdio"},
		&cli.BoolFlag{Name: "allow-file-urls", Usage: "let tools read file:// URLs from this machine"},
		&cli.IntFlag{Name: "threads", Aliases: []string{"t"}, Value: 8, Usage: "parallel downloads per tool call"},
		dbFlag(),
	}
	return &cli.Command{
		Name:  "mcp",
		Usage: "run an MCP server exposing article extraction tools to AI agents",
		Description: "Speaks MCP over stdin/stdout by default. Register it with an agent, e.g.\n" +
			"  claude mcp add newspaper -- newspaper mcp\n" +
			"Network flags set the defaults for every request the tools make.",
		Flags: append(flags, networkFlags()...),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			cfg, err := configFrom(cmd)
			if err != nil {
				return err
			}
			st, err := openStore(cmd)
			if err != nil {
				return err
			}
			if st != nil {
				defer func() { _ = st.Close() }()
			}
			srv := newMCPServer(cfg, cmd.Bool("allow-file-urls"), st)
			if addr := cmd.String("http"); addr != "" {
				h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
				_, _ = fmt.Fprintf(cmd.Root().ErrWriter, "newspaper: MCP server listening on http://%s\n", addr)
				hs := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
				go func() { <-ctx.Done(); _ = hs.Close() }()
				if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					return cli.Exit(err.Error(), exitRuntime)
				}
				return nil
			}
			if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
				return cli.Exit(err.Error(), exitRuntime)
			}
			return nil
		},
	}
}

// Tool inputs and outputs. The jsonschema tags become the tools' argument
// descriptions.

type articleOpts struct {
	Language   string `json:"language,omitempty" jsonschema:"ISO-639-1 language code; default is detected from the page"`
	SkipNLP    bool   `json:"skip_nlp,omitempty" jsonschema:"skip keywords, summary and named entities"`
	MaxChars   int    `json:"max_chars,omitempty" jsonschema:"truncate the article text to this many characters (default 20000, -1 for no limit)"`
	WithHTML   bool   `json:"include_html,omitempty" jsonschema:"also return the article body as cleaned HTML"`
	ReadMore   string `json:"read_more_xpath,omitempty" jsonschema:"XPath of a 'read more' link to follow to the full article"`
	Extractor  string `json:"extractor,omitempty" jsonschema:"body extractor: density (default) or hmm"`
	MaxKeyword int    `json:"max_keywords,omitempty" jsonschema:"maximum keywords (default 10)"`
}

type extractArticleIn struct {
	URL  string `json:"url" jsonschema:"the article URL (http or https)"`
	HTML string `json:"html,omitempty" jsonschema:"the page HTML, if already fetched; the URL is then only used to resolve links"`
	articleOpts
}

type extractArticlesIn struct {
	URLs []string `json:"urls" jsonschema:"article URLs (at most 50)"`
	articleOpts
}

type entityOut struct {
	Text  string `json:"text"`
	Type  string `json:"type"`
	Count int    `json:"count"`
}

type articleOut struct {
	URL           string      `json:"url"`
	Title         string      `json:"title"`
	Authors       []string    `json:"authors"`
	PublishDate   string      `json:"publish_date,omitempty"`
	Language      string      `json:"language"`
	SiteName      string      `json:"site_name,omitempty"`
	Description   string      `json:"description,omitempty"`
	CanonicalURL  string      `json:"canonical_url,omitempty"`
	TopImage      string      `json:"top_image,omitempty"`
	Tags          []string    `json:"tags,omitempty"`
	Keywords      []string    `json:"keywords,omitempty"`
	Summary       string      `json:"summary,omitempty"`
	Entities      []entityOut `json:"entities,omitempty"`
	Text          string      `json:"text"`
	TextTruncated bool        `json:"text_truncated,omitempty"`
	ArticleHTML   string      `json:"article_html,omitempty"`
	WordCount     int         `json:"word_count"`
	LooksComplete bool        `json:"looks_like_full_article" jsonschema:"false for teasers, index pages and very short pages"`
}

type batchItem struct {
	URL     string      `json:"url"`
	Article *articleOut `json:"article,omitempty"`
	Error   string      `json:"error,omitempty"`
}

type extractArticlesOut struct {
	Results []batchItem `json:"results"`
}

type discoverIn struct {
	URL          string `json:"url" jsonschema:"the news site's home or section URL"`
	OnlyHomepage bool   `json:"only_homepage,omitempty" jsonschema:"take links from the homepage only (faster)"`
	OnlyInPath   bool   `json:"only_in_path,omitempty" jsonschema:"keep only articles under the URL's path, e.g. one section"`
	Limit        int    `json:"limit,omitempty" jsonschema:"maximum article URLs to return (default 200)"`
}

type discoverOut struct {
	URL         string   `json:"url"`
	Brand       string   `json:"brand"`
	Description string   `json:"description,omitempty"`
	Categories  []string `json:"categories"`
	Feeds       []string `json:"feeds"`
	Articles    []string `json:"articles"`
}

type gnewsIn struct {
	Keyword    string   `json:"keyword,omitempty" jsonschema:"search terms"`
	Topic      string   `json:"topic,omitempty" jsonschema:"WORLD, NATION, BUSINESS, TECHNOLOGY, ENTERTAINMENT, SPORTS, SCIENCE or HEALTH"`
	Location   string   `json:"location,omitempty" jsonschema:"headlines for a place, e.g. Berlin"`
	Site       string   `json:"site,omitempty" jsonschema:"only results from this domain"`
	Country    string   `json:"country,omitempty" jsonschema:"country code (default US)"`
	Language   string   `json:"language,omitempty" jsonschema:"edition language (default en)"`
	Period     string   `json:"period,omitempty" jsonschema:"only the last N hours/days/months/years, e.g. 12h, 7d"`
	StartDate  string   `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD"`
	EndDate    string   `json:"end_date,omitempty" jsonschema:"YYYY-MM-DD"`
	MaxResults int      `json:"max_results,omitempty" jsonschema:"default 20"`
	Exclude    []string `json:"exclude_websites,omitempty" jsonschema:"domains to leave out"`
}

type gnewsOut struct {
	Results []newspaper.GoogleNewsResult `json:"results"`
}

type fulltextIn struct {
	HTML     string `json:"html" jsonschema:"the page HTML"`
	Language string `json:"language,omitempty" jsonschema:"ISO-639-1 code; default is detected"`
}

type fulltextOut struct {
	Text string `json:"text"`
}

type topicsIn struct {
	URLs   []string `json:"urls" jsonschema:"two or more article URLs (at most 50)"`
	Topics int      `json:"topics,omitempty" jsonschema:"number of topics (default 5)"`
	Words  int      `json:"words,omitempty" jsonschema:"words per topic (default 8)"`
}

type topicsOut struct {
	Topics   []newspaper.Topic `json:"topics"`
	Articles int               `json:"articles_used"`
	Skipped  []string          `json:"skipped,omitempty"`
}

type languagesOut struct {
	Languages []string `json:"languages"`
}

type searchSavedIn struct {
	Search   string `json:"search,omitempty" jsonschema:"words that must all appear in the title or text"`
	Site     string `json:"site,omitempty" jsonschema:"only articles from this host"`
	Language string `json:"language,omitempty" jsonschema:"ISO-639-1 code"`
	Since    string `json:"since,omitempty" jsonschema:"published on or after YYYY-MM-DD"`
	Until    string `json:"until,omitempty" jsonschema:"published before YYYY-MM-DD"`
	Limit    int    `json:"limit,omitempty" jsonschema:"maximum results (default 20)"`
}

type savedSummary struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Site        string   `json:"site"`
	PublishDate string   `json:"publish_date,omitempty"`
	Authors     []string `json:"authors,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	SavedAt     string   `json:"saved_at"`
}

type searchSavedOut struct {
	Total    int64          `json:"total"`
	Articles []savedSummary `json:"articles"`
}

type getSavedIn struct {
	URL      string `json:"url" jsonschema:"the article URL (or its canonical URL)"`
	MaxChars int    `json:"max_chars,omitempty" jsonschema:"truncate the text to this many characters (default 20000, -1 for no limit)"`
}

type mcpTools struct {
	cfg        *newspaper.Config
	allowFiles bool
	store      *store.Store // nil when no --db
}

func newMCPServer(cfg *newspaper.Config, allowFiles bool, st *store.Store) *mcp.Server {
	t := &mcpTools{cfg: cfg, allowFiles: allowFiles, store: st}
	srv := mcp.NewServer(&mcp.Implementation{Name: "newspaper", Title: "Newspaper", Version: newspaper.Version()}, &mcp.ServerOptions{
		Instructions: "Tools for reading news on the web. extract_article returns an article's clean text and " +
			"metadata without the page's navigation and ads. To find articles, use discover_source for a " +
			"known site or search_google_news for a subject, then extract_articles on the URLs you want.",
	})
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(true)}
	offline := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "extract_article",
		Title:       "Extract article",
		Description: "Download a news article and return its title, authors, publish date, clean body text, top image, keywords, summary and named entities.",
		Annotations: readOnly,
		InputSchema: articleSchema[extractArticleIn](),
	}, t.extractArticle)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "extract_articles",
		Title:       "Extract several articles",
		Description: "extract_article for up to 50 URLs at once, downloaded in parallel. Failures are reported per URL.",
		Annotations: readOnly,
		InputSchema: articleSchema[extractArticlesIn](),
	}, t.extractArticles)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "discover_source",
		Title:       "Discover a news site",
		Description: "Crawl a news site's homepage and sections and return its category pages, RSS/Atom feeds and article URLs. Does not download the articles.",
		Annotations: readOnly,
		InputSchema: discoverSchema(),
	}, t.discover)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "search_google_news",
		Title:       "Search Google News",
		Description: "Find recent articles through Google News: top stories (no arguments), a keyword search, a topic, a location, or one publisher. Returns titles, publishers, dates and article URLs.",
		Annotations: readOnly,
		InputSchema: gnewsSchema(),
	}, t.gnews)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "fulltext",
		Title:       "Article text from HTML",
		Description: "Extract only the article body text from HTML you already have. No network access.",
		Annotations: offline,
	}, t.fulltext)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "find_topics",
		Title:       "Find topics across articles",
		Description: "Download several articles and find their shared latent topics with LDA topic modeling.",
		Annotations: readOnly,
		InputSchema: topicsSchema(),
	}, t.topics)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_languages",
		Title:       "Supported languages",
		Description: "List the ISO-639-1 codes of the languages extraction and NLP support.",
		Annotations: offline,
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, languagesOut, error) {
		return nil, languagesOut{Languages: newspaper.Languages()}, nil
	})
	if st != nil {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "search_saved_articles",
			Title:       "Search saved articles",
			Description: "Search the articles saved in the local database (every article extracted through this server is saved). Returns titles, URLs, dates and summaries, newest first.",
			Annotations: offline,
			InputSchema: searchSavedSchema(),
		}, t.searchSaved)
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "get_saved_article",
			Title:       "Get a saved article",
			Description: "Return a saved article in full from the local database, without downloading it again.",
			Annotations: offline,
			InputSchema: getSavedSchema(),
		}, t.getSaved)
	}
	t.addResources(srv)
	t.addPrompts(srv)
	return srv
}

func (t *mcpTools) searchSaved(_ context.Context, _ *mcp.CallToolRequest, in searchSavedIn) (*mcp.CallToolResult, searchSavedOut, error) {
	q := store.Query{Search: in.Search, Site: in.Site, Language: in.Language, Limit: in.Limit}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	for _, d := range []struct {
		v   string
		dst *time.Time
	}{{in.Since, &q.Since}, {in.Until, &q.Until}} {
		if d.v != "" {
			tm, err := time.Parse("2006-01-02", d.v)
			if err != nil {
				return nil, searchSavedOut{}, fmt.Errorf("date %q: want YYYY-MM-DD", d.v)
			}
			*d.dst = tm
		}
	}
	total, err := t.store.CountArticles(q)
	if err != nil {
		return nil, searchSavedOut{}, err
	}
	recs, err := t.store.ListArticles(q)
	if err != nil {
		return nil, searchSavedOut{}, err
	}
	out := searchSavedOut{Total: total, Articles: []savedSummary{}}
	for _, r := range recs {
		s := savedSummary{URL: r.URL, Title: r.Title, Site: r.Site, Authors: r.Authors,
			Summary: r.Summary, SavedAt: r.UpdatedAt.UTC().Format(time.RFC3339)}
		if r.PublishDate != nil {
			s.PublishDate = r.PublishDate.Format(time.RFC3339)
		}
		out.Articles = append(out.Articles, s)
	}
	return nil, out, nil
}

func (t *mcpTools) getSaved(_ context.Context, _ *mcp.CallToolRequest, in getSavedIn) (*mcp.CallToolResult, *articleOut, error) {
	r, err := t.store.GetArticle(in.URL)
	if err != nil {
		return nil, nil, err
	}
	a := r.Newspaper()
	out := &articleOut{
		URL: a.URL, Title: a.Title, Authors: nonNil(a.Authors), Language: a.Language,
		SiteName: a.SiteName, Description: a.Description, CanonicalURL: a.CanonicalURL,
		TopImage: a.TopImage, Tags: a.Tags, Keywords: a.Keywords, Summary: a.Summary,
		Text: a.Text, WordCount: r.WordCount,
	}
	if r.PublishDate != nil {
		out.PublishDate = r.PublishDate.Format(time.RFC3339)
	}
	for _, e := range a.Entities {
		out.Entities = append(out.Entities, entityOut(e))
	}
	limitText(out, in.MaxChars)
	return nil, out, nil
}

// limitText truncates out.Text to max runes (default 20000, negative for no
// limit).
func limitText(out *articleOut, limit int) {
	if limit == 0 {
		limit = 20000
	}
	if limit > 0 && len([]rune(out.Text)) > limit {
		out.Text, out.TextTruncated = string([]rune(out.Text)[:limit]), true
	}
}

func ptr[T any](v T) *T { return &v }

// checkURL rejects anything but http(s), and file:// unless allowed.
func (t *mcpTools) checkURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return fmt.Errorf("invalid URL %q: no host", raw)
		}
		return nil
	case "file":
		if t.allowFiles {
			return nil
		}
		return errors.New("file:// URLs are disabled (start the server with --allow-file-urls)")
	}
	return fmt.Errorf("unsupported URL %q: want http or https", raw)
}

func (t *mcpTools) config(o articleOpts) (*newspaper.Config, error) {
	cfg := t.cfg.Clone()
	if o.Language != "" {
		cfg.Language = o.Language
	}
	if o.MaxKeyword > 0 {
		cfg.MaxKeywords = o.MaxKeyword
	}
	switch o.Extractor {
	case "", "density":
		cfg.Extractor = newspaper.ExtractorDensity
	case "hmm":
		cfg.Extractor = newspaper.ExtractorHMM
	default:
		return nil, fmt.Errorf("extractor %q: want density or hmm", o.Extractor)
	}
	return cfg, nil
}

func (t *mcpTools) article(rawURL, html string, o articleOpts, cfg *newspaper.Config) (*articleOut, error) {
	if err := t.checkURL(rawURL); err != nil {
		return nil, err
	}
	a := newspaper.NewArticleWithConfig(rawURL, cfg)
	a.ReadMoreLink = o.ReadMore
	if html != "" {
		a.SetHTML(html)
	} else if err := a.Download(); err != nil {
		return nil, err
	}
	if err := a.Parse(); err != nil {
		return nil, err
	}
	if !a.HasContent() {
		return nil, newspaper.ErrNoContent
	}
	if !o.SkipNLP {
		if err := a.NLP(); err != nil {
			return nil, err
		}
	}
	out := &articleOut{
		URL: a.URL, Title: a.Title, Authors: nonNil(a.Authors), Language: a.Language,
		SiteName: a.SiteName, Description: a.Description, CanonicalURL: a.CanonicalURL,
		TopImage: a.TopImage, Tags: a.Tags, Keywords: a.Keywords, Summary: a.Summary,
		Text: a.Text, WordCount: len(strings.Fields(a.Text)), LooksComplete: a.IsValidBody(),
	}
	if !a.PublishDate.IsZero() {
		out.PublishDate = a.PublishDate.Format(time.RFC3339)
	}
	for _, e := range a.Entities {
		out.Entities = append(out.Entities, entityOut(e))
	}
	if t.store != nil {
		if _, err := t.store.SaveArticle(a); err != nil {
			return nil, fmt.Errorf("saving to database: %w", err)
		}
	}
	limitText(out, o.MaxChars)
	if o.WithHTML {
		out.ArticleHTML = a.ArticleHTML
	}
	return out, nil
}

func (t *mcpTools) extractArticle(_ context.Context, _ *mcp.CallToolRequest, in extractArticleIn) (*mcp.CallToolResult, *articleOut, error) {
	cfg, err := t.config(in.articleOpts)
	if err != nil {
		return nil, nil, err
	}
	out, err := t.article(in.URL, in.HTML, in.articleOpts, cfg)
	return nil, out, err
}

func (t *mcpTools) extractArticles(ctx context.Context, _ *mcp.CallToolRequest, in extractArticlesIn) (*mcp.CallToolResult, extractArticlesOut, error) {
	if len(in.URLs) == 0 || len(in.URLs) > 50 {
		return nil, extractArticlesOut{}, errors.New("give between 1 and 50 URLs")
	}
	cfg, err := t.config(in.articleOpts)
	if err != nil {
		return nil, extractArticlesOut{}, err
	}
	res := make([]batchItem, len(in.URLs))
	idx := make([]int, len(in.URLs))
	for i := range idx {
		idx[i] = i
	}
	parallel(cfg.MaxConcurrency, idx, func(i int) {
		res[i].URL = in.URLs[i]
		if ctx.Err() != nil {
			res[i].Error = ctx.Err().Error()
			return
		}
		a, err := t.article(in.URLs[i], "", in.articleOpts, cfg)
		if err != nil {
			res[i].Error = err.Error()
			return
		}
		res[i].Article = a
	})
	return nil, extractArticlesOut{Results: res}, nil
}

func (t *mcpTools) discover(_ context.Context, _ *mcp.CallToolRequest, in discoverIn) (*mcp.CallToolResult, discoverOut, error) {
	if err := t.checkURL(in.URL); err != nil {
		return nil, discoverOut{}, err
	}
	cfg := t.cfg.Clone()
	cfg.MemoizeArticles = false
	limit := in.Limit
	if limit <= 0 {
		limit = 200
	}
	s := newspaper.NewSourceWithConfig(in.URL, cfg)
	if err := s.BuildWith(newspaper.BuildOptions{OnlyHomepage: in.OnlyHomepage, OnlyInPath: in.OnlyInPath, Limit: limit}); err != nil {
		return nil, discoverOut{}, err
	}
	return nil, discoverOut{
		URL: s.URL, Brand: s.Brand, Description: s.Description,
		Categories: nonNil(s.Categories), Feeds: nonNil(s.Feeds), Articles: nonNil(s.ArticleURLs()),
	}, nil
}

func (t *mcpTools) gnews(_ context.Context, _ *mcp.CallToolRequest, in gnewsIn) (*mcp.CallToolResult, gnewsOut, error) {
	cfg := t.cfg.Clone()
	cfg.Language = ""
	g := newspaper.NewGoogleNewsSource(cfg)
	if in.Country != "" {
		g.Country = in.Country
	}
	if in.Language != "" {
		g.Language = in.Language
	}
	g.Period, g.ExcludeWebsites, g.MaxResults = in.Period, in.Exclude, in.MaxResults
	if g.MaxResults <= 0 {
		g.MaxResults = 20
	}
	for _, d := range []struct {
		v   string
		dst *time.Time
	}{{in.StartDate, &g.StartDate}, {in.EndDate, &g.EndDate}} {
		if d.v != "" {
			tm, err := time.Parse("2006-01-02", d.v)
			if err != nil {
				return nil, gnewsOut{}, fmt.Errorf("date %q: want YYYY-MM-DD", d.v)
			}
			*d.dst = tm
		}
	}
	err := g.Build(newspaper.GoogleNewsQuery{Keyword: in.Keyword, Topic: in.Topic, Location: in.Location, Site: in.Site})
	if err != nil {
		return nil, gnewsOut{}, err
	}
	res := g.Results
	if res == nil {
		res = []newspaper.GoogleNewsResult{}
	}
	return nil, gnewsOut{Results: res}, nil
}

func (t *mcpTools) fulltext(_ context.Context, _ *mcp.CallToolRequest, in fulltextIn) (*mcp.CallToolResult, fulltextOut, error) {
	if strings.TrimSpace(in.HTML) == "" {
		return nil, fulltextOut{}, errors.New("html is empty")
	}
	return nil, fulltextOut{Text: newspaper.Fulltext(in.HTML, in.Language)}, nil
}

func (t *mcpTools) topics(_ context.Context, _ *mcp.CallToolRequest, in topicsIn) (*mcp.CallToolResult, topicsOut, error) {
	if len(in.URLs) < 2 || len(in.URLs) > 50 {
		return nil, topicsOut{}, errors.New("give between 2 and 50 URLs")
	}
	for _, u := range in.URLs {
		if err := t.checkURL(u); err != nil {
			return nil, topicsOut{}, err
		}
	}
	k, n := in.Topics, in.Words
	if k <= 0 {
		k = 5
	}
	if n <= 0 {
		n = 8
	}
	cfg := t.cfg.Clone()
	arts := newspaper.FetchArticles(in.URLs, cfg, cfg.MaxConcurrency)
	var docs, skipped []string
	lang := cfg.Language
	for i, a := range arts {
		if a == nil || !a.IsParsed() || a.Text == "" {
			skipped = append(skipped, in.URLs[i])
			continue
		}
		docs = append(docs, a.Title+"\n\n"+a.Text)
		if lang == "" {
			lang = a.Language
		}
	}
	if len(docs) < 2 {
		return nil, topicsOut{}, errors.New("fewer than two articles could be read")
	}
	topics := cfg.Topics(docs, lang, k)
	for i := range topics {
		if len(topics[i].Words) > n {
			topics[i].Words, topics[i].Weights = topics[i].Words[:n], topics[i].Weights[:n]
		}
	}
	return nil, topicsOut{Topics: topics, Articles: len(docs), Skipped: skipped}, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Input schemas. Each starts from the schema inferred from the Go type and
// adds the constraints the type cannot express (enums, ranges, formats), so
// agents see them and the SDK rejects bad arguments before the handler runs.

func schemaFor[T any](tweak func(p map[string]*jsonschema.Schema)) *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("schema for %T: %v", *new(T), err))
	}
	tweak(s.Properties)
	return s
}

func minimum(v float64) *float64 { return &v }

func uriFormat(p *jsonschema.Schema) { p.Format = "uri" }

func articleSchema[T any]() *jsonschema.Schema {
	return schemaFor[T](func(p map[string]*jsonschema.Schema) {
		if u, ok := p["url"]; ok {
			uriFormat(u)
		}
		if u, ok := p["urls"]; ok {
			u.MinItems, u.MaxItems = ptr(1), ptr(50)
			uriFormat(u.Items)
		}
		p["extractor"].Enum = []any{"density", "hmm"}
		p["max_chars"].Minimum = minimum(-1)
		p["max_keywords"].Minimum = minimum(0)
	})
}

func discoverSchema() *jsonschema.Schema {
	return schemaFor[discoverIn](func(p map[string]*jsonschema.Schema) {
		uriFormat(p["url"])
		p["limit"].Minimum = minimum(0)
	})
}

func gnewsSchema() *jsonschema.Schema {
	return schemaFor[gnewsIn](func(p map[string]*jsonschema.Schema) {
		var topics []any
		for _, t := range newspaper.GoogleNewsTopics {
			topics = append(topics, t, strings.ToLower(t))
		}
		p["topic"].Enum = topics
		p["period"].Pattern = `^[1-9][0-9]*[hdmy]$`
		p["start_date"].Format, p["end_date"].Format = "date", "date"
		p["max_results"].Minimum = minimum(0)
	})
}

func topicsSchema() *jsonschema.Schema {
	return schemaFor[topicsIn](func(p map[string]*jsonschema.Schema) {
		p["urls"].MinItems, p["urls"].MaxItems = ptr(2), ptr(50)
		uriFormat(p["urls"].Items)
		p["topics"].Minimum, p["words"].Minimum = minimum(0), minimum(0)
	})
}

func searchSavedSchema() *jsonschema.Schema {
	return schemaFor[searchSavedIn](func(p map[string]*jsonschema.Schema) {
		p["since"].Format, p["until"].Format = "date", "date"
		p["limit"].Minimum = minimum(0)
	})
}

func getSavedSchema() *jsonschema.Schema {
	return schemaFor[getSavedIn](func(p map[string]*jsonschema.Schema) {
		p["max_chars"].Minimum = minimum(-1)
	})
}
