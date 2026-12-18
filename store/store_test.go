// SPDX-License-Identifier: MIT

package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
)

func fixture(t *testing.T, url, title string) *newspaper.Article {
	t.Helper()
	html, err := os.ReadFile("../testdata/article.html")
	if err != nil {
		t.Fatal(err)
	}
	a, err := newspaper.ParseArticle(url, string(html), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.NLP(); err != nil {
		t.Fatal(err)
	}
	if title != "" {
		a.Title = title
	}
	return a
}

func open(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "sub", "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSaveAndGetRoundTrip(t *testing.T) {
	st := open(t)
	a := fixture(t, "https://www.example.com/2026/03/14/city-council-transit-plan", "")
	if _, err := st.SaveArticle(a); err != nil {
		t.Fatal(err)
	}
	r, err := st.GetArticle(a.URL)
	if err != nil {
		t.Fatal(err)
	}
	if r.Site != "example.com" || r.Title != a.Title || len(r.Authors) != 1 || r.WordCount == 0 {
		t.Errorf("record = %+v", r)
	}
	if r.PublishDate == nil || !r.PublishDate.Equal(a.PublishDate) {
		t.Errorf("publish date = %v, want %v", r.PublishDate, a.PublishDate)
	}
	if len(r.Entities) == 0 || len(r.KeywordScores) == 0 {
		t.Error("JSON-serialised fields did not round-trip")
	}
	back := r.Newspaper()
	for _, f := range newspaper.JSONFields {
		got, want := back.Field(f), a.Field(f)
		if f == "url" || f == "read_more_link" || f == "article_html" { // the HTML is not kept
			continue
		}
		if !equalJSON(t, got, want) {
			t.Errorf("%s: got %v, want %v", f, got, want)
		}
	}
	// Lookup by canonical URL works too.
	if _, err := st.GetArticle(a.CanonicalURL); err != nil {
		t.Errorf("by canonical: %v", err)
	}
	if _, err := st.GetArticle("https://nowhere.example/"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing article: err = %v", err)
	}
}

func TestUpsertConcurrentListAndDelete(t *testing.T) {
	st := open(t)
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := fixture(t, "https://example.com/2026/03/14/story-"+string(rune('a'+i%10)), "")
			if _, err := st.SaveArticle(a); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	// Ten distinct URLs, each saved twice: updates, not duplicates.
	if n, _ := st.CountArticles(Query{}); n != 10 {
		t.Fatalf("count = %d, want 10", n)
	}

	other := fixture(t, "https://news.example.org/2026/01/02/budget-vote-on-the-bridge", "Budget vote on the bridge")
	other.PublishDate = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	other.Language = "de"
	if err := st.SaveArticles([]*newspaper.Article{other}); err != nil {
		t.Fatal(err)
	}

	cases := map[string]struct {
		q    Query
		want int
	}{
		"all":            {Query{Limit: -1}, 11},
		"limit":          {Query{Limit: 3}, 3},
		"site":           {Query{Site: "www.news.example.org"}, 1},
		"language":       {Query{Language: "de"}, 1},
		"since":          {Query{Since: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}, 10},
		"until":          {Query{Until: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}, 1},
		"search title":   {Query{Search: "bridge"}, 1},
		"search all":     {Query{Search: "transit budget"}, 11}, // keywords; the text is not searched
		"search nothing": {Query{Search: "zeppelin"}, 0},
		"like escaped":   {Query{Search: "100%"}, 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := st.ListArticles(c.q)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != c.want {
				t.Errorf("got %d, want %d", len(got), c.want)
			}
		})
	}

	list, _ := st.ListArticles(Query{Order: "published", Limit: -1})
	if list[len(list)-1].Site != "news.example.org" {
		t.Error("oldest article is not last")
	}
	if _, err := st.ListArticles(Query{Order: "random"}); err == nil {
		t.Error("bad order accepted")
	}

	stats, err := st.Stats()
	if err != nil || stats.Articles != 11 || len(stats.Sites) != 2 || stats.Sites[0].Site != "example.com" {
		t.Errorf("stats = %+v, %v", stats, err)
	}

	if ok, err := st.DeleteArticle(other.URL); !ok || err != nil {
		t.Errorf("delete = %v, %v", ok, err)
	}
	if ok, _ := st.DeleteArticle(other.URL); ok {
		t.Error("deleted twice")
	}
}

func TestSaveSource(t *testing.T) {
	st := open(t)
	src := newspaper.NewSource("https://www.example.co.uk/")
	src.Categories = []string{"https://www.example.co.uk/world"}
	for range 2 {
		if _, err := st.SaveSource(src); err != nil {
			t.Fatal(err)
		}
	}
	list, err := st.ListSources()
	if err != nil || len(list) != 1 || list[0].Brand != "example" || len(list[0].Categories) != 1 {
		t.Errorf("sources = %+v, %v", list, err)
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Error("empty path accepted")
	}
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
}

func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

func TestConcurrentOpenOfNewDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.db")
	const n = 12
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			st, err := Open(path)
			if err == nil {
				err = st.Close()
			}
			errs <- err
		}()
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Errorf("open: %v", err)
		}
	}
}

func TestFlagsAndSites(t *testing.T) {
	st := open(t)
	a := newspaper.NewArticle("https://example.com/2026/01/02/one")
	a.Title, a.Text = "One", "Some text."
	rec, err := st.SaveArticle(a)
	if err != nil {
		t.Fatal(err)
	}
	b := newspaper.NewArticle("https://other.example/2026/01/03/two")
	b.Title = "Two"
	if _, err := st.SaveArticle(b); err != nil {
		t.Fatal(err)
	}
	saved, _ := st.GetArticleByID(rec.ID)

	yes := true
	if err := st.SetFlags(rec.ID, &yes, &yes); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFlags(9999, &yes, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing id: %v", err)
	}
	got, _ := st.GetArticleByID(rec.ID)
	if !got.Read || !got.Starred || !got.UpdatedAt.Equal(saved.UpdatedAt) {
		t.Errorf("flags = %v %v, updated %v -> %v", got.Read, got.Starred, saved.UpdatedAt, got.UpdatedAt)
	}
	// Saving the article again keeps the flags.
	a.Title = "One, updated"
	if _, err := st.SaveArticle(a); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetArticleByID(rec.ID); !got.Read || !got.Starred || got.Title != "One, updated" {
		t.Errorf("after resave: %+v", got)
	}
	if n, _ := st.CountArticles(Query{Unread: true}); n != 1 {
		t.Errorf("unread = %d", n)
	}
	if n, _ := st.CountArticles(Query{Starred: true}); n != 1 {
		t.Errorf("starred = %d", n)
	}

	sites, err := st.Sites()
	if err != nil || len(sites) != 2 {
		t.Fatalf("sites = %+v, %v", sites, err)
	}
	for _, s := range sites {
		want := map[string]int64{"example.com": 0, "other.example": 1}[s.Site]
		if s.Articles != 1 || s.Unread != want || s.Latest.IsZero() {
			t.Errorf("site %+v", s)
		}
	}

	if ok, _ := st.DeleteArticleByID(rec.ID); !ok {
		t.Error("delete by id")
	}
	if ok, _ := st.DeleteArticleByID(rec.ID); ok {
		t.Error("deleted twice")
	}
}

// The database commits without waiting for the disk: WAL with
// synchronous NORMAL (1).
func TestSynchronousNormal(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	var mode int
	if err := st.db.Raw("PRAGMA synchronous").Scan(&mode).Error; err != nil {
		t.Fatal(err)
	}
	if mode != 1 {
		t.Errorf("synchronous = %d, want 1 (NORMAL)", mode)
	}
}

// Two databases keep their texts apart: deleting an article from one
// leaves the other's copy of the same URL readable.
func TestTextsPerDatabase(t *testing.T) {
	dir := t.TempDir()
	open := func(name string) *Store {
		st, err := Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	a, b := open("a.db"), open("b.db")
	if a.TextDir() == b.TextDir() || filepath.Base(a.TextDir()) != "a-articles" {
		t.Fatalf("text dirs %q and %q", a.TextDir(), b.TextDir())
	}
	art := newspaper.NewArticle("https://t.example/one")
	art.Title, art.Text = "One", "The text of one."
	for _, st := range []*Store{a, b} {
		if _, err := st.SaveArticle(art); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.DeleteArticle(art.URL); err != nil {
		t.Fatal(err)
	}
	r, err := b.GetArticle(art.URL)
	if err != nil || r.Text != "The text of one." {
		t.Fatalf("b lost its text: %v %+v", err, r)
	}
}
