// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/testsite"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

// mcpSession connects an MCP client to a fresh server over an in-memory
// transport, the way an agent would over stdio.
func mcpSession(t *testing.T) *mcp.ClientSession { return mcpSessionWith(t, nil) }

func mcpSessionWith(t *testing.T, st *store.Store) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	srvT, ct := mcp.NewInMemoryTransports()
	srv := newMCPServer(newspaper.DefaultConfig(), false, st, nil)
	ss, err := srv.Connect(ctx, srvT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if out != nil && !res.IsError {
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
	}
	return res
}

func errorText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestMCPListTools(t *testing.T) {
	cs := mcpSession(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", tool.Name)
		}
	}
	for _, want := range []string{"extract_article", "extract_articles", "discover_source",
		"fulltext", "find_topics", "list_languages"} {
		if !got[want] {
			t.Errorf("missing tool %s", want)
		}
	}
	if got["search_news"] {
		t.Error("search_news offered without the client's servers: it is a client tool")
	}
}

func TestMCPExtractArticle(t *testing.T) {
	base := site(t)
	cs := mcpSession(t)

	var a articleOut
	res := callTool(t, cs, "extract_article", map[string]any{"url": base + testsite.TransitPath}, &a)
	if res.IsError {
		t.Fatal(errorText(res))
	}
	if a.Title != "City Council Approves New Transit Plan" || len(a.Authors) != 1 || a.PublishDate == "" {
		t.Errorf("article = %+v", a)
	}
	if len(a.Keywords) == 0 || a.Summary == "" || len(a.Entities) == 0 {
		t.Error("NLP fields missing")
	}

	a = articleOut{}
	res = callTool(t, cs, "extract_article", map[string]any{"url": base + testsite.TransitPath, "max_chars": 50, "skip_nlp": true}, &a)
	if res.IsError || !a.TextTruncated || len([]rune(a.Text)) != 50 || len(a.Keywords) != 0 {
		t.Errorf("truncation/skip_nlp: truncated=%v len=%d keywords=%v", a.TextTruncated, len([]rune(a.Text)), a.Keywords)
	}

	for name, args := range map[string]map[string]any{
		"file url refused": {"url": "file:///etc/passwd"},
		"bad scheme":       {"url": "ftp://example.com/x"},
		"http error":       {"url": base + "/blocked"},
		"bad extractor":    {"url": base + testsite.TransitPath, "extractor": "crf"},
	} {
		t.Run(name, func(t *testing.T) {
			if res := callTool(t, cs, "extract_article", args, nil); !res.IsError {
				t.Error("expected a tool error")
			}
		})
	}
}

func TestMCPBatchDiscoverTopics(t *testing.T) {
	base := site(t)
	cs := mcpSession(t)

	var batch extractArticlesOut
	callTool(t, cs, "extract_articles", map[string]any{
		"urls": []string{base + testsite.TransitPath, base + "/nope"}, "skip_nlp": true,
	}, &batch)
	if len(batch.Results) != 2 || batch.Results[0].Article == nil || batch.Results[1].Error == "" {
		t.Errorf("batch = %+v", batch)
	}

	var d discoverOut
	callTool(t, cs, "discover_source", map[string]any{"url": base}, &d)
	if len(d.Articles) != 4 || len(d.Feeds) != 1 || len(d.Categories) != 2 {
		t.Errorf("discover = %+v", d)
	}

	var tp topicsOut
	res := callTool(t, cs, "find_topics", map[string]any{
		"urls": []string{base + testsite.TransitPath, base + testsite.HarborPath, base + testsite.SummitPath}, "topics": 2,
	}, &tp)
	if res.IsError || len(tp.Topics) != 2 || tp.Articles != 3 {
		t.Errorf("topics = %+v %s", tp, errorText(res))
	}

	var ft fulltextOut
	callTool(t, cs, "fulltext", map[string]any{"html": "<html><body><article><p>" +
		strings.Repeat("This is a sentence of the story that we want to keep in the text. ", 5) +
		"</p></article></body></html>"}, &ft)
	if !strings.Contains(ft.Text, "sentence of the story") {
		t.Errorf("fulltext = %q", ft.Text)
	}

	var langs languagesOut
	callTool(t, cs, "list_languages", map[string]any{}, &langs)
	if len(langs.Languages) < 70 {
		t.Errorf("got %d languages", len(langs.Languages))
	}
}

// Every tool must describe its input and output with a JSON schema, so an
// agent can call it and read the result without guessing.
func TestMCPToolSchemas(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := mcpSessionWith(t, st)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]map[string]any{}
	for _, tool := range res.Tools {
		if tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Errorf("%s: input or output schema missing", tool.Name)
			continue
		}
		var in map[string]any
		b, _ := json.Marshal(tool.InputSchema)
		_ = json.Unmarshal(b, &in)
		tools[tool.Name] = in
	}
	if len(tools) != 12 {
		t.Errorf("got %d tools with schemas, want 12", len(tools))
	}
	if _, ok := tools["search_saved_articles"]["properties"].(map[string]any)["server"]; ok {
		t.Error("search has a server argument without servers")
	}
	prop := func(tool, name string) map[string]any {
		p, _ := tools[tool]["properties"].(map[string]any)
		v, _ := p[name].(map[string]any)
		if v == nil {
			t.Fatalf("%s: no property %s", tool, name)
		}
		return v
	}
	if e, _ := prop("extract_article", "extractor")["enum"].([]any); len(e) != 3 {
		t.Errorf("extractor enum = %v", e)
	}
	if prop("extract_article", "language") == nil { // embedded options are inlined
		t.Error("language missing")
	}
	if prop("extract_articles", "urls")["maxItems"] != float64(50) {
		t.Errorf("urls maxItems = %v", prop("extract_articles", "urls")["maxItems"])
	}
	if req, _ := tools["extract_article"]["required"].([]any); len(req) != 1 || req[0] != "url" {
		t.Errorf("extract_article required = %v", req)
	}
}

func TestMCPSchemaRejectsBadArguments(t *testing.T) {
	cs := mcpSession(t)
	for name, c := range map[string]struct {
		tool string
		args map[string]any
	}{
		"missing url":     {"extract_article", map[string]any{}},
		"too many urls":   {"extract_articles", map[string]any{"urls": make([]string, 51)}},
		"one topic url":   {"find_topics", map[string]any{"urls": []string{"https://a.example/x"}}},
		"wrong type":      {"extract_article", map[string]any{"url": "https://a.example/x", "max_chars": "lots"}},
		"negative limits": {"discover_source", map[string]any{"url": "https://a.example", "limit": -5}},
	} {
		t.Run(name, func(t *testing.T) {
			res := callTool(t, cs, c.tool, c.args, nil)
			if !res.IsError || !strings.Contains(errorText(res), "validating") {
				t.Errorf("want a validation error, got %q", errorText(res))
			}
		})
	}
}

func TestMCPResources(t *testing.T) {
	base := site(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := mcpSessionWith(t, st)
	ctx := context.Background()

	rs, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs.Resources) != 2 {
		t.Errorf("resources = %d, want 2", len(rs.Resources))
	}
	ts, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ts.ResourceTemplates) != 2 {
		t.Errorf("templates = %d, want 2", len(ts.ResourceTemplates))
	}

	read := func(uri string) *mcp.ResourceContents {
		t.Helper()
		r, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("%s: %v", uri, err)
		}
		return r.Contents[0]
	}
	var langs []string
	if err := json.Unmarshal([]byte(read(languagesURI).Text), &langs); err != nil || len(langs) < 70 {
		t.Errorf("languages = %d, %v", len(langs), err)
	}

	art := read(articleURIPrefix + base + testsite.TransitPath)
	if art.MIMEType != "text/markdown" || !strings.HasPrefix(art.Text, "# City Council Approves New Transit Plan") {
		t.Errorf("article resource = %q", head(art.Text, 200))
	}
	// Reading the article saved it, so it is now in the database.
	saved := read(savedURIPrefix + base + testsite.TransitPath)
	if !strings.Contains(saved.Text, "City Council Approves") {
		t.Errorf("saved resource = %q", head(saved.Text, 200))
	}
	var recent searchSavedOut
	if err := json.Unmarshal([]byte(read(savedRecentURI).Text), &recent); err != nil || recent.Total != 1 {
		t.Errorf("recent = %+v, %v", recent, err)
	}
	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: savedURIPrefix + "https://nowhere.example/x"}); err == nil {
		t.Error("missing saved article: want an error")
	}
}

func TestMCPPrompts(t *testing.T) {
	base := site(t)
	cs := mcpSession(t)
	ctx := context.Background()

	ps, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, p := range ps.Prompts {
		names[p.Name] = true
	}
	for _, want := range []string{"summarize_article", "site_digest"} {
		if !names[want] {
			t.Errorf("missing prompt %s", want)
		}
	}
	if names["news_briefing"] || names["compare_coverage"] {
		t.Error("search prompts offered without search_news")
	}
	if names["research_saved"] {
		t.Error("research_saved offered without a database")
	}

	r, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "summarize_article", Arguments: map[string]string{"url": base + testsite.TransitPath, "length": "3"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Messages) != 2 {
		t.Fatalf("messages = %d", len(r.Messages))
	}
	if er, ok := r.Messages[0].Content.(*mcp.EmbeddedResource); !ok || !strings.Contains(er.Resource.Text, "Transit Plan") {
		t.Errorf("first message is not the article: %#v", r.Messages[0].Content)
	}
	if tc, ok := r.Messages[1].Content.(*mcp.TextContent); !ok || !strings.Contains(tc.Text, "3 sentences") {
		t.Errorf("instruction = %#v", r.Messages[1].Content)
	}

	for name, args := range map[string]map[string]string{
		"summarize_article": {},
		"site_digest":       {"url": "ftp://x"},
	} {
		if _, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: name, Arguments: args}); err == nil {
			t.Errorf("%s %v: want an error", name, args)
		}
	}
}

func head(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// mcpPoolSession connects to news mcp's server for the client config
// cfgYAML.
func mcpPoolSession(t *testing.T, cfgYAML string) *mcp.ClientSession {
	t.Helper()
	cfg, err := client.ParseConfig([]byte(cfgYAML))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NEWSPAPER_SERVER", "")
	pool := client.NewPool(cfg)
	t.Cleanup(func() { _ = pool.Close() })
	ctx := context.Background()
	srvT, ct := mcp.NewInMemoryTransports()
	ss, err := newMCPServer(newspaper.DefaultConfig(), false, nil, pool).Connect(ctx, srvT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// newsServer runs a service on a fresh database and returns its URL and
// database.
func newsServer(t *testing.T) (string, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg, err := service.Parse("load: {min_free_memory_mb: -1, max_load_per_core: -1}\ndefaults: {max_age: \"off\"}\njobs: [{name: daily, site: 'https://jobs.example', schedule: '@daily'}]\npoliteness: {delay: 1ms}\n" +
		"watches: [{name: transit, keywords: [transit plan]}]\nnotify: {desktop: false}\n")
	if err != nil {
		t.Fatal(err)
	}
	ncfg := newspaper.DefaultConfig()
	ncfg.MinBodyWords, ncfg.MinBodySentences = 50, 3
	svc := service.New(cfg, st, ncfg, nil)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = svc.Server("", nil)
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svc.Stop(ctx)
	})
	return srv.URL, st
}

func TestMCPServers(t *testing.T) {
	base := site(t)
	homeURL, home := newsServer(t)
	workURL, work := newsServer(t)
	cs := mcpPoolSession(t, fmt.Sprintf("servers:\n  - {name: home, url: %q}\n  - {name: work, url: %q}\n  - {name: down, url: 'http://127.0.0.1:1'}\n", homeURL, workURL))
	ctx := context.Background()

	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		have[tool.Name] = tool
	}
	for _, name := range []string{"list_servers", "search_saved_articles", "get_saved_article", "review_article",
		"save_article", "collect_articles", "list_jobs", "run_job", "extract_article",
		"search_news", "list_sources", "add_source", "set_source_status", "remove_source", "list_watches", "add_watch", "update_watch", "remove_watch", "get_config", "update_config",
		"training_status", "list_training_pages", "get_training_page", "label_training_page", "train_body_model"} {
		if have[name] == nil || have[name].OutputSchema == nil {
			t.Errorf("tool %s missing or without output schema", name)
		}
	}
	b, _ := json.Marshal(have["save_article"].InputSchema)
	if !strings.Contains(string(b), `"enum":["home","work","down"]`) {
		t.Errorf("server enum missing: %s", b)
	}

	var servers listServersOut
	callTool(t, cs, "list_servers", map[string]any{}, &servers)
	if len(servers.Servers) != 3 || !servers.Servers[0].Default || !servers.Servers[0].Up || servers.Servers[2].Up || servers.Servers[2].Error == "" {
		t.Errorf("servers = %+v", servers)
	}

	// The same article saved on both servers is one search result.
	url := base + testsite.TransitPath
	var art articleOut
	if res := callTool(t, cs, "save_article", map[string]any{"url": url, "skip_nlp": true}, &art); res.IsError || art.Title == "" {
		t.Fatalf("save on home: %s", errorText(res))
	}
	if res := callTool(t, cs, "save_article", map[string]any{"url": url, "server": "work", "skip_nlp": true}, nil); res.IsError {
		t.Fatalf("save on work: %s", errorText(res))
	}
	var found searchSavedOut
	callTool(t, cs, "search_saved_articles", map[string]any{"search": "transit"}, &found)
	if len(found.Articles) != 1 || len(found.Articles[0].Servers) != 2 || len(found.LeftOut) != 1 || !strings.HasPrefix(found.LeftOut[0], "down:") {
		t.Errorf("search = %+v", found)
	}
	found = searchSavedOut{}
	callTool(t, cs, "search_saved_articles", map[string]any{"search": "transit", "server": "work"}, &found)
	if len(found.Articles) != 1 || len(found.LeftOut) != 0 {
		t.Errorf("search on work = %+v", found)
	}
	if res := callTool(t, cs, "search_saved_articles", map[string]any{"server": "down"}, nil); !res.IsError {
		t.Error("search on a server that is down: want an error")
	}

	// Reviewing reaches both copies.
	var rev reviewOut
	callTool(t, cs, "review_article", map[string]any{"url": url, "read": true, "starred": true}, &rev)
	if !rev.Read || !rev.Starred || len(rev.Servers) != 2 {
		t.Errorf("review = %+v", rev)
	}
	for _, st := range []*store.Store{home, work} {
		if r, err := st.GetArticle(url); err != nil || !r.Read || !r.Starred {
			t.Errorf("copy not reviewed: %v", err)
		}
	}
	found = searchSavedOut{}
	callTool(t, cs, "search_saved_articles", map[string]any{"unread_only": true}, &found)
	if len(found.Articles) != 0 {
		t.Errorf("unread = %+v", found.Articles)
	}
	if res := callTool(t, cs, "review_article", map[string]any{"url": url}, nil); !res.IsError {
		t.Error("review without flags: want an error")
	}
	var got articleOut
	callTool(t, cs, "get_saved_article", map[string]any{"url": url, "max_chars": 40}, &got)
	if got.Title != art.Title || !got.TextTruncated {
		t.Errorf("get = %+v", got)
	}
	if res := callTool(t, cs, "get_saved_article", map[string]any{"url": "https://nowhere.example/x"}, nil); !res.IsError || !strings.Contains(errorText(res), "not saved") {
		t.Errorf("missing article: %s", errorText(res))
	}

	// Collecting and jobs.
	var run runOut
	if res := callTool(t, cs, "collect_articles", map[string]any{"site": base, "only_homepage": true, "server": "work"}, &run); res.IsError || run.Finished == "" || run.Found == 0 {
		t.Errorf("collect = %+v %s", run, errorText(res))
	}
	if res := callTool(t, cs, "collect_articles", map[string]any{}, nil); !res.IsError {
		t.Error("collect without a source: want an error")
	}
	var jobs listJobsOut
	callTool(t, cs, "list_jobs", map[string]any{"server": "home"}, &jobs)
	if jobs.Server != "home" || len(jobs.Jobs) != 2 || jobs.Jobs[0].Name != "daily" || jobs.Jobs[1].Kind != "sources" {
		t.Errorf("jobs = %+v", jobs)
	}
	if res := callTool(t, cs, "run_job", map[string]any{"name": "nope"}, nil); !res.IsError {
		t.Error("unknown job: want an error")
	}

	// The saved-article resources and prompts read the servers too.
	r, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: savedURIPrefix + url})
	if err != nil || !strings.Contains(r.Contents[0].Text, art.Title) {
		t.Errorf("saved resource: %v", err)
	}
	p, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "catch_up", Arguments: map[string]string{"limit": "5"}})
	if err != nil || !strings.Contains(p.Messages[0].Content.(*mcp.TextContent).Text, `"unread_only":true`) {
		t.Errorf("catch_up: %v", err)
	}
	p, err = cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "news_briefing", Arguments: map[string]string{"subject": "technology"}})
	if err != nil || !strings.Contains(p.Messages[0].Content.(*mcp.TextContent).Text, `search_news with {"topic": "TECHNOLOGY"`) {
		t.Errorf("briefing: %v %v", p, err)
	}
	if _, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "news_briefing", Arguments: map[string]string{"subject": "x", "articles": "500"}}); err == nil {
		t.Error("briefing with 500 articles: want an error")
	}
}

func TestMCPSearchAndSources(t *testing.T) {
	base := site(t)
	feed := `<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>
<item><title>Transit plan approved</title><link>` + base + testsite.TransitPath + `</link>
<source url="https://www.citypaper.example">City Paper</source></item>
<item><title>Bus lanes open</title><link>https://herald.example/bus</link>
<source url="https://herald.example">Herald</source></item></channel></rss>`
	rss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(feed))
	}))
	t.Cleanup(rss.Close)
	old := newspaper.GoogleNewsBaseURL
	newspaper.GoogleNewsBaseURL = rss.URL + "/rss"
	t.Cleanup(func() { newspaper.GoogleNewsBaseURL = old })

	homeURL, _ := newsServer(t)
	cs := mcpPoolSession(t, fmt.Sprintf("servers:\n  - {name: home, url: %q}\nsearch:\n  providers:\n    google-news: {country: GB}\n", homeURL))

	// Searching alone sends nothing.
	var out searchNewsOut
	if res := callTool(t, cs, "search_news", map[string]any{"keyword": "transit"}, &out); res.IsError || out.Provider != "google-news" ||
		len(out.Results) != 2 || out.Saved != nil || out.Results[1].Publisher != "Herald" {
		t.Fatalf("search = %+v %s", out, errorText(res))
	}
	var src listSourcesOut
	callTool(t, cs, "list_sources", map[string]any{}, &src)
	if len(src.Sources) != 1 || src.Sources[0].Origin != "job" { // only the job's site
		t.Errorf("sources after a plain search = %+v", src)
	}

	// With save, the server saves the articles and makes their sites sources.
	out = searchNewsOut{}
	if res := callTool(t, cs, "search_news", map[string]any{"keyword": "transit", "save": true}, &out); res.IsError ||
		out.Server != "home" || out.Saved == nil || out.Saved.Saved != 1 || out.NewSources != 2 || len(out.Sources) != 2 {
		t.Fatalf("search and save = %+v %s", out, errorText(res))
	}
	if s := out.Sources[0]; s.Domain != "citypaper.example" || s.Status != "active" || s.Queries[0] != "google-news: transit" {
		t.Errorf("source = %+v", s)
	}
	src = listSourcesOut{}
	callTool(t, cs, "list_sources", map[string]any{"status": "active"}, &src)
	if len(src.Sources) != 3 { // the two found, and the job's site
		t.Errorf("active sources = %+v", src)
	}
	var one sourceResultOut
	if res := callTool(t, cs, "set_source_status", map[string]any{"domain": "herald.example", "status": "paused"}, &one); res.IsError || one.Source.Status != "paused" {
		t.Errorf("pause = %+v %s", one, errorText(res))
	}
	if res := callTool(t, cs, "set_source_status", map[string]any{"domain": "herald.example", "status": "asleep"}, nil); !res.IsError {
		t.Error("bad status: want an error")
	}
	one = sourceResultOut{}
	if res := callTool(t, cs, "add_source", map[string]any{"url": "https://gazette.example/x", "name": "Gazette", "schedule": "@hourly"}, &one); res.IsError ||
		one.Source.Origin != "manual" || one.Source.Schedule != "@hourly" {
		t.Errorf("add = %+v %s", one, errorText(res))
	}
	one = sourceResultOut{}
	if res := callTool(t, cs, "set_source_status", map[string]any{"domain": "gazette.example", "schedule": ""}, &one); res.IsError || one.Source.Schedule != "" {
		t.Errorf("shared schedule = %+v %s", one, errorText(res))
	}
	if res := callTool(t, cs, "set_source_status", map[string]any{"domain": "gazette.example"}, nil); !res.IsError {
		t.Error("neither status nor schedule: want an error")
	}
	if res := callTool(t, cs, "remove_source", map[string]any{"domain": "gazette.example"}, nil); res.IsError {
		t.Errorf("remove: %s", errorText(res))
	}
	if res := callTool(t, cs, "remove_source", map[string]any{"domain": "gazette.example"}, nil); !res.IsError {
		t.Error("remove twice: want an error")
	}

	// The schema checks topics and periods before the tool runs.
	for name, args := range map[string]map[string]any{
		"unknown topic":    {"topic": "WEATHER"},
		"bad period":       {"period": "week"},
		"unknown provider": {"provider": "altavista"},
	} {
		if res := callTool(t, cs, "search_news", args, nil); !res.IsError {
			t.Errorf("%s: want an error", name)
		}
	}
}
