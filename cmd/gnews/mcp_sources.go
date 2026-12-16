// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/iptc"
)

type sourceOut struct {
	Domain      string   `json:"domain"`
	URL         string   `json:"url"`
	Name        string   `json:"name,omitempty"`
	Status      string   `json:"status" jsonschema:"candidate, active (crawled), paused or rejected"`
	Origin      string   `json:"origin" jsonschema:"client (articles sent by clients), manual or job"`
	Sent        int      `json:"sent_articles" jsonschema:"distinct articles clients sent from it"`
	Saved       int64    `json:"saved_articles"`
	Queries     []string `json:"queries,omitempty" jsonschema:"the searches that found it, most recent first"`
	Country     string   `json:"country,omitempty"`
	LastCrawl   string   `json:"last_crawl,omitempty"`
	Schedule    string   `json:"schedule,omitempty" jsonschema:"its own cron schedule; empty when crawled on the server's sources schedule"`
	Matches     int      `json:"watch_matches,omitempty" jsonschema:"saved articles from it that a watch matched"`
	LastError   string   `json:"last_error,omitempty"`
	Reason      string   `json:"reason,omitempty" jsonschema:"why a rejected source was rejected"`
	Description string   `json:"description,omitempty"`
	Feeds       []string `json:"feeds,omitempty"`
}

type listSourcesIn struct {
	Status string `json:"status,omitempty" jsonschema:"only sources with this status"`
	serverIn
}

type listSourcesOut struct {
	Server  string      `json:"server"`
	Sources []sourceOut `json:"sources"`
}

type addSourceIn struct {
	URL      string `json:"url" jsonschema:"the site's home page, any URL on it, or its domain"`
	Name     string `json:"name,omitempty"`
	Schedule string `json:"schedule,omitempty" jsonschema:"crawl it on its own cron schedule, e.g. @hourly or */30 * * * *; default: the server's sources schedule"`
	serverIn
}

type setSourceIn struct {
	Domain   string  `json:"domain" jsonschema:"the source's domain, as list_sources gives it"`
	Status   string  `json:"status,omitempty" jsonschema:"active to crawl it, paused, rejected, or candidate"`
	Schedule *string `json:"schedule,omitempty" jsonschema:"its own cron schedule, e.g. @hourly; empty string for the server's sources schedule"`
	Reason   string  `json:"reason,omitempty" jsonschema:"with status rejected: why the site is not valid, e.g. not news"`
	serverIn
}

type removeSourceIn struct {
	Domain string `json:"domain" jsonschema:"the source's domain, as list_sources gives it"`
	serverIn
}

type watchOut struct {
	Name      string   `json:"name"`
	Keywords  []string `json:"keywords,omitempty"`
	Regex     string   `json:"regex,omitempty"`
	Topics    []string `json:"topics,omitempty" jsonschema:"IPTC Media Topics, as code: label"`
	Entities  []string `json:"entities,omitempty" jsonschema:"named entities: Name or TYPE:Name"`
	In        []string `json:"in" jsonschema:"the parts searched: title, summary, keywords, text"`
	Sites     []string `json:"sites,omitempty"`
	Notify    bool     `json:"notify"`
	Origin    string   `json:"origin" jsonschema:"config (the server's file; change it there) or client (added with add_watch)"`
	Matches   int64    `json:"matches" jsonschema:"saved articles it matched"`
	LastMatch string   `json:"last_match,omitempty"`
}

func watchToOut(w client.Watch) watchOut {
	o := watchOut{Name: w.Name, Keywords: w.Keywords, Regex: w.Regex, Entities: w.Entities, In: w.In, Sites: w.Sites,
		Notify: w.Notify, Origin: w.Origin, Matches: w.Matches}
	for _, t := range w.Topics {
		if tp, ok := iptc.Get(t); ok {
			t += ": " + tp.Label["en"]
		}
		o.Topics = append(o.Topics, t)
	}
	if !w.LastMatch.IsZero() {
		o.LastMatch = w.LastMatch.UTC().Format(time.RFC3339)
	}
	return o
}

type saveWatchIn struct {
	Server   string   `json:"server,omitempty" jsonschema:"a server's name from list_servers; default: the default server"`
	Name     string   `json:"name" jsonschema:"the watch's name: letters, digits, '.', '_' and '-'"`
	Keywords []string `json:"keywords,omitempty" jsonschema:"words or phrases to follow, matched as whole words in any case"`
	Regex    string   `json:"regex,omitempty" jsonschema:"a Go (RE2) regular expression, e.g. (?i)heat[- ]pumps?"`
	Topics   []string `json:"topics,omitempty" jsonschema:"IPTC Media Topics by English label (election, renewable energy) or code; narrower topics are included"`
	Entities []string `json:"entities,omitempty" jsonschema:"named entities to follow: Name, or TYPE:Name with TYPE one of PERSON, ORG, LOCATION, EVENT, MISC"`
	In       []string `json:"in,omitempty" jsonschema:"the parts searched: title, summary, keywords, text (default all)"`
	Sites    []string `json:"sites,omitempty" jsonschema:"only articles from these sites"`
	Notify   *bool    `json:"notify,omitempty" jsonschema:"notify its matches (default true)"`
}

type saveWatchOut struct {
	Server string   `json:"server"`
	Watch  watchOut `json:"watch"`
}

type configOut struct {
	Server    string            `json:"server"`
	File      string            `json:"file" jsonschema:"the server's configuration file: the defaults"`
	Overrides map[string]string `json:"overrides" jsonschema:"settings clients changed, by dotted path, as YAML values"`
	Effective string            `json:"effective_yaml" jsonschema:"the file with the overrides applied"`
	Restart   []string          `json:"restart,omitempty" jsonschema:"changed settings that take effect at the server's next start"`
}

func toConfigOut(server string, sc client.ServerConfig) configOut {
	o := configOut{Server: server, File: sc.File, Overrides: map[string]string{}, Effective: sc.Effective, Restart: sc.Restart}
	for _, x := range sc.Overrides {
		o.Overrides[x.Path] = x.Value
	}
	return o
}

type updateConfigIn struct {
	Server string            `json:"server,omitempty" jsonschema:"a server's name from list_servers; default: the default server"`
	Set    map[string]string `json:"set,omitempty" jsonschema:"settings to change: dotted path (politeness.delay, articles.ttl, jobs.0.limit) to YAML value (2s, 30d, 50)"`
	Reset  []string          `json:"reset,omitempty" jsonschema:"dotted paths to bring back to the configuration file's value"`
}

type removeWatchIn struct {
	Server string `json:"server,omitempty" jsonschema:"a server's name from list_servers; default: the default server"`
	Name   string `json:"name" jsonschema:"the watch's name"`
}

type listWatchesOut struct {
	Server  string     `json:"server"`
	Watches []watchOut `json:"watches"`
}

type sourceResultOut struct {
	Server string     `json:"server"`
	Source *sourceOut `json:"source,omitempty"`
}

func fromSource(s client.Source) sourceOut {
	out := sourceOut{Domain: s.Domain, URL: s.URL, Name: s.Name, Status: s.Status, Origin: s.Origin, Sent: s.Sent,
		Saved: s.Saved, Queries: s.Queries, Country: s.Country, LastError: s.LastError, Description: s.Description, Feeds: s.Feeds,
		Schedule: s.Schedule, Matches: s.Matches, Reason: s.Reason}
	if out.Name == "" {
		out.Name = s.Brand
	}
	if !s.LastCrawl.IsZero() {
		out.LastCrawl = s.LastCrawl.UTC().Format(time.RFC3339)
	}
	return out
}

var sourceStatusEnum = []any{client.SourceCandidate, client.SourceActive, client.SourcePaused, client.SourceRejected}

// addSourceTools adds the tools for a server's news sources, watches and
// configuration.
func (t *mcpTools) addSourceTools(srv *mcp.Server, serverSchema func(map[string]*jsonschema.Schema)) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "list_sources",
		Title: "List a server's news sources",
		Description: "List the news sites a server knows: those its articles came from (search results and articles " +
			"sent to it), those added by hand, and those its jobs crawl. Active ones are crawled on a schedule.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[listSourcesIn](func(p map[string]*jsonschema.Schema) {
			p["status"].Enum = sourceStatusEnum
			serverSchema(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listSourcesIn) (*mcp.CallToolResult, listSourcesOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, listSourcesOut{}, err
		}
		src, err := c.Sources(ctx, in.Status)
		if err != nil {
			return nil, listSourcesOut{}, err
		}
		out := listSourcesOut{Server: name, Sources: []sourceOut{}}
		for _, s := range src {
			out.Sources = append(out.Sources, fromSource(s))
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "add_source",
		Title:       "Add a news source",
		Description: "Have a server crawl a news site from now on, on its own cron schedule or the server's sources schedule. A known source is made active.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[addSourceIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in addSourceIn) (*mcp.CallToolResult, sourceResultOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, sourceResultOut{}, err
		}
		s, err := c.AddSource(ctx, in.URL, client.SourceOptions{Name: in.Name, Schedule: in.Schedule})
		if err != nil {
			return nil, sourceResultOut{}, err
		}
		o := fromSource(*s)
		return nil, sourceResultOut{Server: name, Source: &o}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "set_source_status",
		Title: "Approve, pause, reject or schedule a news source",
		Description: "Set a source's status (active to crawl it, paused to stop for now, rejected for a site that is " +
			"not valid: never crawled, and never added again by imports, articles sent or feeds until made active), " +
			"its own crawl schedule, or both.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[setSourceIn](func(p map[string]*jsonschema.Schema) {
			p["status"].Enum = sourceStatusEnum
			serverSchema(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in setSourceIn) (*mcp.CallToolResult, sourceResultOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, sourceResultOut{}, err
		}
		if in.Status == "" && in.Schedule == nil {
			return nil, sourceResultOut{}, errors.New("give a status, a schedule or both")
		}
		var s *client.Source
		if in.Schedule != nil {
			if s, err = c.SetSourceSchedule(ctx, in.Domain, *in.Schedule); err != nil {
				return nil, sourceResultOut{}, err
			}
		}
		switch in.Status {
		case "":
		case client.SourceRejected:
			if s, _, err = c.RejectSource(ctx, in.Domain, in.Reason, false); err != nil {
				return nil, sourceResultOut{}, err
			}
		default:
			if s, err = c.SetSourceStatus(ctx, in.Domain, in.Status); err != nil {
				return nil, sourceResultOut{}, err
			}
		}
		o := fromSource(*s)
		return nil, sourceResultOut{Server: name, Source: &o}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "list_watches",
		Title: "List a server's watches",
		Description: "List a server's watches: the keywords or regular expressions its saved articles are matched " +
			"against, with how many each matched. Matches are notified, and the server crawls the links and sources " +
			"with matches first. search_saved_articles with watch lists a watch's articles.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[serverIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, listWatchesOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, listWatchesOut{}, err
		}
		ws, err := c.Watches(ctx)
		if err != nil {
			return nil, listWatchesOut{}, err
		}
		out := listWatchesOut{Server: name, Watches: []watchOut{}}
		for _, w := range ws {
			out.Watches = append(out.Watches, watchToOut(w))
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "remove_source",
		Title:       "Remove a news source",
		Description: "Forget a news source; the articles saved from it stay. Articles sent from it later add it again.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[removeSourceIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in removeSourceIn) (*mcp.CallToolResult, sourceResultOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, sourceResultOut{}, err
		}
		if err := c.RemoveSource(ctx, in.Domain); err != nil {
			return nil, sourceResultOut{}, err
		}
		return nil, sourceResultOut{Server: name}, nil
	})
	save := func(update bool) func(context.Context, *mcp.CallToolRequest, saveWatchIn) (*mcp.CallToolResult, saveWatchOut, error) {
		return func(ctx context.Context, _ *mcp.CallToolRequest, in saveWatchIn) (*mcp.CallToolResult, saveWatchOut, error) {
			c, name, err := t.server(in.Server)
			if err != nil {
				return nil, saveWatchOut{}, err
			}
			w := client.Watch{Name: in.Name, Keywords: in.Keywords, Regex: in.Regex, Topics: in.Topics,
				Entities: in.Entities, In: in.In, Sites: in.Sites, Notify: in.Notify == nil || *in.Notify}
			if update {
				w, err = c.UpdateWatch(ctx, w)
			} else {
				w, err = c.AddWatch(ctx, w)
			}
			if err != nil {
				return nil, saveWatchOut{}, err
			}
			return nil, saveWatchOut{Server: name, Watch: watchToOut(w)}, nil
		}
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "add_watch",
		Title: "Follow something on a server",
		Description: "Add a watch: what the user wants a server to follow, as keywords, a regular expression, IPTC " +
			"Media Topics (by label or code, narrower topics included) and named entities. It takes effect at once: " +
			"saved articles that match are recorded and notified, and the server crawls toward it (matching links " +
			"first, sites with matches more often). Give at least one of keywords, regex, topics or entities.",
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[saveWatchIn](serverSchema),
	}, save(false))
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "update_watch",
		Title: "Change what a watch follows",
		Description: "Replace a watch added with add_watch, as a whole: give every term it should keep. Watches " +
			"from the server's configuration file (origin config) cannot be changed here.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[saveWatchIn](serverSchema),
	}, save(true))
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "get_config",
		Title: "Read a server's configuration",
		Description: "Read a server's configuration: its file (the defaults), the settings clients changed on top " +
			"of it, and the result as YAML. Use update_config to change settings.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[serverIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, configOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, configOut{}, err
		}
		sc, err := c.Config(ctx)
		if err != nil {
			return nil, configOut{}, err
		}
		return nil, toConfigOut(name, sc), nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "update_config",
		Title: "Change a server's settings",
		Description: "Change settings of a running server, kept on top of its configuration file: set takes dotted " +
			"paths to YAML values (politeness.delay: 2s, sources.max_interval: 12h, articles.ttl: 30d, " +
			"notify.enabled: false, jobs.0.schedule: '@every 10m'); reset brings settings back to the file's value. " +
			"The result is checked whole first, and nothing changes on an error. Most settings take effect at once; " +
			"restart lists those that wait for the server's next start.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[updateConfigIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateConfigIn) (*mcp.CallToolResult, configOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, configOut{}, err
		}
		sc, err := c.UpdateConfig(ctx, in.Set, in.Reset)
		if err != nil {
			return nil, configOut{}, err
		}
		return nil, toConfigOut(name, sc), nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "remove_watch",
		Title:       "Stop following a watch",
		Description: "Remove a watch added with add_watch; the articles it matched stay saved and tagged.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[removeWatchIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in removeWatchIn) (*mcp.CallToolResult, sourceResultOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, sourceResultOut{}, err
		}
		if err := c.RemoveWatch(ctx, in.Name); err != nil {
			return nil, sourceResultOut{}, err
		}
		return nil, sourceResultOut{Server: name}, nil
	})
}
