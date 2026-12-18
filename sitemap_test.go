// SPDX-License-Identifier: MIT

package newspaper

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildReadsSitemaps(t *testing.T) {
	fresh := time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)
	old := time.Now().Add(-30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nDisallow: /\n\nSitemap: %s/index.xml\n", base)
		case "/index.xml":
			fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/sitemaps/news.xml</loc></sitemap>`+
				`<sitemap><loc>%s/sitemaps/2019.xml</loc><lastmod>2019-01-01</lastmod></sitemap></sitemapindex>`, base, base)
		case "/sitemaps/news.xml":
			fmt.Fprintf(w, `<urlset xmlns:news="http://www.google.com/schemas/sitemap-news/0.9">`+
				`<url><loc>%s/world/storm-hits-the-coast</loc><news:news><news:publication_date>%s</news:publication_date></news:news></url>`+
				`<url><loc>%s/world/last-months-story-here</loc><news:news><news:publication_date>%s</news:publication_date></news:news></url>`+
				`<url><loc>https://elsewhere.example/a-b-c-story</loc><news:news><news:publication_date>%s</news:publication_date></news:news></url>`+
				`</urlset>`, base, fresh, base, old, fresh)
		case "/sitemaps/2019.xml":
			t.Error("read a sitemap last changed in 2019")
		default:
			_, _ = w.Write([]byte(`<html><body><a href="/world">World</a></body></html>`))
		}
	}))
	defer srv.Close()
	base = srv.URL

	// The default ignores robots.txt rules (Disallow: /) and reads its
	// sitemaps.
	s := NewSource(srv.URL)
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range s.Articles {
		got = append(got, strings.TrimPrefix(a.URL, srv.URL))
	}
	if !slices.Equal(got, []string{"/world/storm-hits-the-coast"}) {
		t.Errorf("articles = %q, want only the fresh, on-site news-sitemap entry", got)
	}

	// Obeying the rules, Disallow: / leaves nothing to crawl.
	cfg := DefaultConfig()
	cfg.IgnoreRobotsTxt = false
	s = NewSourceWithConfig(srv.URL, cfg)
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err == nil && len(s.Articles) > 0 {
		t.Errorf("obeying robots.txt, got %d articles", len(s.Articles))
	}
}

func TestSitemapDate(t *testing.T) {
	for in, ok := range map[string]bool{"2026-12-15T10:00:00Z": true, "2026-12-15T10:00+01:00": true, "2026-12-15": true, "yesterday": false} {
		if got := !sitemapDate(in).IsZero(); got != ok {
			t.Errorf("%q: %v", in, got)
		}
	}
}

func TestSitemapsNewsFirstAndSection(t *testing.T) {
	fresh := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == "/robots.txt":
			// More sitemaps than a build reads, the news index last.
			for i := range 15 {
				fmt.Fprintf(w, "Sitemap: %s/lang%d/sitemap.xml\n", base, i)
			}
			fmt.Fprintf(w, "Sitemap: %s/news-index.xml\n", base)
		case p == "/news-index.xml":
			fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/de/news-sitemap.xml</loc></sitemap>`+
				`<sitemap><loc>%s/en/news-sitemap.xml</loc></sitemap></sitemapindex>`, base, base)
		case strings.HasSuffix(p, "/news-sitemap.xml"):
			lang := strings.Split(p, "/")[1]
			fmt.Fprintf(w, `<urlset xmlns:news="http://www.google.com/schemas/sitemap-news/0.9">`+
				`<url><loc>%s/%s/world/a-story-%s</loc><news:news><news:publication_date>%s</news:publication_date></news:news></url></urlset>`,
				base, lang, lang, fresh)
		case strings.HasSuffix(p, "/sitemap.xml"):
			_, _ = w.Write([]byte(`<urlset></urlset>`))
		default:
			_, _ = w.Write([]byte(`<html><body></body></html>`))
		}
	}))
	defer srv.Close()
	base = srv.URL

	s := NewSource(srv.URL + "/en")
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true, KnownFeeds: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{srv.URL + "/en/news-sitemap.xml"}; !slices.Equal(s.NewsSitemaps, want) {
		t.Errorf("gnews sitemaps = %q, want the section's own %q", s.NewsSitemaps, want)
	}
	var got []string
	for _, a := range s.Articles {
		got = append(got, strings.TrimPrefix(a.URL, srv.URL))
	}
	if !slices.Contains(got, "/en/world/a-story-en") {
		t.Errorf("articles = %q: the news index, listed last, was not read", got)
	}
}

func TestMaxCategories(t *testing.T) {
	var mu sync.Mutex
	var visited []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			// Sections linked out of alphabetical order.
			_, _ = w.Write([]byte(`<html><body><a href="/world">World</a><a href="/politics">Politics</a>` +
				`<a href="/business">Business</a><a href="/arts">Arts</a><a href="/world">World again</a></body></html>`))
			return
		}
		if strings.Count(r.URL.Path, "/") == 1 && !strings.Contains(r.URL.Path, ".") {
			mu.Lock()
			visited = append(visited, r.URL.Path)
			mu.Unlock()
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	s := NewSource(srv.URL)
	if err := s.BuildWith(BuildOptions{MaxCategories: 2, KnownFeeds: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(visited)
	if !slices.Equal(visited, []string{"/politics", "/world"}) {
		t.Errorf("visited %q, want the first two the homepage links", visited)
	}
	if len(s.Categories) != 4 {
		t.Errorf("categories = %q, want all four listed", s.Categories)
	}
}

func TestNewsSection(t *testing.T) {
	for u, want := range map[string]bool{
		"https://x.com/world":            true,
		"https://x.com/ausland/":         true,
		"https://x.com/politics":         true,
		"https://x.com/impressum":        false,
		"https://x.com/games/":           false,
		"https://x.com/audio/":           false,
		"https://x.com/karriere/":        false,
		"https://x.com/barrierefreiheit": false,
		"https://x.com/torontostudios":   false,
		"https://x.com/music":            false,
		"https://x.com/listen":           false,
		"https://x.com/video":            false,
		"https://x.com/livestyle":        true,
		"https://x.com/ethics/":          false,
		"https://x.com/corrections":      false,
		"https://x.com/weather":          false,
		"https://x.com/lite":             false,
		"https://x.com/mundo":            false,
		"https://x.com/portuguese":       false,
		"https://x.com/lite/news":        true,
		"https://x.com/world/burmese":    true,
	} {
		if got := newsSection(u); got != want {
			t.Errorf("%s: %v", u, got)
		}
	}
}

func TestEnoughSkipsSections(t *testing.T) {
	fresh := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	var base string
	var sections, probes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/sport":
			// No feed declared: a site with none known is probed.
			_, _ = w.Write([]byte(`<html><body><a href="/world">World</a></body></html>`))
		case "/robots.txt":
			fmt.Fprintf(w, "Sitemap: %s/news.xml\n", base)
		case "/news.xml":
			_, _ = w.Write([]byte(`<urlset xmlns:news="http://www.google.com/schemas/sitemap-news/0.9">`))
			for i := range 3 {
				fmt.Fprintf(w, `<url><loc>%s/world/2026/story-number-%d</loc><news:news><news:publication_date>%s</news:publication_date></news:news></url>`, base, i, fresh)
			}
			_, _ = w.Write([]byte(`</urlset>`))
		case "/world":
			sections.Add(1)
		case "/feed":
			probes.Add(1)
		}
	}))
	defer srv.Close()
	base = srv.URL
	known := []string{srv.URL + "/rss"}
	build := func(u string, opts BuildOptions) *Source {
		t.Helper()
		s := NewSource(u)
		if err := s.BuildWith(opts); err != nil {
			t.Fatal(err)
		}
		return s
	}

	// Enough fresh links and known feeds: no section, no feed read.
	s := build(srv.URL, BuildOptions{Enough: 3, KnownFeeds: known})
	if sections.Load() != 0 || probes.Load() != 0 || len(s.Articles) != 3 || !slices.Equal(s.Feeds, known) {
		t.Fatalf("known feeds: sections %d, probes %d, articles %d, feeds %q", sections.Load(), probes.Load(), len(s.Articles), s.Feeds)
	}
	// No feeds known yet: sections still skipped, but feeds are looked for.
	build(srv.URL, BuildOptions{Enough: 3})
	if sections.Load() != 0 || probes.Load() != 1 {
		t.Errorf("no known feeds: sections %d, probes %d; want 0 and 1", sections.Load(), probes.Load())
	}
	// Links outside the source's path don't count: the build would drop
	// them, so it goes on to read the feeds.
	s = build(srv.URL+"/sport", BuildOptions{Enough: 3, OnlyInPath: true, KnownFeeds: known})
	if len(s.Feeds) != 0 {
		t.Errorf("out-of-path links counted as enough: feeds %q kept unread", s.Feeds)
	}
	// Too few fresh links: the sections are crawled.
	sections.Store(0)
	build(srv.URL, BuildOptions{Enough: 4})
	if sections.Load() != 1 {
		t.Errorf("too few fresh articles: sections visited %d, want 1", sections.Load())
	}
}

func TestSitemapNameRules(t *testing.T) {
	cutoff := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	for name, want := range map[string]bool{
		"https://x.com/sitemap/articles-2026-08.xml":         true,
		"https://x.com/sitemap/articles-2026-12.xml":         false,
		"https://x.com/live-updates/sitemap-202401.xml":      true,
		"https://x.com/sitemaps/article-archive/2025/11.xml": true,
		"https://x.com/sitemaps/article-new/12-12-2026.xml":  true,
		"https://x.com/sitemaps/article-new/15-12-2026.xml":  false,
		"https://x.com/sitemaps/sitemap-articles-2026-12-16": false,
		"https://x.com/news-sitemap.xml":                     false,
		"https://feeds.x.com/1032/rss.xml":                   false,
	} {
		if got := datedBefore(name, cutoff); got != want {
			t.Errorf("datedBefore(%s) = %v", name, got)
		}
	}
	for name, want := range map[string]bool{
		"https://x.com/sitemaps/sitemap-authors-a.xml":                            true,
		"https://x.com/sitemaps/sitemap-sections.xml":                             true,
		"https://x.com/sitemap/elections/sitemap_elections_legislatives-2017.xml": true,
		"https://x.com/sitemaps/sitemap-articles-2026-12-16.xml":                  false,
		"https://x.com/sitemap_news.xml":                                          false,
	} {
		if got := notStories.MatchString(name); got != want {
			t.Errorf("notStories(%s) = %v", name, got)
		}
	}
}

func TestURLDate(t *testing.T) {
	for u, want := range map[string]string{
		"https://www.euronews.com/2026/12/09/austria-extends-service":                 "2026-12-09",
		"https://www.lemonde.fr/en/international/article/2026/12/15/x_6804514_4.html": "2026-12-15",
		"https://x.com/news/2026-12-14-storm":                                         "2026-12-14",
		"https://x.com/news/storm-hits-coast":                                         "",
		"https://x.com/202612/storm":                                                  "",
	} {
		d, ok := urlDate(u)
		got := ""
		if ok {
			got = d.Format("2006-01-02")
		}
		if got != want {
			t.Errorf("urlDate(%s) = %q, want %q", u, got, want)
		}
	}
}

func TestLanguageEdition(t *testing.T) {
	for _, c := range []struct{ site, final, want string }{
		{"https://www.lemonde.fr", "https://www.lemonde.fr/en/", "/en/"},
		{"https://www.lemonde.fr/", "https://www.lemonde.fr/pt-br/", "/pt-br/"},
		{"https://www.lemonde.fr", "https://www.lemonde.fr/", ""},
		{"https://www.theguardian.com", "https://www.theguardian.com/international", ""},
		{"https://www.dw.com/en", "https://www.dw.com/en/", ""},  // not a root: the edition was asked for
		{"https://example.com", "https://other.example/en/", ""}, // another host
	} {
		if got := languageEdition(c.site, c.final); got != c.want {
			t.Errorf("languageEdition(%s, %s) = %q, want %q", c.site, c.final, got, c.want)
		}
	}
}

// Articles carry the title they were listed under: the news sitemap's, else
// the link's text.
func TestBuildListedTitles(t *testing.T) {
	fresh := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	day := time.Now().UTC().Format("2006/01/02") // URLs dated today: an old date in a URL marks it stale
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprintf(w, `<html><body><a href="/world/%s/storm-hits-coast">  Storm hits
				the coast </a> <a href="/world/%s/vote-delayed">Link text</a></body></html>`, day, day)
		case "/robots.txt":
			fmt.Fprintf(w, "Sitemap: %s/news.xml\n", base)
		case "/news.xml":
			fmt.Fprintf(w, `<urlset xmlns:news="http://www.google.com/schemas/sitemap-news/0.9"><url><loc>%s/world/%s/vote-delayed</loc>
				<news:news><news:publication_date>%s</news:publication_date><news:title>Vote delayed after bus lanes row</news:title></news:news></url></urlset>`, base, day, fresh)
		}
	}))
	defer srv.Close()
	base = srv.URL
	s := NewSource(srv.URL)
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, a := range s.Articles {
		got[strings.TrimPrefix(a.URL, srv.URL)] = a.ListedTitle
	}
	if got["/world/"+day+"/storm-hits-coast"] != "Storm hits the coast" || got["/world/"+day+"/vote-delayed"] != "Vote delayed after bus lanes row" {
		t.Errorf("listed titles %q", got)
	}
}

// A backfill reads the archive sitemaps for its window, and keeps only the
// stories dated inside it.
func TestBuildBackfill(t *testing.T) {
	var base string
	var fetched sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched.Store(r.URL.Path, true)
		month := func(m string, days ...int) {
			_, _ = w.Write([]byte(`<urlset>`))
			for _, d := range days {
				fmt.Fprintf(w, `<url><loc>%s/world/2026/%s/%02d/story-%s-%d</loc><lastmod>2026-%s-%02dT10:00:00Z</lastmod></url>`, base, m, d, m, d, m, d)
			}
			_, _ = w.Write([]byte(`</urlset>`))
		}
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><body><a href="/world/today-big-story-here">Today</a>
				<a href="/world/2026/09/20/linked-story-from-september">Old</a></body></html>`))
		case "/robots.txt":
			fmt.Fprintf(w, "Sitemap: %s/sitemap-index.xml\n", base)
		case "/sitemap-index.xml":
			fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%[1]s/sitemaps/articles-2026-08.xml</loc></sitemap>
				<sitemap><loc>%[1]s/sitemaps/articles-2026-09.xml</loc></sitemap>
				<sitemap><loc>%[1]s/sitemaps/articles-2026-12.xml</loc></sitemap>
				<sitemap><loc>%[1]s/sitemaps/authors.xml</loc></sitemap></sitemapindex>`, base)
		case "/sitemaps/articles-2026-08.xml":
			month("08", 30, 31)
		case "/sitemaps/articles-2026-09.xml":
			month("09", 1, 15, 30)
		case "/sitemaps/articles-2026-12.xml":
			month("12", 1)
		}
	}))
	defer srv.Close()
	base = srv.URL
	s := NewSource(srv.URL)
	err := s.BuildWith(BuildOptions{OnlyHomepage: true,
		Since: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), Until: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range s.Articles {
		got = append(got, strings.TrimPrefix(a.URL, srv.URL))
	}
	slices.Sort(got)
	want := []string{"/world/2026/09/01/story-09-1", "/world/2026/09/15/story-09-15",
		"/world/2026/09/20/linked-story-from-september", "/world/2026/09/30/story-09-30"}
	if !slices.Equal(got, want) {
		t.Errorf("articles %q, want %q", got, want)
	}
	for _, p := range []string{"/sitemaps/articles-2026-08.xml", "/sitemaps/articles-2026-12.xml", "/sitemaps/authors.xml"} {
		if _, ok := fetched.Load(p); ok {
			t.Errorf("read %s, outside the window", p)
		}
	}
}

// A site whose name holds "news" does not make all its sitemaps news ones.
func TestSitemapPathIgnoresHost(t *testing.T) {
	tags := "https://www.euronews.com/sitemap/lettered-pages/tags.xml"
	if strings.Contains(sitemapPath(tags), "news") || !notStories.MatchString(sitemapPath(tags)) {
		t.Errorf("tags sitemap path %q", sitemapPath(tags))
	}
	if sitemapScore("https://www.euronews.com/news.xml", "") <= sitemapScore("https://www.euronews.com/sitemap/articles.xml", "") {
		t.Error("news.xml should rank above articles.xml")
	}
	if p := sitemapPath("https://example.com/News-Sitemap.xml?page=2"); p != "/news-sitemap.xml?page=2" {
		t.Errorf("path %q", p)
	}
}

// A site whose robots.txt lists no sitemap has its news sitemap found at a
// common hand-made name.
func TestGuessedNewsSitemap(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><body><p>Home</p></body></html>`))
		case "/sitemap-google-news.xml":
			fmt.Fprintf(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:news="http://www.google.com/schemas/sitemap-news/0.9">`+
				`<url><loc>%s/television/silvia-abril-presenta-la-temporada_7074371_0.html</loc><news:news><news:publication_date>%s</news:publication_date>`+
				`<news:title>Silvia Abril presenta la temporada</news:title></news:news></url></urlset>`, base, time.Now().UTC().Format(time.RFC3339))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	s := NewSource(srv.URL)
	if err := s.BuildWith(BuildOptions{OnlyHomepage: true}); err != nil {
		t.Fatal(err)
	}
	if len(s.Articles) != 1 {
		t.Errorf("articles from a news sitemap at /sitemap-google-news.xml: %d", len(s.Articles))
	}
}
