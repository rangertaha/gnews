// SPDX-License-Identifier: MIT

package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestWatchMatches(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	a := &Article{URL: "https://daily.example/heat", Site: "daily.example", Title: "Heat pumps take off", Text: "x"}
	b := &Article{URL: "https://daily.example/rail", Site: "daily.example", Title: "Rail strike", Text: "y"}
	for _, x := range []*Article{a, b} {
		if err := st.db.Create(x).Error; err != nil {
			t.Fatal(err)
		}
	}

	added, _, err := st.RecordMatches(a, 0, []Match{{Watch: "heat", Snippet: "Heat pumps"}, {Watch: "energy", Snippet: "pumps"}}, now)
	if err != nil || len(added) != 2 || added[0].Title != a.Title {
		t.Fatalf("record = %+v %v", added, err)
	}
	if again, _, _ := st.RecordMatches(a, 0, []Match{{Watch: "heat"}}, now.Add(time.Hour)); len(again) != 0 {
		t.Errorf("matched twice: %+v", again)
	}
	if _, _, err := st.RecordMatches(b, 0, []Match{{Watch: "energy"}}, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	stats, err := st.WatchStats()
	if err != nil || stats["energy"].Matches != 2 || stats["heat"].Matches != 1 || !stats["energy"].LastMatch.Equal(now.Add(2*time.Hour)) {
		t.Errorf("stats = %+v %v", stats, err)
	}
	if got, _ := st.ListArticles(Query{Watch: "heat"}); len(got) != 1 || got[0].URL != a.URL {
		t.Errorf("articles for heat = %+v", got)
	}
	if n, _ := st.CountArticles(Query{Watch: "energy"}); n != 2 {
		t.Errorf("energy count = %d", n)
	}
	ws, _ := st.ArticleWatches([]uint{a.ID, b.ID})
	if len(ws[a.ID]) != 2 || ws[a.ID][0] != "energy" || len(ws[b.ID]) != 1 {
		t.Errorf("article watches = %v", ws)
	}

	// Deleting an article forgets its matches.
	if ok, err := st.DeleteArticle(a.URL); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if stats, _ := st.WatchStats(); stats["heat"].Matches != 0 || stats["energy"].Matches != 1 {
		t.Errorf("after delete = %+v", stats)
	}
	if ok, err := st.DeleteArticle(a.URL); ok || err != nil {
		t.Errorf("delete twice: %v %v", ok, err)
	}

	// Credit goes to known sources, and can make a candidate active.
	if src, err := st.CreditSource("nowhere.example", true, now); src != nil || err != nil {
		t.Errorf("unknown source: %+v %v", src, err)
	}
	if _, _, err := st.RecordSightings("q", []Sighting{{Domain: "daily.example", Articles: []string{a.URL}}}, now); err != nil {
		t.Fatal(err)
	}
	src, err := st.CreditSource("daily.example", false, now)
	if err != nil || src.Matches != 1 || src.Status != SourceCandidate {
		t.Errorf("credit = %+v %v", src, err)
	}
	if src, _ = st.CreditSource("daily.example", true, now); src.Matches != 2 || src.Status != SourceActive || !src.LastMatch.Equal(now) {
		t.Errorf("credit and activate = %+v", src)
	}
}
