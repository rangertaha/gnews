// SPDX-License-Identifier: MIT

package newspaper

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rangertaha/newspaper/internal/testsite"
)

func TestJSONLDAuthorsDateAndTitle(t *testing.T) {
	html := `<html><head><title>Ignored | Site</title>
<script type="application/ld+json">{"@context":"https://schema.org","@graph":[
 {"@type":"WebSite","name":"Site"},
 {"@type":["NewsArticle"],"headline":"Graph Headline","datePublished":"2026-07-01T08:00:00Z",
  "author":[{"@type":"Person","name":"Ana Ruiz"},{"@type":"Organization","name":"Site Inc"},"Bo Li"],
  "image":{"@type":"ImageObject","url":"/img/lead.jpg"}}]}</script></head>
<body><div class="author">Someone Else Entirely From The Bio Box</div><article><p>` +
		strings.Repeat("The quick report said that the council will meet again in the spring to vote. ", 6) +
		`</p></article></body></html>`
	a, err := ParseArticle("https://site.example/news/story", html, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "Graph Headline" {
		t.Errorf("Title = %q", a.Title)
	}
	if !reflect.DeepEqual(a.Authors, []string{"Ana Ruiz", "Bo Li"}) {
		t.Errorf("Authors = %q (organisations and DOM bylines must not be added)", a.Authors)
	}
	if !a.PublishDate.Equal(time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("PublishDate = %v", a.PublishDate)
	}
	if a.MetaImg != "https://site.example/img/lead.jpg" {
		t.Errorf("MetaImg = %q", a.MetaImg)
	}
	if a.CanonicalURL != "" {
		t.Errorf("CanonicalURL = %q, want empty when undeclared", a.CanonicalURL)
	}
}

func TestBylineFallbackIsStrict(t *testing.T) {
	html := `<html><body><p class="byline">By Kim Park Mon, Dec 15, 2026</p>
<div class="author">Kim Park is a senior reporter covering the environment, energy and science for us.</div>
<article><p>` + strings.Repeat("The quick report said that the council will meet again in the spring to vote. ", 6) +
		`</p></article></body></html>`
	a, err := ParseArticle("https://site.example/news/story", html, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Authors, []string{"Kim Park"}) {
		t.Errorf("Authors = %q", a.Authors)
	}
}

func TestBodySplitAcrossSiblingBlocksAndImagesSurvive(t *testing.T) {
	para := func(s string) string {
		return "<p>" + s + " " + strings.Repeat("This is part of the story and it has the words that we would expect in it. ", 3) + "</p>"
	}
	html := `<html><body><div class="body">
<div class="group">` + para("First part.") + para("Second part.") + para("Third part.") + `</div>
<figure><img src="/lead.jpg" width="800" height="450"></figure>
<div class="group">` + para("Fourth part with <a href=/a>a</a> <a href=/b>few</a> <a href=/c>inline</a> <a href=/d>links</a>.") + `</div>
<div class="group">` + para("Fifth part.") + `</div>
<aside class="related"><p>Related: other stories you might like to read on this site today.</p></aside>
</div></body></html>`
	a, err := ParseArticle("https://site.example/2026/01/01/story", html, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"First part.", "Third part.", "Fourth part", "Fifth part."} {
		if !strings.Contains(a.Text, want) {
			t.Errorf("text is missing %q", want)
		}
	}
	if strings.Contains(a.Text, "Related:") {
		t.Error("text includes the related box")
	}
	// Extraction must not have removed the figure from the page.
	if a.TopImage != "https://site.example/lead.jpg" {
		t.Errorf("TopImage = %q", a.TopImage)
	}
}

func TestChineseStopwordSegmentation(t *testing.T) {
	text := "我们的城市今天宣布了一个新的交通计划，这个计划将会改变很多人的生活。"
	if got := Fulltext("<html><body><article><p>"+strings.Repeat(text, 5)+"</p></article></body></html>", "zh"); !strings.Contains(got, "交通计划") {
		t.Errorf("Fulltext(zh) = %q", got)
	}
	a, err := ParseArticle("https://site.example/2026/01/01/zh", `<html lang="zh"><head><title>交通计划</title></head><body><article><p>`+
		strings.Repeat(text, 5)+`</p></article></body></html>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.NLP(); err != nil {
		t.Fatal(err)
	}
	if a.Language != "zh" || len(a.Keywords) == 0 {
		t.Errorf("language %q, keywords %v", a.Language, a.Keywords)
	}
	if a.Summary == "" {
		t.Error("no summary")
	}
}

func TestArticleJSONIsNewspaper4kShaped(t *testing.T) {
	a := loadFixture(t, "article.html")
	if err := a.Parse(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, f := range JSONFields {
		if _, ok := m[f]; !ok {
			t.Errorf("missing %q", f)
		}
	}
	if strings.Contains(string(b), `&`) {
		t.Error("HTML-escaped output")
	}
	empty, _ := json.Marshal(NewArticle("https://x.example/"))
	if !strings.Contains(string(empty), `"publish_date":null`) || !strings.Contains(string(empty), `"authors":[]`) {
		t.Errorf("unparsed article JSON = %s", empty)
	}
}

func TestValidityChecks(t *testing.T) {
	cfg := DefaultConfig()
	a := NewArticleWithConfig("https://site.example/video/clip-of-the-day", cfg)
	if !a.IsMediaNews() || a.IsValidBody() {
		t.Error("media detection or unparsed validity wrong")
	}
	long := "<html><head><title>Two Words Title</title><meta property=\"og:type\" content=\"article\"></head><body><article>"
	for i := 0; i < 40; i++ {
		long += fmt.Sprintf("<p>The council said on Monday that plan %d would be put to a vote in the spring.</p>", i)
	}
	long += "</article></body></html>"
	b, err := ParseArticle("https://site.example/2026/01/01/long-story", long, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !b.IsValidBody() || !b.IsValidURL() {
		t.Errorf("valid body %v, valid url %v", b.IsValidBody(), b.IsValidURL())
	}
	fp := b.Fingerprint()
	b.Text += " Updated."
	if fp == "" || fp == b.Fingerprint() {
		t.Error("fingerprint does not track the text")
	}
}

func TestTruncationLimits(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxTitle, cfg.MaxText = 4, 10
	a := NewArticleWithConfig("https://example.com/2026/03/14/x", cfg)
	data, _ := os.ReadFile("testdata/article.html")
	a.SetHTML(string(data))
	if err := a.Parse(); err != nil {
		t.Fatal(err)
	}
	if a.Title != "City" || len([]rune(a.Text)) != 10 {
		t.Errorf("title %q, text %q", a.Title, a.Text)
	}
}

func TestNetworkHelpers(t *testing.T) {
	if got := ParseCookies(" a=1; b = two ;bad; =x"); !reflect.DeepEqual(got, map[string]string{"a": "1", "b": "two"}) {
		t.Errorf("ParseCookies = %v", got)
	}
	cases := map[string]bool{
		"text/html; charset=utf-8": false, "application/xhtml+xml": false, "application/rss+xml": false,
		"application/pdf": true, "image/png": true,
	}
	for ct, want := range cases {
		if got := isBinary(ct, nil); got != want {
			t.Errorf("isBinary(%q) = %v", ct, got)
		}
	}
	if isBinary("application/octet-stream", []byte("<html><body>hi</body></html>")) {
		t.Error("HTML labelled octet-stream counted as binary")
	}
	if got := metaRefreshURL(`<META HTTP-EQUIV="Refresh" CONTENT="5; URL='/next?a=1'">`); got != "/next?a=1" {
		t.Errorf("metaRefreshURL = %q", got)
	}
	if detectProtection("<script src=/cdn-cgi/challenge-platform/h/b/x>") != "Cloudflare" || detectProtection("hello") != "" {
		t.Error("detectProtection")
	}
}

func TestFileURLDownload(t *testing.T) {
	abs, _ := filepath.Abs("testdata/article.html")
	a, err := FetchArticle("file://"+abs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "City Council Approves New Transit Plan" {
		t.Errorf("Title = %q", a.Title)
	}
}

func TestGoogleNewsURLs(t *testing.T) {
	g := NewGoogleNewsSource(nil)
	g.Period = "7d"
	g.ExcludeWebsites = []string{"spam.example"}
	u, err := g.FeedURL(GoogleNewsQuery{Keyword: "solar power", Site: "bbc.com"})
	if err != nil || !strings.Contains(u, "/search?") || !strings.Contains(u, "q=solar+power+site%3Abbc.com+-site%3Aspam.example+when%3A7d") {
		t.Errorf("search URL = %s, %v", u, err)
	}
	g.StartDate = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	u, _ = g.FeedURL(GoogleNewsQuery{Keyword: "x"})
	if !strings.Contains(u, "after%3A2026-01-02") || strings.Contains(u, "when%3A") {
		t.Errorf("dated URL = %s", u)
	}
	if u, _ := g.FeedURL(GoogleNewsQuery{Topic: "science"}); !strings.Contains(u, "/headlines/section/topic/SCIENCE?") {
		t.Errorf("topic URL = %s", u)
	}
	if u, _ := g.FeedURL(GoogleNewsQuery{Location: "New York"}); !strings.Contains(u, "/headlines/section/geo/New%20York?") {
		t.Errorf("location URL = %s", u)
	}
	if _, err := g.FeedURL(GoogleNewsQuery{Topic: "gossip"}); err == nil {
		t.Error("unknown topic accepted")
	}
	if !g.excluded("https://www.spam.example/") || g.excluded("https://ham.example/") {
		t.Error("excluded()")
	}

	// Old-style ids embed the URL.
	id := base64.RawURLEncoding.EncodeToString(append([]byte{0x08, 0x13, 0x22, 0x20}, []byte("https://pub.example/story-1")...))
	if got := decodeGNewsID(id); got != "https://pub.example/story-1" {
		t.Errorf("decodeGNewsID = %q", got)
	}
	reply := ")]}'\n\n" + `[["wrb.fr","Fbv4je","[\"garturlres\",\"https://pub.example/story-2\",1]",null,null,null,"generic"]]`
	if got, err := parseBatchExecute(reply); err != nil || got != "https://pub.example/story-2" {
		t.Errorf("parseBatchExecute = %q, %v", got, err)
	}
	if _, err := DecodeGoogleNewsURL(nil, "https://example.com/not-google"); err == nil {
		t.Error("non-Google URL accepted")
	}
}

func TestSourceBuildMemoAndParse(t *testing.T) {
	srv := testsite.New(t, "testdata")
	cfg := DefaultConfig()
	cfg.CacheDir = t.TempDir()
	cfg.MinBodyWords, cfg.MinBodySentences = 50, 3

	s, err := Build(srv.URL, cfg, BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Size() != 4 || s.Brand == "" || len(s.Feeds) != 1 {
		t.Fatalf("size %d, brand %q, feeds %v", s.Size(), s.Brand, s.Feeds)
	}
	for _, a := range s.Articles {
		if a.SourceURL == "" {
			t.Errorf("%s has no SourceURL", a.URL)
		}
	}
	s.DownloadArticles()
	s.ParseArticles()
	if s.Size() != 4 {
		t.Errorf("after parsing %d articles, want 4", s.Size())
	}

	again, _ := Build(srv.URL, cfg, BuildOptions{})
	if again.Size() != 0 {
		t.Errorf("memoized rebuild returned %d articles", again.Size())
	}
	if err := again.CleanMemoCache(); err != nil {
		t.Fatal(err)
	}
	if s3, _ := Build(srv.URL, cfg, BuildOptions{}); s3.Size() != 4 {
		t.Errorf("after CleanMemoCache got %d", s3.Size())
	}
	if err := ClearCache(cfg); err != nil {
		t.Fatal(err)
	}

	cfg.MemoizeArticles = false
	inPath, _ := Build(srv.URL+"/2026/03/14/", cfg, BuildOptions{InputHTML: `<a href="/2026/03/14/city-council-transit-plan">a</a><a href="/2025/01/01/an-older-story-elsewhere">b</a>`, OnlyHomepage: true, OnlyInPath: true})
	if got := inPath.ArticleURLs(); len(got) != 1 || !strings.Contains(got[0], "/2026/03/14/") {
		t.Errorf("only-in-path = %v", got)
	}
}

func TestFetchArticlesKeepsOrder(t *testing.T) {
	srv := testsite.New(t, "testdata")
	urls := []string{srv.URL + testsite.SummitPath, srv.URL + "/missing", srv.URL + testsite.TransitPath}
	arts := FetchArticles(urls, nil, 3)
	if arts[0].Title != "Global Summit Concludes With Agreement" || arts[2].Title != "City Council Approves New Transit Plan" {
		t.Errorf("order: %q, %q", arts[0].Title, arts[2].Title)
	}
	if arts[1].DownloadState != Failed || arts[1].DownloadError == "" {
		t.Errorf("missing page state %v %q", arts[1].DownloadState, arts[1].DownloadError)
	}
}

func TestPopularURLsAndLanguages(t *testing.T) {
	if n := len(PopularURLs()); n < 100 {
		t.Errorf("%d popular URLs", n)
	}
	if n := len(Languages()); n < 70 {
		t.Errorf("%d languages", n)
	}
}

func TestSourceFreshestFirst(t *testing.T) {
	srv := testsite.New(t, "testdata")
	cfg := DefaultConfig()
	cfg.CacheDir = t.TempDir()
	cfg.MemoizeArticles = false
	day := func(d int) string { return time.Now().AddDate(0, 0, -d).Format("2006/01/02") }
	html := `<a href="/` + day(20) + `/an-old-story-from-weeks-ago">old</a>` +
		`<a href="/news/undated-story-on-the-homepage">undated</a>` +
		`<a href="/` + day(5) + `/a-story-from-last-week">week</a>` +
		`<a href="/` + day(0) + `/a-story-from-today-here">today</a>` +
		`<a href="/` + day(1) + `/a-story-from-yesterday">yesterday</a>`
	s, err := Build(srv.URL, cfg, BuildOptions{InputHTML: html, OnlyHomepage: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string // the test site's own feed adds two more; leave them out
	for _, a := range s.Articles {
		if name := a.URL[strings.LastIndex(a.URL, "/")+1:]; strings.Contains(html, name) {
			got = append(got, name)
		}
	}
	want := []string{"a-story-from-today-here", "a-story-from-yesterday", "undated-story-on-the-homepage",
		"a-story-from-last-week", "an-old-story-from-weeks-ago"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("order = %v, want %v", got, want)
	}
	for _, a := range s.Articles {
		if strings.Contains(a.URL, "undated") != a.Listed.IsZero() {
			t.Errorf("%s listed %v", a.URL, a.Listed)
		}
	}

	s, _ = Build(srv.URL, cfg, BuildOptions{InputHTML: html, OnlyHomepage: true, MaxAge: 7 * 24 * time.Hour})
	for _, u := range s.ArticleURLs() {
		if strings.Contains(u, "weeks-ago") {
			t.Errorf("with MaxAge 7d kept %s", u)
		}
	}
}
