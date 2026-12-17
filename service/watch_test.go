// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rangertaha/newspaper"
	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/store"
)

func TestWatchMatching(t *testing.T) {
	cfg, err := Parse(`
watches:
  - {name: transit, keywords: [transit plan, "bus lanes"]}
  - {name: grants, regex: '(?i)federal\s+grants?', in: [title]}
  - {name: local, keywords: [council], sites: [herald.example]}
`)
	if err != nil {
		t.Fatal(err)
	}
	a := &newspaper.Article{URL: "https://www.herald.example/news/1", Title: "Harbor Cleanup Wins Federal Grant",
		Text: "The city council said on Tuesday that its Transit-Plan for the harbour would add new bus  lanes by spring."}
	got := map[string]string{}
	for i := range cfg.Watches {
		if snip, ok := cfg.Watches[i].match(a); ok {
			got[cfg.Watches[i].Name] = snip
		}
	}
	if len(got) != 3 || !strings.Contains(got["transit"], "Transit-Plan") || got["grants"] != "Harbor Cleanup Wins Federal Grant" {
		t.Errorf("matches = %q", got)
	}
	a.URL = "https://daily.example/news/1"
	if _, ok := cfg.Watches[2].match(a); ok {
		t.Error("a watch limited to herald.example matched another site")
	}
	for _, text := range []string{"transitplan", "the transit planner", "rebus lanes"} {
		if _, ok := cfg.Watches[0].match(&newspaper.Article{Text: text}); ok {
			t.Errorf("%q matched: keywords are whole words", text)
		}
	}
	for url, want := range map[string]bool{
		"https://x.example/2026/03/14/city-council-transit-plan": true,
		"https://x.example/news/new-bus_lanes.html":              true,
		"https://x.example/transitplanning":                      false,
		"https://transit-plan.example/":                          false, // the host is not the link's words
	} {
		if got := cfg.Watches[0].matchURL(url); got != want {
			t.Errorf("matchURL(%s) = %v", url, got)
		}
	}
	if s := snippet(strings.Repeat("word ", 100)+"MATCH"+strings.Repeat(" word", 100), 500, 505); !strings.HasPrefix(s, "…") ||
		!strings.HasSuffix(s, "…") || !strings.Contains(s, "MATCH") || len(s) > 200 {
		t.Errorf("snippet = %q", s)
	}

	for name, text := range map[string]string{
		"nothing to match": "watches: [{name: a}]",
		"bad regex":        "watches: [{name: a, regex: '(unclosed'}]",
		"bad field":        "watches: [{name: a, keywords: [x], in: [byline]}]",
		"duplicate":        "watches: [{name: a, keywords: [x]}, {name: a, keywords: [y]}]",
		"bad name":         "watches: [{name: 'a b', keywords: [x]}]",
		"empty keyword":    "watches: [{name: a, keywords: ['  ']}]",
		"bad site":         "watches: [{name: a, keywords: [x], sites: [nodot]}]",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestWatchesInCrawls(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly', only_homepage: true, limit: 1}", site.URL)+`
watches:
  - {name: harbor, keywords: [harbor cleanup]}
  - {name: quiet, keywords: [federal grant], notify: false}
notify: {enabled: true, desktop: false, max_per_hour: 1}
`)
	s, st := newTestService(t, cfg)
	var mu sync.Mutex
	var notes []Notification
	s.notifyHook = func(n Notification) { mu.Lock(); notes = append(notes, n); mu.Unlock() }

	// The limit is 1: the link whose words match a watch is taken first,
	// though the transit story comes first on the page.
	rec := s.run(context.Background(), cfg.Jobs[0], "test")
	if rec.Saved != 1 || rec.Error != "" {
		t.Fatalf("run = %+v", rec)
	}
	if arts, _ := st.ListArticles(store.Query{}); len(arts) != 1 || !strings.Contains(arts[0].Title, "Harbor") {
		t.Fatalf("saved %+v, want the harbor story", arts)
	}
	stats, _ := st.WatchStats()
	if stats["harbor"].Matches != 1 || stats["quiet"].Matches != 1 {
		t.Errorf("stats = %+v", stats)
	}
	mu.Lock()
	if len(notes) != 1 || notes[0].Watch != "harbor" || !strings.Contains(notes[0].Body, "Harbor Cleanup") || notes[0].Count != 1 {
		t.Errorf("notifications = %+v", notes)
	}
	mu.Unlock()
	if arts, _ := st.ListArticles(store.Query{Watch: "harbor"}); len(arts) != 1 {
		t.Errorf("harbor articles = %d", len(arts))
	}

	// Through the API.
	c := rpcClient(t, s)
	ws, err := c.ListWatches(context.Background(), &pb.ListWatchesRequest{})
	if err != nil || len(ws.GetWatches()) != 2 || ws.GetWatches()[0].GetMatches() != 1 || ws.GetWatches()[0].GetLastMatchTime() == nil ||
		ws.GetWatches()[1].GetNotify() || ws.GetWatches()[0].GetKeywords()[0] != "harbor cleanup" {
		t.Errorf("watches = %v %v", ws, err)
	}
	list, err := c.ListArticles(context.Background(), &pb.ListArticlesRequest{Watch: "quiet"})
	if err != nil || len(list.GetArticles()) != 1 || strings.Join(list.GetArticles()[0].GetWatches(), ",") != "harbor,quiet" {
		t.Errorf("articles for quiet = %v %v", list, err)
	}
	if list, _ := c.ListArticles(context.Background(), &pb.ListArticlesRequest{Watch: "nope"}); len(list.GetArticles()) != 0 {
		t.Errorf("unknown watch = %v", list)
	}

	// Saving it again matches nothing new; the hour's one notification is
	// spent, so another match is recorded but not notified.
	if _, err := s.Fetch(context.Background(), site.URL+flakyPath, false); err != nil {
		t.Fatal(err)
	}
	if stats, _ := st.WatchStats(); stats["harbor"].Matches != 1 {
		t.Errorf("matched twice: %+v", stats)
	}
	s.noteMu.Lock()
	s.notes = append(s.notes, store.WatchMatch{Watch: "harbor", Title: "Another", Site: "x.example"})
	s.noteMu.Unlock()
	s.flushNotes()
	mu.Lock()
	if len(notes) != 1 {
		t.Errorf("over the hourly cap: %+v", notes)
	}
	mu.Unlock()
	s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	s.noteMu.Lock()
	s.notes = append(s.notes, store.WatchMatch{Watch: "harbor", Title: "A", Site: "x.example"}, store.WatchMatch{Watch: "harbor", Title: "B", Site: "y.example"})
	s.noteMu.Unlock()
	s.flushNotes()
	mu.Lock()
	if len(notes) != 2 || notes[1].Count != 2 || !strings.Contains(notes[1].Title, "2 new stories") || !strings.Contains(notes[1].Body, "• B (y.example)") {
		t.Errorf("batched = %+v", notes)
	}
	mu.Unlock()
}

func TestWatchesCreditSources(t *testing.T) {
	site := newFakeSite(t)
	s, st := newTestService(t, testConfig(t, "  []\nsources: {activate_after: 3}\nwatches: [{name: harbor, keywords: [harbor]}]\nnotify: {desktop: false}"))
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	// One article sent: a candidate, below activate_after.
	out, err := s.AddArticles("q", []ArticleLink{{URL: site.URL + flakyPath}}, ptrBool(false))
	if err != nil || out.Sources[0].Status != store.SourceCandidate {
		t.Fatalf("add = %+v %v", out, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		src, _ := st.GetNewsSource(out.Sources[0].Domain)
		if src.Matches == 1 {
			// The match made it active, and it will be crawled first, with a
			// larger limit.
			if src.Status != store.SourceActive || src.LastMatch == nil {
				t.Errorf("source = %+v", src)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no match credited: %+v", src)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func ptrBool(b bool) *bool { return &b }

func TestLinkModelTrainsAndPersists(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly', only_homepage: true}", site.URL)+`
watches: [{name: harbor, keywords: [harbor cleanup]}]
notify: {desktop: false}
`)
	s, st := newTestService(t, cfg)
	shipped := learn.ShippedLinkModel().Examples() // a new service starts from the shipped model
	if s.links.Examples() != shipped || s.general.Examples() != shipped {
		t.Fatalf("new models have %d and %d examples, want the shipped %d", s.links.Examples(), s.general.Examples(), shipped)
	}
	s.run(context.Background(), cfg.Jobs[0], "test")
	n := s.links.Examples()
	if n == shipped || s.general.Examples() != n {
		t.Fatalf("the run taught the models %d and %d examples", n-shipped, s.general.Examples()-shipped)
	}
	for _, name := range []string{linkModelName, generalModelName} {
		if data, err := st.LoadModel(name); err != nil || data == nil {
			t.Fatalf("model %s not saved: %v", name, err)
		}
	}
	// A new service on the same database starts from what was learned.
	s2 := New(cfg, st, nil, nil)
	if s2.links.Examples() != n {
		t.Errorf("reloaded %d examples, want %d", s2.links.Examples(), n)
	}
}

func TestKeepsTrainingPages(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly', only_homepage: true}\ntraining: {sample: 1, keep: 10}", site.URL))
	s, st := newTestService(t, cfg)
	s.run(context.Background(), cfg.Jobs[0], "test")
	_, unlabeled, err := st.TrainingCounts()
	if err != nil || unlabeled == 0 {
		t.Errorf("kept %d pages: %v", unlabeled, err)
	}
}

// A link listed under a title with a watch's terms is fetched before one
// without, though neither URL holds them.
func TestRankUsesListedTitles(t *testing.T) {
	cfg := testConfig(t, "")
	cfg.Watches = []Watch{{Name: "transit", Keywords: []string{"bus lanes"}}}
	if err := cfg.Watches[0].compile(); err != nil {
		t.Fatal(err)
	}
	s, _ := newTestService(t, cfg)
	now := time.Now()
	plain := &newspaper.Article{URL: "https://x.example/news/a1", Listed: now, ListedTitle: "Harbor gets a new ferry"}
	match := &newspaper.Article{URL: "https://x.example/news/a2", Listed: now, ListedTitle: "City adds Bus Lanes downtown"}
	got := s.rank([]*newspaper.Article{plain, match}, 2)
	if got[0] != match {
		t.Errorf("ranked %s first", got[0].URL)
	}
	if !s.watchListed("New bus lanes") || s.watchListed("") || s.watchListed("rebus lanes") {
		t.Error("watchListed matched wrongly")
	}
}

func TestNotificationsOff(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly', only_homepage: true}", site.URL)+`
watches: [{name: harbor, keywords: [harbor cleanup]}]
notify: {enabled: false}
`)
	s, st := newTestService(t, cfg)
	var mu sync.Mutex
	sent := 0
	s.notifyHook = func(Notification) { mu.Lock(); sent++; mu.Unlock() }
	s.run(context.Background(), cfg.Jobs[0], "test")
	if stats, _ := st.WatchStats(); stats["harbor"].Matches == 0 {
		t.Error("match not recorded")
	}
	s.flushNotes()
	mu.Lock()
	defer mu.Unlock()
	if sent != 0 {
		t.Errorf("%d notifications sent with notify.enabled false", sent)
	}
}
