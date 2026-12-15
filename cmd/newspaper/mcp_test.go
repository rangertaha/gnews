// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/testsite"
	"github.com/rangertaha/newspaper/store"
)

// mcpSession connects an MCP client to a fresh server over an in-memory
// transport, the way an agent would over stdio.
func mcpSession(t *testing.T) *mcp.ClientSession { return mcpSessionWith(t, nil) }

func mcpSessionWith(t *testing.T, st *store.Store) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	srvT, ct := mcp.NewInMemoryTransports()
	srv := newMCPServer(newspaper.DefaultConfig(), false, st)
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
		"search_google_news", "fulltext", "find_topics", "list_languages"} {
		if !got[want] {
			t.Errorf("missing tool %s", want)
		}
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
