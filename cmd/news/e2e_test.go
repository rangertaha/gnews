// SPDX-License-Identifier: MIT

package main

// End-to-end tests: each runs the whole CLI in-process, exactly as the binary
// would (argument parsing, network, extraction, output, exit code), against a
// local fake news site. No external network is used.

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/testsite"
)

type result struct {
	code           int
	stdout, stderr string
}

func runCLI(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"news"}, args...), strings.NewReader(stdin), &out, &errb)
	return result{code, out.String(), errb.String()}
}

func mustOK(t *testing.T, r result) {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
}

func decodeArticles(t *testing.T, s string) []map[string]any {
	t.Helper()
	var arts []map[string]any
	if err := json.Unmarshal([]byte(s), &arts); err != nil {
		t.Fatalf("output is not a JSON array: %v\n%s", err, s)
	}
	return arts
}

func site(t *testing.T) string { return testsite.New(t, "../../testdata").URL }

func TestArticleJSONMatchesNewspaper4kSchema(t *testing.T) {
	base := site(t)
	r := runCLI(t, "", "--url", base+testsite.TransitPath)
	mustOK(t, r)

	// Keys, in order: newspaper4k's to_json fields, then our extras.
	dec := json.NewDecoder(strings.NewReader(r.stdout))
	var keys []string
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch v := tok.(type) {
		case json.Delim:
			if v == '{' || v == '[' {
				depth++
			} else {
				depth--
			}
		case string:
			if depth == 2 && dec.More() {
				keys = append(keys, v)
				var skip json.RawMessage
				_ = dec.Decode(&skip)
			}
		}
	}
	want := append(append([]string{}, newspaper.JSONFields...), "publisher", "keyword_scores", "entities")
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys =\n%v\nwant\n%v", keys, want)
	}

	a := decodeArticles(t, r.stdout)[0]
	checks := map[string]any{
		"title":          "City Council Approves New Transit Plan",
		"language":       "en",
		"meta_lang":      "en",
		"meta_site_name": "The Daily Example",
		"publish_date":   "2026-03-14T09:30:00Z",
		"top_image":      "https://example.com/images/transit-hero.jpg",
		"url":            base + testsite.TransitPath,
	}
	for k, v := range checks {
		if a[k] != v {
			t.Errorf("%s = %v, want %v", k, a[k], v)
		}
	}
	if authors := a["authors"].([]any); len(authors) != 1 || authors[0] != "Jane Reporter" {
		t.Errorf("authors = %v", authors)
	}
	if !strings.Contains(a["text"].(string), "Mayor Patricia Gonzalez") {
		t.Errorf("text missing body: %q", a["text"])
	}
	if len(a["keywords"].([]any)) != 10 || a["summary"] == "" {
		t.Errorf("NLP fields not filled: keywords=%v summary=%q", a["keywords"], a["summary"])
	}
}

func TestURLInputModes(t *testing.T) {
	base := site(t)
	list := base + testsite.TransitPath + "\n\n# a comment\n" + base + testsite.SummitPath + "\n"
	file := filepath.Join(t.TempDir(), "urls.txt")
	if err := os.WriteFile(file, []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := map[string]result{
		"urls-from-file":  runCLI(t, "", "--urls-from-file", file),
		"uf short form":   runCLI(t, "", "-uf", file),
		"urls-from-stdin": runCLI(t, list, "--urls-from-stdin"),
		"us short form":   runCLI(t, list, "-us"),
		"positional args": runCLI(t, "", "article", base+testsite.TransitPath, base+testsite.SummitPath),
	}
	for name, r := range cases {
		t.Run(name, func(t *testing.T) {
			mustOK(t, r)
			arts := decodeArticles(t, r.stdout)
			if len(arts) != 2 {
				t.Fatalf("got %d articles, want 2", len(arts))
			}
			// Output keeps input order even though downloads run in parallel.
			if arts[0]["title"] != "City Council Approves New Transit Plan" ||
				arts[1]["title"] != "Global Summit Concludes With Agreement" {
				t.Errorf("titles = %v, %v", arts[0]["title"], arts[1]["title"])
			}
		})
	}
}

func TestHTMLFromFile(t *testing.T) {
	html, err := os.ReadFile("../../testdata/article.html")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]result{
		"file with url": runCLI(t, "", "-u", "https://example.com/story/1", "-hf", "../../testdata/article.html"),
		"file only":     runCLI(t, "", "--html-from-file", "../../testdata/article.html"),
		"stdin":         runCLI(t, string(html), "-hf", "-", "-u", "https://example.com/story/1"),
	} {
		t.Run(name, func(t *testing.T) {
			mustOK(t, r)
			a := decodeArticles(t, r.stdout)[0]
			if a["title"] != "City Council Approves New Transit Plan" {
				t.Errorf("title = %v", a["title"])
			}
		})
	}
}

func TestOutputFormats(t *testing.T) {
	url := site(t) + testsite.TransitPath

	t.Run("csv", func(t *testing.T) {
		r := runCLI(t, "", "-u", url, "-of", "csv")
		mustOK(t, r)
		rows, err := csv.NewReader(strings.NewReader(r.stdout)).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || !reflect.DeepEqual(rows[0], newspaper.JSONFields) {
			t.Fatalf("rows = %d, header = %v", len(rows), rows[0])
		}
		var authors []string
		if err := json.Unmarshal([]byte(rows[1][11]), &authors); err != nil || authors[0] != "Jane Reporter" {
			t.Errorf("authors cell = %q", rows[1][11])
		}
	})
	t.Run("text", func(t *testing.T) {
		r := runCLI(t, "", "-u", url, "-of", "text")
		mustOK(t, r)
		if !strings.HasPrefix(r.stdout, "City Council Approves New Transit Plan\n\nThe city council voted") {
			t.Errorf("text output starts %q", r.stdout[:min(80, len(r.stdout))])
		}
	})
	t.Run("jsonl", func(t *testing.T) {
		r := runCLI(t, "", "article", "-of", "jsonl", url, url)
		mustOK(t, r)
		lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
		if len(lines) != 2 {
			t.Fatalf("got %d lines", len(lines))
		}
		for _, l := range lines {
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Errorf("bad line: %v", err)
			}
		}
	})
	t.Run("pretty", func(t *testing.T) {
		r := runCLI(t, "", "-u", url, "-of", "pretty")
		mustOK(t, r)
		for _, s := range []string{"Authors:   Jane Reporter", "Summary", "Text", "Michael Chen (person)"} {
			if !strings.Contains(r.stdout, s) {
				t.Errorf("pretty output missing %q", s)
			}
		}
	})
	t.Run("output-file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "out.json")
		r := runCLI(t, "", "-u", url, "-o", file)
		mustOK(t, r)
		if r.stdout != "" {
			t.Errorf("stdout should be empty, got %q", r.stdout)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if len(decodeArticles(t, string(b))) != 1 {
			t.Error("file does not hold one article")
		}
	})
}

func TestParsingOptions(t *testing.T) {
	base := site(t)
	url := base + testsite.TransitPath

	t.Run("skip-nlp", func(t *testing.T) {
		r := runCLI(t, "", "-u", url, "--skip-nlp")
		mustOK(t, r)
		a := decodeArticles(t, r.stdout)[0]
		if len(a["keywords"].([]any)) != 0 || a["summary"] != "" {
			t.Errorf("NLP ran: %v %q", a["keywords"], a["summary"])
		}
	})
	t.Run("max-nr-keywords", func(t *testing.T) {
		r := runCLI(t, "", "-u", url, "--max-nr-keywords", "3")
		mustOK(t, r)
		if n := len(decodeArticles(t, r.stdout)[0]["keywords"].([]any)); n != 3 {
			t.Errorf("got %d keywords", n)
		}
	})
	t.Run("language", func(t *testing.T) {
		r := runCLI(t, "", "-u", url, "-l", "de", "--skip-nlp")
		mustOK(t, r)
		a := decodeArticles(t, r.stdout)[0]
		if a["language"] != "de" || a["meta_lang"] != "en" {
			t.Errorf("language = %v, meta_lang = %v", a["language"], a["meta_lang"])
		}
	})
	t.Run("hmm extractor", func(t *testing.T) {
		r := runCLI(t, "", "-u", url, "--extractor", "hmm", "--skip-nlp")
		mustOK(t, r)
		if !strings.Contains(decodeArticles(t, r.stdout)[0]["text"].(string), "Riverside Transit Coalition") {
			t.Error("hmm extractor lost the body")
		}
	})
	t.Run("read-more-link", func(t *testing.T) {
		r := runCLI(t, "", "-u", base+"/teaser", "--read-more-link", `//a[@class="read-more"]`, "--skip-nlp")
		mustOK(t, r)
		a := decodeArticles(t, r.stdout)[0]
		if a["title"] != "City Council Approves New Transit Plan" || a["read_more_link"] != `//a[@class="read-more"]` {
			t.Errorf("title = %v, read_more_link = %v", a["title"], a["read_more_link"])
		}
		if a["url"] != url {
			t.Errorf("url = %v, want the followed link", a["url"])
		}
	})
	t.Run("redirect", func(t *testing.T) {
		r := runCLI(t, "", "-u", base+"/moved", "--skip-nlp")
		mustOK(t, r)
		if title := decodeArticles(t, r.stdout)[0]["title"]; title != "City Council Approves New Transit Plan" {
			t.Errorf("title = %v", title)
		}
	})
	t.Run("follow-meta-refresh", func(t *testing.T) {
		// Without the flag the stub page itself is parsed, and it holds no
		// article.
		r := runCLI(t, "", "-u", base+"/refresh", "--skip-nlp")
		if r.code != exitRuntime || !strings.Contains(r.stderr, "no article content") {
			t.Errorf("without the flag: exit %d, stderr %q", r.code, r.stderr)
		}
		r = runCLI(t, "", "-u", base+"/refresh", "--follow-meta-refresh", "--skip-nlp")
		mustOK(t, r)
		if title := decodeArticles(t, r.stdout)[0]["title"]; title != "City Council Approves New Transit Plan" {
			t.Errorf("title = %v", title)
		}
	})
	t.Run("network flags reach the server", func(t *testing.T) {
		r := runCLI(t, "", "-u", base+"/echo-headers", "-of", "text", "--skip-nlp",
			"-ua", "test-agent/1.0", "--cookies", "session=abc", "-H", "X-Test: yes")
		mustOK(t, r)
		for _, s := range []string{"test-agent/1.0", "session=abc", "yes"} {
			if !strings.Contains(r.stdout, s) {
				t.Errorf("server did not see %q:\n%s", s, r.stdout)
			}
		}
	})
}

func TestFailures(t *testing.T) {
	base := site(t)

	t.Run("one bad URL among good ones", func(t *testing.T) {
		r := runCLI(t, "", "article", base+testsite.TransitPath, base+"/blocked", base+"/report.pdf")
		if r.code != exitRuntime {
			t.Fatalf("exit %d, want %d", r.code, exitRuntime)
		}
		if n := len(decodeArticles(t, r.stdout)); n != 1 {
			t.Errorf("got %d articles, want the 1 good one", n)
		}
		for _, s := range []string{"403", "Cloudflare", "binary content"} {
			if !strings.Contains(r.stderr, s) {
				t.Errorf("stderr missing %q:\n%s", s, r.stderr)
			}
		}
	})
	t.Run("missing page", func(t *testing.T) {
		r := runCLI(t, "", "-u", base+"/nope")
		if r.code != exitRuntime || !strings.Contains(r.stderr, "404") {
			t.Errorf("exit %d, stderr %q", r.code, r.stderr)
		}
	})

	usage := map[string][]string{
		"no urls":           {"article"},
		"two url sources":   {"-u", base, "-us"},
		"bad format":        {"-u", base, "-of", "xml"},
		"bad extractor":     {"-u", base, "--extractor", "crf"},
		"unknown flag":      {"--nope"},
		"bad header":        {"-u", base, "-H", "novalue"},
		"build without url": {"build"},
		"topics with one":   {"topics", base},
		"bad gnews topic":   {"gnews", "--topic", "GOSSIP"},
	}
	for name, args := range usage {
		t.Run(name, func(t *testing.T) {
			if r := runCLI(t, "", args...); r.code != exitUsage {
				t.Errorf("exit %d, want %d (stderr %q)", r.code, exitUsage, r.stderr)
			}
		})
	}
}

func TestBuild(t *testing.T) {
	base := site(t)

	r := runCLI(t, "", "build", base, "-of", "json")
	mustOK(t, r)
	var s struct {
		Domain     string   `json:"domain"`
		Categories []string `json:"categories"`
		Feeds      []string `json:"feeds"`
		Articles   []string `json:"articles"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &s); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	if !reflect.DeepEqual(s.Categories, []string{base + "/sports", base + "/world"}) {
		t.Errorf("categories = %v", s.Categories)
	}
	if !reflect.DeepEqual(s.Feeds, []string{base + "/feed.xml"}) {
		t.Errorf("feeds = %v", s.Feeds)
	}
	want := []string{base + testsite.HarborPath, base + testsite.SummitPath, base + testsite.TransitPath, base + testsite.WirePath}
	slices.Sort(s.Articles) // listed freshest first; compare as a set
	if !reflect.DeepEqual(s.Articles, want) {
		t.Errorf("articles =\n%v\nwant\n%v", s.Articles, want)
	}

	t.Run("feeds only", func(t *testing.T) {
		r := runCLI(t, "", "build", base, "--feeds", "-of", "text")
		mustOK(t, r)
		if strings.TrimSpace(r.stdout) != base+"/feed.xml" {
			t.Errorf("got %q", r.stdout)
		}
	})
	t.Run("only-homepage", func(t *testing.T) {
		r := runCLI(t, "", "build", base, "--only-homepage", "-of", "text")
		mustOK(t, r)
		if strings.Contains(r.stdout, testsite.SummitPath) {
			t.Error("found an article that is only linked from a category page")
		}
	})
	t.Run("limit", func(t *testing.T) {
		r := runCLI(t, "", "build", base, "-n", "2", "-of", "text")
		mustOK(t, r)
		if n := len(strings.Fields(r.stdout)); n != 2 {
			t.Errorf("got %d URLs", n)
		}
	})
	t.Run("download", func(t *testing.T) {
		r := runCLI(t, "", "build", base, "--download", "--keep-all", "--skip-nlp", "-of", "json")
		mustOK(t, r)
		arts := decodeArticles(t, r.stdout)
		if len(arts) != 4 {
			t.Fatalf("got %d articles", len(arts))
		}
		for _, a := range arts {
			if a["title"] == "" || a["text"] == "" {
				t.Errorf("article %v not parsed", a["url"])
			}
		}
		// The fixture articles are shorter than MinBodyWords, so without
		// --keep-all they are all dropped as non-articles.
		r = runCLI(t, "", "build", base, "--download", "--skip-nlp", "-of", "json")
		mustOK(t, r)
		if n := len(decodeArticles(t, r.stdout)); n != 0 {
			t.Errorf("got %d articles, want 0", n)
		}
	})
	t.Run("memoize", func(t *testing.T) {
		dir := t.TempDir()
		first := runCLI(t, "", "build", base, "--memoize", "--cache-dir", dir, "-of", "text")
		second := runCLI(t, "", "build", base, "--memoize", "--cache-dir", dir, "-of", "text")
		mustOK(t, first)
		mustOK(t, second)
		if len(strings.Fields(first.stdout)) != 4 || strings.TrimSpace(second.stdout) != "" {
			t.Errorf("first run %q, second run %q", first.stdout, second.stdout)
		}
		mustOK(t, runCLI(t, "", "cache", "clean", "--cache-dir", dir, base))
		third := runCLI(t, "", "build", base, "--memoize", "--cache-dir", dir, "-of", "text")
		if len(strings.Fields(third.stdout)) != 4 {
			t.Errorf("after cache clean got %q", third.stdout)
		}
	})
}

func TestSearch(t *testing.T) {
	t.Setenv("NEWSPAPER_CLIENT_CONFIG", filepath.Join(t.TempDir(), "client.yaml"))
	feed := `<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>
<item><title>Transit plan approved</title><link>https://news.google.com/rss/articles/a</link>
<source url="https://www.citypaper.example">City Paper</source></item>
<item><title>Transit fares frozen</title><link>https://news.google.com/rss/articles/b</link>
<source url="https://citypaper.example">City Paper</source></item>
<item><title>Bus lanes open</title><link>https://news.google.com/rss/articles/c</link>
<source url="https://herald.example">Herald</source></item></channel></rss>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(feed))
	}))
	t.Cleanup(srv.Close)
	old := newspaper.GoogleNewsBaseURL
	newspaper.GoogleNewsBaseURL = srv.URL + "/rss"
	t.Cleanup(func() { newspaper.GoogleNewsBaseURL = old })

	r := runCLI(t, "", "search", "transit", "--keep-links")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "Transit plan approved\n  City Paper") {
		t.Errorf("search = %q", r.stdout)
	}
	r = runCLI(t, "", "search", "transit", "--publishers")
	mustOK(t, r)
	if !strings.HasPrefix(r.stdout, "   2  citypaper.example") || !strings.Contains(r.stdout, "herald.example") {
		t.Errorf("publishers = %q", r.stdout)
	}
	r = runCLI(t, "", "gnews", "--keyword", "transit", "--no-decode", "-of", "text") // the old name
	mustOK(t, r)
	if len(strings.Fields(r.stdout)) != 3 {
		t.Errorf("gnews = %q", r.stdout)
	}
	for _, args := range [][]string{
		{"search", "--start-date", "yesterday"},
		{"search", "x", "--keyword", "y"},
		{"search", "x", "--provider", "gdelt", "--topic", "SCIENCE"},
		{"search", "--provider", "nope", "x"},
	} {
		if r := runCLI(t, "", args...); r.code != exitUsage {
			t.Errorf("%v: exit %d, want %d (%s)", args, r.code, exitUsage, r.stderr)
		}
	}
	r = runCLI(t, "", "providers")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "google-news (default) — Google News") || !strings.Contains(r.stdout, "gdelt — GDELT") {
		t.Errorf("providers = %q", r.stdout)
	}
}

func TestOfflineCommands(t *testing.T) {
	html, err := os.ReadFile("../../testdata/article.html")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("fulltext", func(t *testing.T) {
		for _, r := range []result{
			runCLI(t, string(html), "fulltext"),
			runCLI(t, "", "fulltext", "../../testdata/article.html"),
		} {
			mustOK(t, r)
			if !strings.HasPrefix(r.stdout, "The city council voted") || strings.Contains(r.stdout, "Privacy") {
				t.Errorf("fulltext = %q", r.stdout[:min(100, len(r.stdout))])
			}
		}
	})
	t.Run("languages", func(t *testing.T) {
		r := runCLI(t, "", "languages")
		mustOK(t, r)
		langs := strings.Fields(r.stdout)
		if len(langs) < 70 || !strings.Contains(r.stdout, "en\n") || !strings.Contains(r.stdout, "zh") {
			t.Errorf("got %d languages", len(langs))
		}
	})
	t.Run("popular", func(t *testing.T) {
		r := runCLI(t, "", "popular")
		mustOK(t, r)
		if !strings.Contains(r.stdout, "http://apnews.com") {
			t.Error("popular list missing apnews.com")
		}
	})
	t.Run("version", func(t *testing.T) {
		for _, args := range [][]string{{"version"}, {"--version"}} {
			r := runCLI(t, "", args...)
			mustOK(t, r)
			if !strings.Contains(r.stdout, newspaper.Version()) {
				t.Errorf("%v printed %q", args, r.stdout)
			}
		}
	})
	t.Run("help", func(t *testing.T) {
		r := runCLI(t, "")
		mustOK(t, r)
		if !strings.Contains(r.stdout, "--urls-from-stdin") {
			t.Error("help does not list the article flags")
		}
	})
}

func TestTopics(t *testing.T) {
	base := site(t)
	r := runCLI(t, "", "topics", "-k", "2", "-of", "json",
		base+testsite.TransitPath, base+testsite.HarborPath, base+testsite.SummitPath)
	mustOK(t, r)
	var topics []newspaper.Topic
	if err := json.Unmarshal([]byte(r.stdout), &topics); err != nil {
		t.Fatal(err)
	}
	if len(topics) != 2 || len(topics[0].Words) == 0 {
		t.Errorf("topics = %+v", topics)
	}
}

func TestSearchSaveAndSources(t *testing.T) {
	base := site(t)
	feed := `<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>
<item><title>Transit plan approved</title><link>` + base + testsite.TransitPath + `</link>
<source url="https://www.citypaper.example">City Paper</source></item></channel></rss>`
	rss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(feed))
	}))
	t.Cleanup(rss.Close)
	old := newspaper.GoogleNewsBaseURL
	newspaper.GoogleNewsBaseURL = rss.URL + "/rss"
	t.Cleanup(func() { newspaper.GoogleNewsBaseURL = old })
	url, _ := newsServer(t)
	conf := filepath.Join(t.TempDir(), "client.yaml")
	if err := os.WriteFile(conf, []byte("servers: [{name: home, url: '"+url+"'}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NEWSPAPER_CLIENT_CONFIG", conf)

	r := runCLI(t, "", "search", "transit", "--keep-links", "--save")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "Transit plan approved") || !strings.Contains(r.stderr, "home: saved 1 of 1 articles") ||
		!strings.Contains(r.stderr, "1 new, 1 crawled") {
		t.Errorf("search --save: %q %q", r.stdout, r.stderr)
	}
	r = runCLI(t, "", "sources")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "citypaper.example") || !strings.Contains(r.stdout, "jobs.example") {
		t.Errorf("sources = %q", r.stdout)
	}
	r = runCLI(t, "", "watches")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "transit") || !strings.Contains(r.stdout, "      1  ") {
		t.Errorf("watches = %q", r.stdout)
	}
	mustOK(t, runCLI(t, "", "sources", "pause", "citypaper.example"))
	r = runCLI(t, "", "sources", "list", "--status", "paused", "-of", "text")
	mustOK(t, r)
	if r.stdout != "citypaper.example\n" {
		t.Errorf("paused = %q", r.stdout)
	}
	r = runCLI(t, "", "sources", "add", "https://www.gazette.example/news", "--name", "Gazette")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "gazette.example: active, on the shared sources schedule (https://www.gazette.example/)") {
		t.Errorf("add = %q", r.stdout)
	}
	r = runCLI(t, "", "sources", "schedule", "gazette.example", "@hourly")
	mustOK(t, r)
	if r.stdout != "gazette.example: active, crawled @hourly\n" {
		t.Errorf("schedule = %q", r.stdout)
	}
	r = runCLI(t, "", "sources", "add", "wire.example", "--schedule", "*/30 * * * *")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "wire.example: active, crawled */30 * * * *") {
		t.Errorf("add with schedule = %q", r.stdout)
	}
	if r := runCLI(t, "", "sources", "schedule", "wire.example", "now and then"); r.code != exitRuntime || !strings.Contains(r.stderr, "schedule") {
		t.Errorf("bad schedule: %d %q", r.code, r.stderr)
	}
	r = runCLI(t, "", "sources")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "*/30 * * * *") || !strings.Contains(r.stdout, "shared") {
		t.Errorf("sources with schedules = %q", r.stdout)
	}
	mustOK(t, runCLI(t, "", "sources", "remove", "gazette.example"))
	for _, args := range [][]string{
		{"sources", "approve"},
		{"sources", "schedule", "wire.example"},
		{"sources", "list", "--status", "asleep"},
		{"sources", "list", "--server", "nope"},
		{"search", "x", "--save", "--publishers"},
	} {
		if r := runCLI(t, "", args...); r.code == 0 {
			t.Errorf("%v: want a failure", args)
		}
	}
	if r := runCLI(t, "", "sources", "remove", "gazette.example"); r.code != exitRuntime {
		t.Errorf("remove twice: exit %d", r.code)
	}
}

// news backfill downloads, extracts and saves the stories a site's archive
// sitemaps list for the window, and only those.
func TestBackfillCommand(t *testing.T) {
	var base string
	var sb strings.Builder
	for i := range 30 {
		fmt.Fprintf(&sb, "<p>The council said on Monday that part %d of the harbour plan would be put to a vote in the spring, after a long debate.</p>", i)
	}
	body := sb.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			_, _ = w.Write([]byte(`<html><body><a href="/news/today-big-story-here">Today</a></body></html>`))
		case r.URL.Path == "/robots.txt":
			fmt.Fprintf(w, "Sitemap: %s/sitemaps/index.xml\n", base)
		case r.URL.Path == "/sitemaps/index.xml":
			fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%[1]s/sitemaps/2026-09.xml</loc></sitemap><sitemap><loc>%[1]s/sitemaps/2026-10.xml</loc></sitemap></sitemapindex>`, base)
		case r.URL.Path == "/sitemaps/2026-09.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%[1]s/news/2026/09/10/harbour-plan</loc><lastmod>2026-09-10T08:00:00Z</lastmod></url></urlset>`, base)
		case r.URL.Path == "/sitemaps/2026-10.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%[1]s/news/2026/10/02/october-story</loc><lastmod>2026-10-02T08:00:00Z</lastmod></url></urlset>`, base)
		case strings.HasPrefix(r.URL.Path, "/news/"):
			fmt.Fprintf(w, `<html><head><title>Harbour plan</title></head><body><article><h1>Harbour plan</h1>%s</article></body></html>`, body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	db := filepath.Join(t.TempDir(), "news.db")

	if r := runCLI(t, "", "backfill", base); r.code == 0 || !strings.Contains(r.stderr, "--since") {
		t.Errorf("backfill without --since: code %d, %q", r.code, r.stderr)
	}
	r := runCLI(t, "", "backfill", base, "--since", "2026-09-01", "--until", "2026-10-01", "--skip-nlp", "--db", db, "-of", "json")
	mustOK(t, r)
	r = runCLI(t, "", "db", "list", "--db", db, "-of", "json")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "/news/2026/09/10/harbour-plan") || strings.Contains(r.stdout, "october-story") || strings.Contains(r.stdout, "today-big-story") {
		t.Errorf("saved:\n%s", r.stdout)
	}
}
