// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
)

func TestMatchKeyAndForms(t *testing.T) {
	for _, c := range []struct{ name, typ, want string }{
		{"President Joe Biden", "PERSON", "joe biden"},
		{"Emmanuel Macrón", "PERSON", "emmanuel macron"},
		{"Dr.", "PERSON", "dr"},
		{"President Bank", "ORG", "president bank"},
	} {
		if got := MatchKey(c.name, c.typ); got != c.want {
			t.Errorf("MatchKey(%q, %s) = %q, want %q", c.name, c.typ, got, c.want)
		}
	}
	for _, c := range []struct{ in, typ, name, ntyp string }{
		{"U.S.", "LOCATION", "United States", "LOCATION"},
		{"USA", "ORG", "United States", "LOCATION"},
		{"UK", "LOCATION", "United Kingdom", "LOCATION"},
		{"White House", "LOCATION", "White House", "ORG"},
		{"Kremlin", "LOCATION", "Kremlin", "ORG"},
		{"AI", "ORG", "", ""},
		{"COVID-19", "MISC", "", ""},
	} {
		n, ty, ok := canonicalEntity(c.in, c.typ)
		if n != c.name || ty != c.ntyp || ok != (c.name != "") {
			t.Errorf("canonicalEntity(%q, %s) = %q %s %v", c.in, c.typ, n, ty, ok)
		}
	}
	if got := fmt.Sprint(derivedForms("joe biden", "PERSON")); got != "[biden j biden]" {
		t.Errorf("person forms = %s", got)
	}
	if got := fmt.Sprint(derivedForms("world health organization", "ORG")); got != "[who]" {
		t.Errorf("org forms = %s", got)
	}
	if got := fmt.Sprint(derivedForms("acme widgets inc", "ORG")); got != "[awi acme widgets]" {
		t.Errorf("company forms = %s", got)
	}
	for _, c := range []struct {
		short, long, typ string
		want             bool
	}{
		{"biden", "joe biden", "PERSON", true},
		{"j biden", "joe biden", "PERSON", true},
		{"joe", "joe biden", "PERSON", false},
		{"li", "wei li", "PERSON", false}, // too short to stand for a surname
		{"who", "world health organization", "ORG", true},
		{"nato", "north atlantic treaty organization", "ORG", true},
		{"un", "world health organization", "ORG", false},
	} {
		if got := shortFor(c.short, c.long, c.typ); got != c.want {
			t.Errorf("shortFor(%q, %q) = %v", c.short, c.long, got)
		}
	}
}

// resolveCase is one article of the resolution gold set: the entities it
// carries, and the entity (by name) each name must end up as.
type resolveCase struct {
	url     string
	ents    []newspaper.Entity
	authors []string
	pub     string
	want    map[string]string // name as written -> resolved entity's name
}

func person(n string) newspaper.Entity { return newspaper.Entity{Text: n, Type: "PERSON", Count: 1} }
func org(n string) newspaper.Entity    { return newspaper.Entity{Text: n, Type: "ORG", Count: 1} }
func place(n string) newspaper.Entity  { return newspaper.Entity{Text: n, Type: "LOCATION", Count: 1} }
func misc(n string) newspaper.Entity   { return newspaper.Entity{Text: n, Type: "MISC", Count: 1} }

// The resolution gold set: articles saved in order, each name checked
// against the entity it must resolve to. It covers short forms in and
// across articles, two people sharing a surname told apart by context,
// acronyms, titles, accents and the same name as different types.
var resolveGold = []resolveCase{
	{url: "https://a.example/1", ents: []newspaper.Entity{person("Joe Biden"), person("Biden"), org("White House")},
		want: map[string]string{"Joe Biden": "Joe Biden", "Biden": "Joe Biden", "White House": "White House"}},
	{url: "https://a.example/2", ents: []newspaper.Entity{person("President Biden"), org("White House")},
		want: map[string]string{"President Biden": "Joe Biden"}},
	{url: "https://a.example/3", ents: []newspaper.Entity{person("Anna Smith"), org("Arsenal")},
		want: map[string]string{"Anna Smith": "Anna Smith"}},
	{url: "https://a.example/4", ents: []newspaper.Entity{person("John Smith"), org("Senate")},
		want: map[string]string{"John Smith": "John Smith"}},
	{url: "https://a.example/5", ents: []newspaper.Entity{org("Arsenal"), person("Smith")},
		want: map[string]string{"Smith": "Anna Smith"}},
	{url: "https://a.example/6", ents: []newspaper.Entity{org("Senate"), person("Smith")},
		want: map[string]string{"Smith": "John Smith"}},
	{url: "https://a.example/7", ents: []newspaper.Entity{org("World Health Organization"), org("WHO")},
		want: map[string]string{"WHO": "World Health Organization"}},
	{url: "https://a.example/8", ents: []newspaper.Entity{org("WHO"), place("Geneva"), org("World Health Organization")},
		want: map[string]string{"WHO": "World Health Organization"}},
	{url: "https://a.example/9", ents: []newspaper.Entity{person("Emmanuel Macrón")},
		want: map[string]string{"Emmanuel Macrón": "Emmanuel Macrón"}},
	{url: "https://a.example/10", ents: []newspaper.Entity{person("Emmanuel Macron"), place("Paris")},
		want: map[string]string{"Emmanuel Macron": "Emmanuel Macrón"}},
	{url: "https://a.example/11", ents: []newspaper.Entity{place("Washington"), person("George Washington")},
		want: map[string]string{"Washington": "Washington", "George Washington": "George Washington"}},
	{url: "https://a.example/12", authors: []string{"Jane Doe", "Associated Press"}, pub: "Example News",
		ents: []newspaper.Entity{person("Jane Doe")},
		want: map[string]string{"Jane Doe": "Jane Doe", "Associated Press": "Associated Press", "Example News": "Example News"}},
	// A lone surname, typed or not, is the one person it fits; a masthead
	// byline is the publisher, an organisation.
	{url: "https://a.example/13", ents: []newspaper.Entity{person("Donald Trump"), place("Washington")},
		want: map[string]string{"Donald Trump": "Donald Trump"}},
	{url: "https://a.example/14", ents: []newspaper.Entity{misc("Trump"), place("Moscow")},
		want: map[string]string{"Trump": "Donald Trump"}},
	{url: "https://a.example/15", ents: []newspaper.Entity{person("Trump")},
		want: map[string]string{"Trump": "Donald Trump"}},
	{url: "https://a.example/16", authors: []string{"The Straits Times"}, pub: "The Straits Times",
		ents: []newspaper.Entity{person("Straits Times"), place("Singapore")},
		want: map[string]string{"The Straits Times": "Straits Times"}},
}

func TestResolveGold(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	right, total := 0, 0
	for _, c := range resolveGold {
		a := &newspaper.Article{URL: c.url, Title: "t", Text: "x", Authors: c.authors, Publisher: c.pub}
		a.Entities = newspaper.WithBylines(c.ents, c.authors, nil, c.pub)
		rec, err := s.SaveArticle(a)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.ArticleEntities(rec.ID)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, e := range got {
			names[e.Name] = true
		}
		for written, want := range c.want {
			total++
			if names[want] {
				right++
			} else {
				t.Errorf("%s: %q should resolve to %q; article has %v", c.url, written, want, names)
			}
		}
	}
	t.Logf("resolution: %d of %d names resolved right", right, total)

	// One entity per real thing: no stray short-form entities.
	for _, stray := range []string{"Biden", "Smith", "WHO", "Emmanuel Macron", "Trump"} {
		var n int64
		s.db.Model(&Entity{}).Where("name = ?", stray).Count(&n)
		if n != 0 {
			t.Errorf("a separate entity %q was made", stray)
		}
	}
	// Bylines carry their roles.
	var roles []ArticleEntity
	s.db.Joins("JOIN entities e ON e.id = mentions.entity").Where("e.name IN ?", []string{"Jane Doe", "Associated Press", "Example News"}).Find(&roles)
	byRole := map[string]int{}
	for _, r := range roles {
		byRole[r.Role]++
	}
	if byRole["author"] != 2 || byRole["publisher"] != 1 {
		t.Errorf("roles = %v", byRole)
	}
	var ap Entity
	if err := s.db.Where("name = ?", "Associated Press").First(&ap).Error; err != nil || ap.Type != "ORG" {
		t.Errorf("an agency byline is an ORG: %+v, %v", ap, err)
	}
	var st Entity
	if err := s.db.Where("name = ?", "Straits Times").First(&st).Error; err != nil || st.Type != "ORG" {
		t.Errorf("a masthead byline is an ORG: %+v, %v", st, err)
	}
}

// A short name with no context is its own entity at first; once its
// vector shows it is written about like the one full name it stands for,
// the merge pass folds it in. Different Wikidata ids never merge.
func TestReconcileAndMerge(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	save := func(url string, ents ...newspaper.Entity) uint {
		rec, err := s.SaveArticle(&newspaper.Article{URL: url, Title: "t", Text: "x", Entities: ents})
		if err != nil {
			t.Fatal(err)
		}
		return rec.ID
	}
	politics := []float32{1, 0.1, 0}
	sport := []float32{0, 0.1, 1}
	for i := range 3 {
		id := save(fmt.Sprintf("https://b.example/full%d", i), person("Keir Starmer"))
		if err := s.SaveVector(id, "m", politics, now); err != nil {
			t.Fatal(err)
		}
		id = save(fmt.Sprintf("https://b.example/other%d", i), person("Ben Starmer"))
		if err := s.SaveVector(id, "m", sport, now); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		id := save(fmt.Sprintf("https://b.example/short%d", i), person("Starmer"))
		if err := s.SaveVector(id, "m", []float32{0.95, 0.12, 0.05}, now); err != nil {
			t.Fatal(err)
		}
	}
	var short Entity
	if err := s.db.Where("name = ?", "Starmer").First(&short).Error; err != nil {
		t.Fatalf("a context-free short name should start as its own entity: %v", err)
	}
	merged, err := s.ReconcileEntities("m", 100)
	if err != nil {
		t.Fatal(err)
	}
	var keir Entity
	s.db.Where("name = ?", "Keir Starmer").First(&keir)
	if merged[short.ID] != keir.ID {
		t.Fatalf("merges = %v, want %d -> %d", merged, short.ID, keir.ID)
	}
	if keir2, _ := s.ArticleEntities(save("https://b.example/after", person("Starmer"))); len(keir2) != 1 {
		t.Fatalf("after: %+v", keir2)
	}
	var k Entity
	s.db.First(&k, keir.ID)
	if k.Articles != 7 { // 3 full, 3 merged, 1 after
		t.Errorf("Keir Starmer articles = %d, want 7", k.Articles)
	}

	// Entity topics follow the vector.
	vecs, err := s.UntaggedEntities("m", 10)
	if err != nil || len(vecs) == 0 {
		t.Fatalf("untagged: %v %v", vecs, err)
	}
	if err := s.TagEntity(keir.ID, "m", []EntityTopic{{Code: "11000000", Score: 0.8}}); err != nil {
		t.Fatal(err)
	}
	if ts, _ := s.EntityTopics(keir.ID); len(ts) != 1 || ts[0].Rank != 1 {
		t.Errorf("entity topics = %+v", ts)
	}

	// Different Wikidata ids never merge.
	a, b := Entity{Type: "PERSON", Key: "x1", Name: "X1", Meta: map[string]any{"wikidata": "Q1"}}, Entity{Type: "PERSON", Key: "x2", Name: "X2", Meta: map[string]any{"wikidata": "Q2"}}
	s.db.Create(&a)
	s.db.Create(&b)
	if err := s.MergeEntities(a.ID, b.ID); !errors.Is(err, ErrDifferentEntities) {
		t.Errorf("merge across Wikidata ids: %v", err)
	}
}

// A name whose type was only guessed (MISC) is the same entity as the
// name a cue typed, in either order, and takes the decided type.
func TestGuessedTypeJoinsTypedEntity(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	save := func(url string, ents ...newspaper.Entity) {
		if _, err := s.SaveArticle(&newspaper.Article{URL: url, Title: "t", Text: "x", Entities: ents}); err != nil {
			t.Fatal(err)
		}
	}
	save("https://g.example/1", newspaper.Entity{Text: "Vertical Aerospace", Type: "MISC", Count: 1})
	save("https://g.example/2", newspaper.Entity{Text: "Vertical Aerospace", Type: "ORG", Count: 1})
	save("https://g.example/3", newspaper.Entity{Text: "Vertical Aerospace", Type: "MISC", Count: 1})
	save("https://g.example/4", newspaper.Entity{Text: "Hartford Courant", Type: "ORG", Count: 1})
	save("https://g.example/5", newspaper.Entity{Text: "Hartford Courant", Type: "MISC", Count: 1})
	for _, name := range []string{"Vertical Aerospace", "Hartford Courant"} {
		var es []Entity
		if err := s.db.Where("name = ?", name).Find(&es).Error; err != nil {
			t.Fatal(err)
		}
		if len(es) != 1 || es[0].Type != "ORG" {
			t.Errorf("%s: %+v, want one ORG", name, es)
		}
	}
}

// Short names are read in turn: one ranked below many that cannot merge
// is still merged, and the cursor starts again past the end.
func TestReconcileInTurn(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	save := func(url string, ents ...newspaper.Entity) {
		if _, err := s.SaveArticle(&newspaper.Article{URL: url, Title: "t", Text: "x", Entities: ents}); err != nil {
			t.Fatal(err)
		}
	}
	for i, w := range []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo"} { // no full names: never merge
		for j := range 3 {
			save(fmt.Sprintf("https://r.example/%d-%d", i, j), newspaper.Entity{Text: w, Type: "PERSON", Count: 1})
		}
	}
	save("https://r.example/s", newspaper.Entity{Text: "Starmer", Type: "PERSON", Count: 1})
	save("https://r.example/f1", newspaper.Entity{Text: "Keir Starmer", Type: "PERSON", Count: 1})
	save("https://r.example/f2", newspaper.Entity{Text: "Keir Starmer", Type: "PERSON", Count: 1})
	if m, err := s.ReconcileEntities("", 2); err != nil || len(m) != 0 {
		t.Fatalf("best known first: %v %v", m, err)
	}
	var after uint
	total, wrapped := 0, false
	for range 10 {
		m, last, err := s.ReconcileEntitiesAfter("", after, 2)
		if err != nil {
			t.Fatal(err)
		}
		total += len(m)
		if last == 0 {
			wrapped = true
		}
		after = last
	}
	if total != 1 || !wrapped {
		t.Errorf("merged %d, wrapped %v", total, wrapped)
	}
}

// After a pass, only short names that may have changed are looked at
// again: none when nothing new was saved, and a lone surname once its
// full name is first seen.
func TestReconcileSince(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	save := func(url string, ents ...newspaper.Entity) {
		if _, err := s.SaveArticle(&newspaper.Article{URL: url, Title: "t", Text: "x", Entities: ents}); err != nil {
			t.Fatal(err)
		}
	}
	save("https://r.example/s", newspaper.Entity{Text: "Starmer", Type: "PERSON", Count: 1})
	save("https://r.example/o", newspaper.Entity{Text: "Alpha", Type: "PERSON", Count: 1})
	pass := func(since time.Time) (looked, merged int) {
		var after uint
		for {
			m, last, err := s.ReconcileEntitiesSince("", since, after, 1)
			if err != nil {
				t.Fatal(err)
			}
			merged += len(m)
			looked++
			if last == 0 {
				return looked, merged
			}
			after = last
		}
	}
	if _, m := pass(time.Time{}); m != 0 {
		t.Fatalf("first pass merged %d with no full names", m)
	}
	since := time.Now().Add(time.Second) // past every save so far
	var shorts []Entity
	if err := s.db.Where("entities.last >= ?", UTCTime{since}).Find(&shorts).Error; err != nil || len(shorts) != 0 {
		t.Fatalf("seen since: %v %v", shorts, err)
	}
	if m, _, err := s.ReconcileEntitiesSince("", since, 0, 10); err != nil || len(m) != 0 {
		t.Fatalf("nothing new: %v %v", m, err)
	}
	time.Sleep(1100 * time.Millisecond)
	save("https://r.example/f1", newspaper.Entity{Text: "Keir Starmer", Type: "PERSON", Count: 1})
	save("https://r.example/f2", newspaper.Entity{Text: "Keir Starmer", Type: "PERSON", Count: 1})
	if _, m := pass(since); m != 1 {
		t.Errorf("merged %d after the full name was first seen, want 1", m)
	}
}
