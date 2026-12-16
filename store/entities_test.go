// SPDX-License-Identifier: MIT

package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rangertaha/newspaper"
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
