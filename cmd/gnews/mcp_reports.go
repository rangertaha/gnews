// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/iptc"
	"github.com/rangertaha/newspaper/store"
)

type dbStatsOut struct {
	Articles  int64  `json:"articles"`
	Stories   int64  `json:"stories"`
	Entities  int64  `json:"entities"`
	Sites     int64  `json:"sites" jsonschema:"distinct sites with saved articles"`
	Sources   int64  `json:"sources" jsonschema:"news sources the server knows"`
	Feeds     int64  `json:"feeds"`
	CrawlRuns int64  `json:"crawl_runs"`
	Failures  int64  `json:"failures"`
	Watches   int64  `json:"watches"`
	Pending   int64  `json:"pending" jsonschema:"training pages waiting for review (review_queue)"`
	Reviewed  int64  `json:"reviewed" jsonschema:"training pages labelled"`
	Rejected  int64  `json:"rejected" jsonschema:"training pages labelled not an article"`
	Server    string `json:"server,omitempty"`
}

type newsSitesIn struct {
	URL     string `json:"url,omitempty" jsonschema:"a URL or host to look up"`
	Country string `json:"country,omitempty" jsonschema:"ISO country code, e.g. us, gb, de"`
	Text    string `json:"text,omitempty" jsonschema:"only domains containing this text"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most sites (default 50)"`
}

type newsSitesOut struct {
	Sites  []newspaper.NewsSite `json:"sites"`
	Listed *bool                `json:"listed,omitempty" jsonschema:"with url: whether its host is a known news site"`
	Total  int                  `json:"total" jsonschema:"known sites that match, before limit"`
}

type relatedIn struct {
	ID     uint64 `json:"id" jsonschema:"the entity's id (see find_entities)"`
	Role   string `json:"role,omitempty" jsonschema:"only entities linked in this role: author for the writers covering it, publisher"`
	Limit  int    `json:"limit,omitempty" jsonschema:"most entities (default 20)"`
	Server string `json:"server,omitempty" jsonschema:"the server the id came from; default: the current one"`
}

type relatedOut struct {
	Entity   namedEntityOut `json:"entity"`
	Together int            `json:"together" jsonschema:"articles naming both, of the entity's latest 500"`
	Score    float64        `json:"score" jsonschema:"together times pointwise mutual information"`
}

type relatedEntitiesOut struct {
	Entities []relatedOut `json:"entities"`
}

type figureOut struct {
	Value float64 `json:"value" jsonschema:"a share from 0 to 1, or a count"`
	About string  `json:"about" jsonschema:"what it measures"`
}

type qualityReportOut struct {
	Articles map[string]figureOut `json:"articles" jsonschema:"fields present (title, date, authors, image, language, full text) and sane (no future dates, duplicate texts or banners)"`
	URLs     map[string]figureOut `json:"urls" jsonschema:"of the links downloaded as articles, the share that were; duplicate URLs"`
	Entities map[string]figureOut `json:"entities" jsonschema:"names found in their articles' text (grounding), junk names"`
	Topics   map[string]figureOut `json:"topics" jsonschema:"articles tagged, agreement with the URL's section"`
	Server   string               `json:"server,omitempty"`
}

type reviewQueueIn struct {
	Limit  int    `json:"limit,omitempty" jsonschema:"most pages (default 10)"`
	Server string `json:"server,omitempty" jsonschema:"one server's name from list_servers; default: every server"`
}

type reviewPageOut struct {
	ID       uint64 `json:"id" jsonschema:"the kept page's id (per server): get_training_page, label_training_page"`
	URL      string `json:"url"`
	Site     string `json:"site"`
	Kind     string `json:"kind" jsonschema:"why it was kept: disagree (the extractors disagreed: least certain), not_article, sample"`
	Language string `json:"language,omitempty"`
	Text     string `json:"text,omitempty" jsonschema:"the text the extractor gave, cut to 2000 characters"`
	Created  string `json:"created,omitempty" jsonschema:"RFC 3339"`
	Server   string `json:"server,omitempty"`
}

type reviewQueueOut struct {
	Articles     []reviewPageOut `json:"articles"`
	NotAnswering []string        `json:"not_answering,omitempty" jsonschema:"servers that did not answer"`
}

type siteIn struct {
	Site   string `json:"site" jsonschema:"domain or URL"`
	Server string `json:"server,omitempty" jsonschema:"one server's name from list_servers; default: the current one"`
}

type siteProfileOut struct {
	Site    string         `json:"site"`
	Profile map[string]any `json:"profile,omitempty" jsonschema:"its source record and ranking, its saved articles' fields, failures by cause and feeds; left out when nothing is known"`
}

func (t *mcpTools) dbStats(ctx context.Context, in serverIn) (*dbStatsOut, error) {
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	if c == nil {
		s, err := t.store.Counts()
		if err != nil {
			return nil, err
		}
		return &dbStatsOut{Articles: s.Articles, Stories: s.Stories, Entities: s.Entities, Sites: s.Sites, Sources: s.Sources,
			Feeds: s.Feeds, CrawlRuns: s.CrawlRuns, Failures: s.Failures, Watches: s.Watches, Pending: s.Pending,
			Reviewed: s.Reviewed, Rejected: s.Rejected}, nil
	}
	s, err := c.Counts(ctx)
	if err != nil {
		return nil, err
	}
	return &dbStatsOut{Articles: s.Articles, Stories: s.Stories, Entities: s.Entities, Sites: s.Sites, Sources: s.Sources,
		Feeds: s.Feeds, CrawlRuns: s.CrawlRuns, Failures: s.Failures, Watches: s.Watches, Pending: s.Pending,
		Reviewed: s.Reviewed, Rejected: s.Rejected, Server: in.Server}, nil
}

func newsSites(in newsSitesIn) newsSitesOut {
	n := in.Limit
	if n <= 0 {
		n = 50
	}
	out := newsSitesOut{Sites: []newspaper.NewsSite{}}
	if in.URL != "" {
		host := in.URL
		if u, err := url.Parse(in.URL); err == nil && u.Host != "" {
			host = u.Hostname()
		}
		s, ok := newspaper.LookupNewsSite(host)
		out.Listed = &ok
		if ok {
			out.Sites, out.Total = append(out.Sites, s), 1
		}
		return out
	}
	country, text := strings.ToLower(in.Country), strings.ToLower(in.Text)
	for _, s := range newspaper.NewsSites() {
		if (country == "" || s.Country == country) && (text == "" || strings.Contains(s.Domain, text) || strings.Contains(strings.ToLower(s.Name), text)) {
			out.Total++
			if len(out.Sites) < n {
				out.Sites = append(out.Sites, s)
			}
		}
	}
	return out
}

func (t *mcpTools) relatedEntities(ctx context.Context, in relatedIn) (relatedEntitiesOut, error) {
	out := relatedEntitiesOut{Entities: []relatedOut{}}
	if err := needID(in.ID); err != nil {
		return out, err
	}
	switch in.Role {
	case "", "author", "publisher":
	default:
		return out, errors.New("role: want author or publisher")
	}
	n := in.Limit
	if n <= 0 {
		n = 20
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return out, err
	}
	if c == nil {
		if _, err := t.store.GetEntity(uint(in.ID)); err != nil {
			return out, err
		}
		rel, err := t.store.RelatedEntities(uint(in.ID), in.Role, n)
		if err != nil {
			return out, err
		}
		ents := make([]store.Entity, len(rel))
		for i := range rel {
			ents[i] = rel[i].Entity
		}
		outs, err := t.storeEntitiesOut(ents)
		if err != nil {
			return out, err
		}
		for i := range rel {
			out.Entities = append(out.Entities, relatedOut{Entity: outs[i], Together: rel[i].Together, Score: rel[i].Score})
		}
		return out, nil
	}
	rel, err := c.RelatedEntities(ctx, in.ID, in.Role, n)
	if err != nil {
		return out, err
	}
	for i := range rel {
		out.Entities = append(out.Entities, relatedOut{Entity: clientEntityOut(&rel[i].Entity, in.Server),
			Together: rel[i].Together, Score: rel[i].Score})
	}
	return out, nil
}

func (t *mcpTools) qualityReport(ctx context.Context, in serverIn) (*qualityReportOut, error) {
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	var raw any
	if c == nil {
		root := func(code string) string {
			if p := iptc.Path(code); len(p) > 0 {
				return p[0].Code
			}
			return ""
		}
		if raw, err = t.store.QualityReport(time.Now(), root); err != nil {
			return nil, err
		}
	} else if raw, err = c.QualityReport(ctx); err != nil {
		return nil, err
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	out := &qualityReportOut{}
	if err := json.Unmarshal(b, out); err != nil {
		return nil, err
	}
	out.Server = in.Server
	return out, nil
}

// reviewOrder ranks why a page was kept: the least certain first.
var reviewOrder = map[string]int{"disagree": 0, "not_article": 1, "sample": 2}

func (t *mcpTools) reviewQueue(ctx context.Context, in reviewQueueIn) (reviewQueueOut, error) {
	out := reviewQueueOut{Articles: []reviewPageOut{}}
	n := in.Limit
	if n <= 0 {
		n = 10
	}
	if t.store != nil {
		pages, err := t.store.TrainingPages(false, 0)
		if err != nil {
			return out, err
		}
		for _, p := range pages {
			text := p.Extracted
			if r := []rune(text); len(r) > 2000 {
				text = string(r[:2000])
			}
			out.Articles = append(out.Articles, reviewPageOut{ID: uint64(p.ID), URL: p.URL, Site: hostOf(p.URL), Kind: p.Reason,
				Language: p.Language, Text: text, Created: rfc3339(p.CreatedAt)})
		}
	} else {
		var err error
		out.NotAnswering, err = t.eachServer(in.Server, func(name string, c *client.Client) error {
			pages, err := c.TrainingPages(ctx, false, 500)
			if err != nil {
				return err
			}
			for _, p := range pages {
				out.Articles = append(out.Articles, reviewPageOut{ID: p.ID, URL: p.URL, Site: hostOf(p.URL), Kind: p.Reason,
					Language: p.Language, Created: rfc3339(p.Created), Server: name})
			}
			return nil
		})
		if err != nil {
			return out, err
		}
	}
	slices.SortStableFunc(out.Articles, func(a, b reviewPageOut) int {
		if c := cmp.Compare(reviewOrder[a.Kind], reviewOrder[b.Kind]); c != 0 {
			return c
		}
		return cmp.Compare(b.Created, a.Created)
	})
	if len(out.Articles) > n {
		out.Articles = out.Articles[:n]
	}
	return out, nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func (t *mcpTools) siteProfile(ctx context.Context, in siteIn) (*siteProfileOut, error) {
	site := hostOf(in.Site)
	if site == "" {
		site = hostOf("https://" + strings.TrimSpace(in.Site))
	}
	if site == "" {
		return nil, errors.New("give site: a domain or URL")
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	out := &siteProfileOut{Site: site}
	if c == nil {
		p, err := t.store.SiteProfile(site)
		if err != nil {
			return nil, err
		}
		if p != nil {
			b, _ := json.Marshal(p)
			_ = json.Unmarshal(b, &out.Profile)
		}
		return out, nil
	}
	out.Profile, err = c.SiteProfile(ctx, site)
	return out, err
}

// addReportTools adds the tools that report on what the servers hold and
// how well it is extracted.
func (t *mcpTools) addReportTools(srv *mcp.Server) {
	servers := t.store == nil
	server := func(p map[string]*jsonschema.Schema) {
		if !servers {
			delete(p, "server")
			return
		}
		var names []any
		for _, s := range t.pool.Servers() {
			names = append(names, s.Name)
		}
		if len(names) > 0 {
			p["server"].Enum = names
		}
	}
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
	mcp.AddTool(srv, &mcp.Tool{
		Name: "db_stats", Title: "Database counts",
		Description: "Counts of saved articles, stories, entities, sites, sources, feeds, crawl runs, failures and training pages (pending review, reviewed, rejected).",
		Annotations: read,
		InputSchema: schemaFor[serverIn](server),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, *dbStatsOut, error) {
		out, err := t.dbStats(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "news_sites", Title: "Known news sites",
		Description: "Known news sites (14,000+ domains with country and home page): list them by country or name, or check " +
			"whether a URL is on one. Add one to a server with add_source and its home page.",
		Annotations: read,
		InputSchema: schemaFor[newsSitesIn](func(p map[string]*jsonschema.Schema) {
			p["limit"].Minimum, p["limit"].Maximum = minimum(1), ptr(500.0)
		}),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in newsSitesIn) (*mcp.CallToolResult, newsSitesOut, error) {
		return nil, newsSites(in), nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "related_entities", Title: "Related entities",
		Description: "Entities associated with one: named with it more often than chance in its recent articles (people, " +
			"organisations, places), or with role author the writers covering it. Get ids from find_entities.",
		Annotations: read,
		InputSchema: schemaFor[relatedIn](func(p map[string]*jsonschema.Schema) {
			p["id"].Minimum = minimum(1)
			p["role"].Enum = []any{"author", "publisher"}
			p["limit"].Minimum, p["limit"].Maximum = minimum(1), ptr(100.0)
			server(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in relatedIn) (*mcp.CallToolResult, relatedEntitiesOut, error) {
		out, err := t.relatedEntities(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "quality_report", Title: "Extraction quality report",
		Description: "How well the saved data is extracted, as shares (0 to 1) each with what it measures: articles (title, " +
			"date, authors, full text; no future dates, duplicates or banners), URLs (share of downloaded links that were " +
			"articles), named entities (share found in their articles' text, junk names) and IPTC topics (coverage, " +
			"agreement with the URL's section). No gold labels: computed from the database.",
		Annotations: read,
		InputSchema: schemaFor[serverIn](server),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, *qualityReportOut, error) {
		out, err := t.qualityReport(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "review_queue", Title: "Pages waiting for review",
		Description: "Pages kept from crawls that wait for review, the least certain first (where the extractors " +
			"disagreed). Review each: get_training_page shows its text blocks, label_training_page labels it, and the " +
			"labels train the body model.",
		Annotations: read,
		InputSchema: schemaFor[reviewQueueIn](func(p map[string]*jsonschema.Schema) {
			p["limit"].Minimum, p["limit"].Maximum = minimum(0), ptr(500.0)
			server(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in reviewQueueIn) (*mcp.CallToolResult, reviewQueueOut, error) {
		out, err := t.reviewQueue(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "site_profile", Title: "What is known about a site",
		Description: "What the server learned about a site: its source record and ranking (crawls, articles per crawl, " +
			"reliability, schedule), its saved articles' fields (shares with title, date, authors, image, full text), " +
			"its failures by cause and its feeds.",
		Annotations: read,
		InputSchema: schemaFor[siteIn](server),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in siteIn) (*mcp.CallToolResult, *siteProfileOut, error) {
		out, err := t.siteProfile(ctx, in)
		return nil, out, err
	})
}
