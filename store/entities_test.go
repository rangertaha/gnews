// SPDX-License-Identifier: MIT

package store

import (
	"path/filepath"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
)

func TestCleanEntity(t *testing.T) {
	for _, c := range []struct{ in, typ, want string }{
		{"But House Democrats", "PERSON", "House Democrats"},
		{"Donald Trump's", "PERSON", "Donald Trump"},
		{"“Reuters”", "ORG", "Reuters"},
		{"NIL", "MISC", ""},
		{"Black", "MISC", ""},
		{"senate", "ORG", ""},
		{"Senate", "ORG", "Senate"},
	} {
		got, ok := CleanEntity(c.in, c.typ)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("CleanEntity(%q, %s) = %q, %v; want %q", c.in, c.typ, got, ok, c.want)
		}
	}
}

func TestEntities(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	ent := func(text, typ string, n int) newspaper.Entity {
		return newspaper.Entity{Text: text, Type: typ, Count: n}
	}
	a, _ := s.SaveArticle(&newspaper.Article{URL: "https://a.com/1", Title: "Thune on the bill", Text: "x",
		Entities: []newspaper.Entity{ent("John Thune", "PERSON", 3), ent("But Senate", "ORG", 1), ent("NIL", "MISC", 1)}})
	b, _ := s.SaveArticle(&newspaper.Article{URL: "https://b.com/2", Title: "Senate vote", Text: "x",
		Entities: []newspaper.Entity{ent("john thune", "PERSON", 1), ent("Senate", "ORG", 2)}})
	_ = b

	// "john thune" is lower-case and dropped; "But Senate" becomes Senate.
	top, err := s.TopEntities("", time.Now().Add(-time.Hour), 10)
	if err != nil || len(top) != 2 || top[0].Name != "Senate" || top[0].Articles != 2 || top[0].Mentions != 3 {
		t.Fatalf("top %+v, %v", top, err)
	}
	got, _ := s.ListArticles(Query{Entity: "senate"})
	if len(got) != 2 {
		t.Errorf("articles mentioning Senate: %d", len(got))
	}
	got, _ = s.ListArticles(Query{Entity: "John Thune", EntityType: "person"})
	if len(got) != 1 || got[0].ID != a.ID {
		t.Errorf("articles mentioning John Thune: %v", got)
	}
	if found, _ := s.FindEntities("thun", 5); len(found) != 1 || found[0].Name != "John Thune" {
		t.Errorf("find thun: %+v", found)
	}
	// Saved again without entities, then deleted: counts follow.
	if _, err := s.SaveArticle(&newspaper.Article{URL: "https://a.com/1", Title: "Thune on the bill", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListArticles(Query{Entity: "john thune"}); len(got) != 0 {
		t.Errorf("after re-save: %d articles", len(got))
	}
	if _, err := s.DeleteArticle("https://b.com/2"); err != nil {
		t.Fatal(err)
	}
	if es, _ := s.FindEntities("senate", 5); len(es) != 1 || es[0].Articles != 0 || es[0].Mentions != 0 {
		t.Errorf("after delete: %+v", es)
	}
}

func TestEntityKeyAndQuery(t *testing.T) {
	for in, want := range map[string]string{
		"U.S.": "us", "US": "us", "Jean-Luc Picard": "jean luc picard", "Jean Luc  Picard": "jean luc picard",
		"  “Reuters”  ": "reuters", "Ångström Labs": "ångström labs", "東京": "東京",
	} {
		if got := EntityKey(in); got != want {
			t.Errorf("EntityKey(%q) = %q, want %q", in, got, want)
		}
	}
	if k, typ := ParseEntityQuery("person:John Thune"); k != "john thune" || typ != "PERSON" {
		t.Errorf("person:John Thune = %q %q", k, typ)
	}
	if k, typ := ParseEntityQuery("Re: Thune"); k != "re thune" || typ != "" {
		t.Errorf("Re: Thune = %q %q", k, typ)
	}
}

func TestEntityAliasesAndTimes(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveArticle(&newspaper.Article{URL: "https://a.com/1", Title: "x", Text: "x",
		Entities: []newspaper.Entity{{Text: "U.S.", Type: "LOCATION", Count: 1}, {Text: "John Thune", Type: "PERSON", Count: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&Entity{}).Where("key = ?", "john thune").
		Update("aliases", `["thune","sen thune"]`).Error; err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"US", "Thune", "PERSON:Sen. Thune"} {
		if got, _ := s.ListArticles(Query{Entity: q}); len(got) != 1 {
			t.Errorf("query %q: %d articles", q, len(got))
		}
	}
	if got, _ := s.ListArticles(Query{Entity: "ORG:Thune"}); len(got) != 0 {
		t.Errorf("ORG:Thune matched a person")
	}
	var raw string
	if err := s.db.Raw("SELECT first FROM entities WHERE key = 'united states'").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(UTCLayout, raw); err != nil || raw[len(raw)-1] != 'Z' {
		t.Errorf("first stored as %q", raw)
	}
}

// Counting since a time works whatever the machine's time zone.
func TestTopEntitiesSinceOutsideUTC(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("EST", -5*3600)
	t.Cleanup(func() { time.Local = old })
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveArticle(&newspaper.Article{URL: "https://a.com/1", Title: "x", Text: "x",
		Entities: []newspaper.Entity{{Text: "John Thune", Type: "PERSON", Count: 1}}}); err != nil {
		t.Fatal(err)
	}
	for _, since := range []time.Time{time.Now().Add(-3 * time.Hour).UTC(), time.Now().Add(-3 * time.Hour)} {
		if got, _ := s.TopEntities("", since, 10); len(got) != 1 {
			t.Errorf("since %v: %d entities", since, len(got))
		}
	}
	if got, _ := s.TopEntities("", time.Now().Add(time.Hour).UTC(), 10); len(got) != 0 {
		t.Errorf("since the future: %d entities", len(got))
	}
}
