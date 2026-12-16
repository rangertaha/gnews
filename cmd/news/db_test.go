// SPDX-License-Identifier: MIT

package main

import (
	"encoding/csv"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rangertaha/newspaper/internal/testsite"
	"github.com/rangertaha/newspaper/store"
)

func TestDatabaseWorkflow(t *testing.T) {
	base := site(t)
	db := filepath.Join(t.TempDir(), "news.db")

	// Extract two articles and save them.
	mustOK(t, runCLI(t, "", "article", "--db", db, base+testsite.TransitPath, base+testsite.SummitPath))
	// Saving again updates rather than duplicates.
	mustOK(t, runCLI(t, "", "-u", base+testsite.TransitPath, "--db", db, "--skip-nlp"))
	// Crawl the site and save the source and its downloaded articles.
	mustOK(t, runCLI(t, "", "build", base, "--db", db, "--download", "--keep-all", "--skip-nlp", "-of", "text"))

	r := runCLI(t, "", "db", "stats", "--db", db, "-of", "json")
	mustOK(t, r)
	var stats store.Stats
	if err := json.Unmarshal([]byte(r.stdout), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Articles != 4 || stats.Sources != 1 {
		t.Errorf("stats = %+v", stats)
	}

	r = runCLI(t, "", "db", "list", "--db", db)
	mustOK(t, r)
	if !strings.Contains(r.stdout, "Global Summit Concludes With Agreement") || !strings.Contains(r.stdout, "2026-03-14") {
		t.Errorf("list:\n%s", r.stdout)
	}

	r = runCLI(t, "", "db", "list", "--db", db, "-q", "harbor commission", "-of", "json")
	mustOK(t, r)
	if arts := decodeArticles(t, r.stdout); len(arts) != 1 || arts[0]["title"] != "Harbor Cleanup Wins Federal Grant" {
		t.Errorf("search found %v", arts)
	}

	// Every fixture page declares 2026-03-14 09:30 UTC as its publish date.
	for args, want := range map[[2]string]int{
		{"--since", "2026-03-14"}: 4,
		{"--since", "2026-03-15"}: 0,
		{"--until", "2026-03-14"}: 0,
		{"--until", "2026-03-15"}: 4,
	} {
		r = runCLI(t, "", "db", "list", "--db", db, args[0], args[1], "-of", "jsonl")
		mustOK(t, r)
		if got := strings.Count(r.stdout, "\n"); got != want {
			t.Errorf("%s %s: got %d articles, want %d", args[0], args[1], got, want)
		}
	}

	r = runCLI(t, "", "db", "export", "--db", db, "-of", "csv")
	mustOK(t, r)
	rows, err := csv.NewReader(strings.NewReader(r.stdout)).ReadAll()
	if err != nil || len(rows) != 5 {
		t.Errorf("csv export: %d rows, %v", len(rows), err)
	}

	// The environment variable works in place of --db.
	t.Setenv("NEWSPAPER_DB", db)
	r = runCLI(t, "", "db", "show", base+testsite.TransitPath, "-of", "json")
	mustOK(t, r)
	if a := decodeArticles(t, r.stdout)[0]; a["title"] != "City Council Approves New Transit Plan" || a["publish_date"] != "2026-03-14T09:30:00Z" {
		t.Errorf("show = %v / %v", a["title"], a["publish_date"])
	}
	r = runCLI(t, "", "db", "show", base+testsite.TransitPath, "--html")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "<p>") {
		t.Errorf("--html printed %q", r.stdout)
	}

	r = runCLI(t, "", "db", "sources")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "2 categories, 1 feeds, 4 articles") {
		t.Errorf("sources: %q", r.stdout)
	}

	mustOK(t, runCLI(t, "", "db", "delete", base+testsite.WirePath))
	if r := runCLI(t, "", "db", "delete", base+testsite.WirePath); r.code != exitRuntime {
		t.Errorf("deleting a missing article: exit %d", r.code)
	}
	if r := runCLI(t, "", "db", "show", base+testsite.WirePath); r.code != exitRuntime {
		t.Errorf("showing a deleted article: exit %d", r.code)
	}
	t.Setenv("NEWSPAPER_DB", "")
	if r := runCLI(t, "", "db", "list"); r.code != exitUsage {
		t.Errorf("no database: exit %d, want %d", r.code, exitUsage)
	}
	if r := runCLI(t, "", "db", "list", "--db", db, "--order", "random"); r.code != exitUsage {
		t.Errorf("bad order: exit %d", r.code)
	}
}

func TestMCPSavesAndSearches(t *testing.T) {
	base := site(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "mcp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := mcpSessionWith(t, st)

	var batch extractArticlesOut
	callTool(t, cs, "extract_articles", map[string]any{
		"urls": []string{base + testsite.TransitPath, base + testsite.HarborPath},
	}, &batch)

	var found searchSavedOut
	res := callTool(t, cs, "search_saved_articles", map[string]any{"search": "harbor"}, &found)
	if res.IsError || found.Total != 1 || found.Articles[0].Title != "Harbor Cleanup Wins Federal Grant" {
		t.Errorf("search = %+v %s", found, errorText(res))
	}

	var a articleOut
	res = callTool(t, cs, "get_saved_article", map[string]any{"url": base + testsite.TransitPath, "max_chars": 100}, &a)
	if res.IsError || a.Title != "City Council Approves New Transit Plan" || !a.TextTruncated || len(a.Keywords) == 0 {
		t.Errorf("get = %+v %s", a, errorText(res))
	}
	if res := callTool(t, cs, "get_saved_article", map[string]any{"url": base + "/never-saved"}, nil); !res.IsError {
		t.Error("missing article did not error")
	}
}
