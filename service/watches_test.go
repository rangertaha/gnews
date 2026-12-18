// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"testing"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

func TestClientWatches(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  []\nwatches: [{name: harbor, keywords: [harbor]}]"))

	// Added from a client: an IPTC topic by label and a typed entity.
	w, err := s.AddWatch(Watch{Name: "votes", Topics: []string{"election"}, Entities: []string{"ORG:Electoral Commission"}})
	if err != nil {
		t.Fatal(err)
	}
	if w.Origin != "client" || len(w.Topics) != 1 || w.Topics[0] == "election" {
		t.Errorf("added = %+v (want the topic's code)", w)
	}
	if _, err := s.AddWatch(Watch{Name: "votes", Keywords: []string{"x"}}); !errors.Is(err, ErrWatchExists) {
		t.Errorf("duplicate add: %v", err)
	}
	if _, err := s.AddWatch(Watch{Name: "bad", Topics: []string{"no such topic"}}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("unknown topic: %v", err)
	}
	if _, err := s.UpdateWatch(Watch{Name: "harbor", Keywords: []string{"port"}}); !errors.Is(err, ErrWatchFromConfig) {
		t.Errorf("update of a config watch: %v", err)
	}
	if err := s.DeleteWatch("harbor"); !errors.Is(err, ErrWatchFromConfig) {
		t.Errorf("delete of a config watch: %v", err)
	}
	if got := len(s.watchList()); got != 2 {
		t.Fatalf("%d watches in force, want 2", got)
	}

	match := func(a *newspaper.Article) bool {
		_, ok := s.watch("votes").match(a)
		return ok
	}
	// A narrower topic's label in the title matches the topic.
	if !match(&newspaper.Article{URL: "https://a.example/1", Title: "Turnout rises in the local election"}) {
		t.Error("topic label not matched")
	}
	// The entity matches by the article's entities, of the right type only.
	ent := &newspaper.Article{URL: "https://a.example/2", Title: "Rules change",
		Entities: []newspaper.Entity{{Text: "Electoral Commission", Type: "ORG"}}}
	if !match(ent) {
		t.Error("entity not matched")
	}
	ent.Entities[0].Type = "PERSON"
	ent.Title = "Rules change"
	if match(ent) {
		t.Error("an entity of another type matched")
	}
	// Links whose titles name the watch's terms are fetched first.
	if !s.watchListed("Polls open in presidential election") {
		t.Error("listed title not ranked")
	}

	// Updated: the new terms take effect at once, and survive a restart.
	if _, err := s.UpdateWatch(Watch{Name: "votes", Keywords: []string{"turnout"}}); err != nil {
		t.Fatal(err)
	}
	if !s.watchListed("Record turnout") || s.watchListed("Polls open in presidential election") {
		t.Error("update not in force")
	}
	s2 := New(s.conf(), st, nil, nil)
	if s2.watch("votes") == nil || s2.watch("harbor") == nil {
		t.Error("watches not reloaded from the database")
	}
	if err := s.DeleteWatch("votes"); err != nil {
		t.Fatal(err)
	}
	if s.watch("votes") != nil {
		t.Error("deleted watch still in force")
	}
	if err := s.DeleteWatch("votes"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}
