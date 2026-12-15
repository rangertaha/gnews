// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/testsite"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

// seed saves three articles from two sites.
func seed(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	day := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	for i, a := range []struct{ url, title, text, summary string }{
		{"https://a.example/2026/12/14/heat-pumps", "Heat pumps outsell gas boilers",
			"Heat pumps outsold gas boilers for the first time.\n\nInstallers expect the trend to continue.",
			"Heat pumps outsold boilers."},
		{"https://a.example/2026/12/13/harbor", "Harbor cleanup wins grant", "The harbor commission won a grant.", "A grant for the harbor."},
		{"https://b.example/2026/12/12/transit", "Council approves transit plan", "The council approved the plan.", ""},
	} {
		art := newspaper.NewArticle(a.url)
		art.Title, art.Text, art.Summary = a.title, a.text, a.summary
		d := day.AddDate(0, 0, -i)
		art.PublishDate = d
		art.Keywords = []string{"energy", "homes"}
		art.Entities = []newspaper.Entity{{Text: "Ofgem", Type: "ORG", Count: 2}}
		if _, err := st.SaveArticle(art); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// harness drives a Model without a terminal: it runs the commands an update
// returns and feeds the reader's own messages back.
type harness struct {
	t      *testing.T
	m      *Model
	quit   bool
	opened []string
}

func newHarness(t *testing.T, b Backend) *harness {
	t.Helper()
	h := &harness{t: t, m: New(context.Background(), b)}
	h.m.OpenURL = func(u string) error { h.opened = append(h.opened, u); return nil }
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	h.run(h.m.Init())
	return h
}

func (h *harness) send(msg tea.Msg) {
	h.t.Helper()
	_, cmd := h.m.Update(msg)
	h.run(cmd)
}

func (h *harness) run(cmd tea.Cmd) {
	h.t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			h.run(c)
		}
	case tea.QuitMsg:
		h.quit = true
	case listMsg, sitesMsg, articleMsg, flagsMsg, deletedMsg, fetchedMsg, collectedMsg, statusMsg:
		h.send(msg)
	}
}

// keys presses each key: a name such as "enter", or a run of characters.
func (h *harness) keys(keys ...string) {
	h.t.Helper()
	special := map[string]tea.KeyPressMsg{
		"enter":  {Code: tea.KeyEnter},
		"esc":    {Code: tea.KeyEscape},
		"tab":    {Code: tea.KeyTab},
		"ctrl+c": {Code: 'c', Mod: tea.ModCtrl},
	}
	for _, k := range keys {
		if msg, ok := special[k]; ok {
			h.send(msg)
			continue
		}
		for _, r := range k {
			h.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
}

func (h *harness) screen() string { return ansi.Strip(h.m.View().Content) }

func (h *harness) see(want ...string) {
	h.t.Helper()
	s := h.screen()
	for _, w := range want {
		if !strings.Contains(s, w) {
			h.t.Fatalf("screen lacks %q:\n%s", w, s)
		}
	}
}

func (h *harness) notSee(want string) {
	h.t.Helper()
	if s := h.screen(); strings.Contains(s, want) {
		h.t.Fatalf("screen shows %q:\n%s", want, s)
	}
}

func get(t *testing.T, st *store.Store, rawURL string) *store.Article {
	t.Helper()
	a, err := st.GetArticle(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestListAndReader(t *testing.T) {
	st := seed(t)
	h := newHarness(t, NewLocal(st, "news.db", nil))
	h.see("3 articles", "Heat pumps outsell gas boilers", "Harbor cleanup wins grant", "b.example", "1 Articles", "news.db")

	// Read the second article: the reader shows text and the side panel, and
	// the article is marked read.
	h.keys("j", "enter")
	h.see("Harbor cleanup wins grant", "The harbor commission won a grant.", "Keywords", "energy, homes", "Ofgem")
	if !get(t, st, "https://a.example/2026/12/13/harbor").Read {
		t.Error("opening did not mark it read")
	}
	h.keys("i")
	h.notSee("Keywords")
	h.keys("i", "n")
	h.see("Council approves transit plan")
	h.keys("p", "s")
	if !get(t, st, "https://a.example/2026/12/13/harbor").Starred {
		t.Error("s did not star")
	}
	h.see("★ starred")
	h.keys("z")
	h.see("A grant for the harbor.")
	h.notSee("The harbor commission won")
	h.keys("z", "o")
	if len(h.opened) != 1 || h.opened[0] != "https://a.example/2026/12/13/harbor" {
		t.Errorf("opened %v", h.opened)
	}
	h.keys("esc")
	h.see("3 articles")

	// m marks unread; u lists only unread; * only starred.
	h.keys("m")
	if get(t, st, "https://a.example/2026/12/13/harbor").Read {
		t.Error("m did not mark unread")
	}
	// Heat pumps and transit were read (n opened transit); harbor is unread.
	h.keys("g", "enter", "esc", "u")
	h.see("1 article · unread", "Harbor")
	h.notSee("Heat pumps")
	h.keys("u", "*")
	h.see("1 article · starred", "Harbor")
	h.keys("esc")
	h.see("3 articles")

	// Summary mode in the list.
	h.keys("z")
	h.see("Heat pumps outsold boilers.", "(no summary)")
	h.keys("z", "?")
	h.see("Everywhere", "search Google News")
	h.keys("x")
	h.notSee("Everywhere")

	h.keys("q")
	if !h.quit {
		t.Error("q did not quit")
	}
}

func TestSearchFilterSitesAndDelete(t *testing.T) {
	st := seed(t)
	h := newHarness(t, NewLocal(st, "news.db", nil))

	h.keys("/", "site:a.example harbor", "enter")
	h.see("1 article · site:a.example harbor", "Harbor cleanup")
	h.keys("/")
	h.see("/ site:a.example harbor") // the prompt starts from the current filter
	h.keys("esc", "esc")
	h.see("3 articles")
	h.keys("/", "since:yesterday", "enter")
	h.see("since:yesterday: want YYYY-MM-DD")

	h.keys("2")
	h.see("2 Sites", "a.example", "b.example", "articles", "unread")
	h.keys("j", "enter")
	h.see("1 article · site:b.example", "Council approves")

	// d asks first; d again deletes.
	h.keys("d")
	h.see("Press d again to delete")
	h.keys("j", "d", "d")
	if _, err := st.GetArticle("https://b.example/2026/12/12/transit"); err == nil {
		t.Fatal("not deleted")
	}
	h.see("Deleted", "No articles match")

	h.keys("ctrl+c")
	if !h.quit {
		t.Error("ctrl+c did not quit")
	}
}

func TestAddByURL(t *testing.T) {
	st := seed(t)
	site := testsite.New(t, "../../testdata")
	h := newHarness(t, NewLocal(st, "news.db", nil))
	h.keys("a", site.URL+testsite.TransitPath, "enter")
	h.see("City Council Approves New Transit Plan", "Saved City Council")
	if n, _ := st.CountArticles(store.Query{}); n != 4 {
		t.Errorf("%d articles, want 4", n)
	}
	h.keys("a", "not a url", "enter")
	h.see("Fetching: invalid request")
}

func TestEmptyDatabase(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	h := newHarness(t, NewLocal(st, "news.db", nil))
	h.see("No articles yet. Press a to add one by URL")
	h.keys("j", "enter", "s", "d", "d", "2")
	h.see("No sites yet.")
}

func TestRemoteBackend(t *testing.T) {
	st := seed(t)
	site := testsite.New(t, "../../testdata")
	cfg, err := service.Parse("jobs: [{name: x, site: 'https://x.example', schedule: '@yearly'}]\napi_token: tok\npoliteness: {delay: 1ms}\n")
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(cfg, st, nil, nil)
	defer func() { _ = svc.Stop(context.Background()) }()
	api := httptest.NewServer(svc.Handler(nil))
	defer api.Close()

	if _, err := NewRemote("localhost:8080", ""); err == nil {
		t.Error("want an error for a URL without a scheme")
	}
	bad, _ := NewRemote(api.URL, "wrong")
	if _, _, err := bad.List(context.Background(), Filter{}); err == nil || !strings.Contains(err.Error(), "401") && !strings.Contains(err.Error(), "token") {
		t.Errorf("bad token: %v", err)
	}

	r, err := NewRemote(api.URL+"/", "tok")
	if err != nil {
		t.Fatal(err)
	}
	r.poll = 10 * time.Millisecond
	h := newHarness(t, r)
	h.see("3 articles", "Heat pumps", api.URL)
	h.keys("enter")
	h.see("Heat pumps outsold gas boilers for the first time.", "Installers expect")
	if !get(t, st, "https://a.example/2026/12/14/heat-pumps").Read {
		t.Error("not marked read over the API")
	}
	h.keys("s", "esc", "2")
	h.see("a.example", "b.example")
	h.keys("1", "u")
	h.see("2 articles · unread")
	h.keys("u", "d", "d")
	h.see("2 articles")

	h.keys("a", site.URL+testsite.TransitPath, "enter")
	h.see("City Council Approves New Transit Plan")

	ctx := context.Background()
	run, err := r.Collect(ctx, service.CollectRequest{Site: site.URL, OnlyHomepage: true, NLP: new(bool)})
	if err != nil || run.FinishedAt == nil || run.Found == 0 {
		t.Errorf("collect: %+v, %v", run, err)
	}
	if _, err := r.Collect(ctx, service.CollectRequest{}); err == nil {
		t.Error("want an error for an empty collect request")
	}
	if _, err := r.Get(ctx, 9999); err == nil {
		t.Error("want an error for a missing article")
	}
}
