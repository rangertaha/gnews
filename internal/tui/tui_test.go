// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/testsite"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// serveStore runs a service on st, on a local socket, and returns its
// address.
func serveStore(t *testing.T, st *store.Store) string {
	t.Helper()
	cfg, err := service.Parse("load: {min_free_memory_mb: -1, max_load_per_core: -1}\ndefaults: {max_age: \"off\"}\njobs: []\npoliteness: {delay: 1ms}\n")
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(cfg, st, nil, nil)
	sock := filepath.Join(t.TempDir(), "newspaper.sock")
	l, err := service.ListenSocket(sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := svc.LocalServer(nil)
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = svc.Stop(ctx)
	})
	return "unix:" + sock
}

// backend serves each store and returns a reader on them, named s1, s2, …,
// reading the first.
func backend(t *testing.T, stores ...*store.Store) *Pool {
	t.Helper()
	var cfg strings.Builder
	cfg.WriteString("servers:\n")
	for i, st := range stores {
		fmt.Fprintf(&cfg, "  - {name: s%d, url: %q}\n", i+1, serveStore(t, st))
	}
	c, err := client.ParseConfig([]byte(cfg.String()))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NEWSPAPER_SERVER", "")
	b := NewPool(client.NewPool(c))
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// seed saves three articles from two sites, newest first: heat pumps,
// harbor, transit.
func seed(t *testing.T) *store.Store {
	t.Helper()
	st := openStore(t)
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
		art.PublishDate = day.AddDate(0, 0, -i)
		art.Keywords = []string{"energy", "homes"}
		art.Entities = []newspaper.Entity{{Text: "Ofgem", Type: "ORG", Count: 2}}
		if _, err := st.SaveArticle(art); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// harness drives a Model without a terminal: it runs the commands an update
// returns, slide animation included, and feeds the reader's messages back.
type harness struct {
	t      *testing.T
	m      *Model
	quit   bool
	opened []string
}

func newHarness(t *testing.T, b Backend, width int) *harness {
	t.Helper()
	h := &harness{t: t, m: New(context.Background(), b)}
	h.m.OpenURL = func(u string) error { h.opened = append(h.opened, u); return nil }
	h.send(tea.WindowSizeMsg{Width: width, Height: 30})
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
	case listMsg, sitesMsg, serversMsg, articleMsg, flagsMsg, deletedMsg, fetchedMsg, collectedMsg, statusMsg, slideMsg:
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
		"space":  {Code: tea.KeySpace, Text: " "},
		"ctrl+c": {Code: 'c', Mod: tea.ModCtrl},
		"ctrl+d": {Code: 'd', Mod: tea.ModCtrl},
		"ctrl+u": {Code: 'u', Mod: tea.ModCtrl},
		"ctrl+e": {Code: 'e', Mod: tea.ModCtrl},
		"ctrl+y": {Code: 'y', Mod: tea.ModCtrl},
		"ctrl+w": {Code: 'w', Mod: tea.ModCtrl},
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

func (h *harness) click(x, y int) {
	h.t.Helper()
	h.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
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

const (
	heatURL    = "https://a.example/2026/12/14/heat-pumps"
	harborURL  = "https://a.example/2026/12/13/harbor"
	transitURL = "https://b.example/2026/12/12/transit"
)

func TestTableAndPane(t *testing.T) {
	st := seed(t)
	h := newHarness(t, backend(t, st), 130)
	h.see("3 articles", "1/3", "Date", "Site", "Title", "Words",
		"Heat pumps outsell gas boilers", "Harbor cleanup wins grant", "b.example", "3 Servers")
	if h.m.paneW != 0 {
		t.Fatal("pane open at start")
	}

	// enter slides the pane in beside the table and marks the article read.
	h.keys("j", "enter")
	if h.m.paneW != h.m.paneTarget() || h.m.paneW >= 130 {
		t.Fatalf("pane width %d, want %d beside the table", h.m.paneW, h.m.paneTarget())
	}
	h.see("Harbor cleanup wins grant", "The harbor commission won a grant.", "Keywords", "energy, homes", "Ofgem", "2/3")
	h.see("Heat pumps outsell") // the table is still there
	if !get(t, st, harborURL).Read {
		t.Error("enter did not mark it read")
	}

	// i hides the info; s stars from the pane.
	h.keys("i")
	h.notSee("Keywords")
	h.keys("i", "s")
	h.see("★ starred")
	if !get(t, st, harborURL).Starred {
		t.Error("s did not star")
	}

	// With the table focused, moving previews without marking read.
	h.keys("tab", "j")
	h.see("The council approved the plan.", "3/3")
	if get(t, st, transitURL).Read {
		t.Error("preview marked the article read")
	}
	// n in the pane reads the next one and marks it read.
	h.keys("k", "k", "tab", "n")
	h.see("The harbor commission won a grant.")
	h.keys("n")
	if !get(t, st, transitURL).Read {
		t.Error("n did not mark it read")
	}

	h.keys("z")
	h.notSee("The council approved")
	h.see("No summary for this article")
	h.keys("z", "o")
	if len(h.opened) != 1 || h.opened[0] != transitURL {
		t.Errorf("opened %v", h.opened)
	}

	// esc slides it out again.
	h.keys("esc")
	if h.m.paneW != 0 || h.m.pane {
		t.Fatalf("pane width %d after esc", h.m.paneW)
	}
	h.see("Words")

	// m, u and * in the table.
	h.keys("m")
	if get(t, st, transitURL).Read {
		t.Error("m did not mark unread")
	}
	h.keys("u")
	h.see("2 articles · unread", "Heat pumps", "Council approves")
	h.notSee("Harbor")
	h.keys("u", "*")
	h.see("1 article · starred", "Harbor")
	h.keys("esc")
	h.see("3 articles")

	// Summary mode in the table.
	h.keys("z")
	h.see("Heat pumps outsold boilers.", "(no summary)")
	h.keys("z", "?")
	h.see("Everywhere", "command line", "Pane")
	h.keys("x")
	h.notSee("Everywhere")

	h.keys("q")
	if !h.quit {
		t.Error("q did not quit")
	}
}

func TestVimKeys(t *testing.T) {
	st := openStore(t)
	for i := range 30 {
		a := newspaper.NewArticle(fmt.Sprintf("https://v.example/%02d", i))
		a.Title, a.Text = fmt.Sprintf("Story %02d", i), "Text of the story."
		a.PublishDate = time.Date(2026, 11, 1+i, 0, 0, 0, 0, time.UTC)
		if _, err := st.SaveArticle(a); err != nil {
			t.Fatal(err)
		}
	}
	h := newHarness(t, backend(t, st), 120)
	h.see("1/30")
	h.keys("G")
	h.see("30/30")
	h.keys("g", "g")
	h.see("1/30")
	h.keys("g") // pending, shown like Vim's showcmd
	if lines := strings.Split(h.screen(), "\n"); strings.TrimSpace(lines[len(lines)-2]) != "g" {
		t.Errorf("pending key not shown: %q", lines[len(lines)-2])
	}
	h.keys("x") // unknown sequence: nothing happens
	h.see("1/30")
	h.keys("L")
	rows := h.m.tableRows()
	h.see(fmt.Sprintf("%d/30", rows))
	h.keys("M")
	h.see(fmt.Sprintf("%d/30", (rows-1)/2+1))
	h.keys("H")
	h.see("1/30")
	h.keys("ctrl+d")
	h.see(fmt.Sprintf("%d/30", rows/2+1))
	h.keys("ctrl+u", "n", "n", "N")
	h.see("2/30")
	h.keys("ctrl+e", "ctrl+e")
	if h.m.top != 2 || h.m.cursor != 2 {
		t.Errorf("^e: top %d cursor %d", h.m.top, h.m.cursor)
	}
	h.keys("ctrl+y", "ctrl+y")
	if h.m.top != 0 {
		t.Errorf("^y: top %d", h.m.top)
	}

	// Windows: l opens the pane, ^w moves between table and pane.
	h.keys("l")
	h.see("Story 27", "Text of the story.")
	if !h.m.paneFocus {
		t.Error("l did not focus the pane")
	}
	h.keys("ctrl+w", "h")
	if h.m.paneFocus {
		t.Error("^w h did not focus the table")
	}
	h.keys("ctrl+w", "w")
	if !h.m.paneFocus {
		t.Error("^w w did not focus the pane")
	}
	h.keys("n")
	h.see("Story 26")
	h.keys("N")
	h.see("Story 27")
	h.keys("y", "y")
	h.see("Copied https://v.example/27")
	h.keys("h", "esc")

	// Screens.
	h.keys("g", "t")
	h.see("1 sites", "v.example")
	h.keys("g", "t")
	h.see("All servers")
	h.keys("g", "T", "g", "T")
	h.see("Story 29")

	// The command line.
	h.keys(":", "1", "5", "enter")
	h.see("15/30")
	h.keys(":", "set summary", "enter")
	if !h.m.summary {
		t.Error(":set summary")
	}
	h.keys(":", "set nosummary", "enter", ":", "s Story 03", "enter")
	h.see("1 article", "Story 03")
	h.keys(":", "noh", "enter")
	h.see("30 articles")
	h.keys(":", "servers", "enter")
	h.see("All servers")
	h.keys(":", "server s1", "enter")
	h.see("Reading from s1")
	h.keys(":", "frobnicate", "enter")
	h.see("Not a command: frobnicate")
	// A help too long for a narrow screen scrolls.
	h.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.keys("?")
	h.see("Everywhere", "of 4", "j/k ^d/^u scroll")
	h.notSee("Sites and servers")
	h.keys("G")
	h.see("Sites and servers")
	h.keys("q")
	h.notSee("Everywhere")
	h.keys(":", "q", "enter")
	if !h.quit {
		t.Error(":q did not quit")
	}
}

func TestClickOpensAndNarrowPane(t *testing.T) {
	st := seed(t)
	h := newHarness(t, backend(t, st), 80)
	h.click(10, tableRowTop+2) // the third row
	if h.m.paneW != 80 {
		t.Fatalf("pane width %d, want the whole 80 columns", h.m.paneW)
	}
	h.see("The council approved the plan.")
	h.notSee("Heat pumps outsell")
	if !get(t, st, transitURL).Read {
		t.Error("click did not mark read")
	}
	h.send(tea.MouseWheelMsg{X: 40, Y: 10, Button: tea.MouseWheelDown})
	h.keys("q")
	if h.quit || h.m.paneW != 0 {
		t.Fatal("q in the pane should close it, not quit")
	}
	h.click(10, 0) // the header: nothing
	if h.m.pane {
		t.Error("header click opened the pane")
	}
}

func TestInfiniteScroll(t *testing.T) {
	st := openStore(t)
	arts := make([]*newspaper.Article, 250)
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for i := range arts {
		a := newspaper.NewArticle(fmt.Sprintf("https://c.example/story-%03d", i))
		a.Title = fmt.Sprintf("Story %03d", i)
		a.PublishDate = day.Add(-time.Duration(i) * time.Hour)
		arts[i] = a
	}
	if err := st.SaveArticles(arts); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, backend(t, st), 120)
	if len(h.m.items) != pageSize {
		t.Fatalf("loaded %d rows, want %d", len(h.m.items), pageSize)
	}
	h.see("250 articles", "1/250", "Story 000")

	// Paging down past the prefetch point loads the next page early.
	for range 3 {
		h.keys("space")
	}
	if len(h.m.items) != 2*pageSize {
		t.Fatalf("after paging to row %d, %d rows loaded", h.m.cursor+1, len(h.m.items))
	}
	h.keys("G", "G")
	if len(h.m.items) != 250 {
		t.Fatalf("%d rows loaded, want 250", len(h.m.items))
	}
	h.see("250/250", "Story 249")
	h.keys("g", "g")
	h.see("1/250", "Story 000")
	h.send(tea.MouseWheelMsg{X: 10, Y: 10, Button: tea.MouseWheelDown})
	h.see("4/250")
}

func TestSearchFilterSitesAndDelete(t *testing.T) {
	st := seed(t)
	h := newHarness(t, backend(t, st), 120)

	h.keys("/", "site:a.example harbor", "enter")
	h.see("1 article · site:a.example harbor", "Harbor cleanup")
	h.keys("/")
	h.see("/ site:a.example harbor") // the prompt starts from the current filter
	h.keys("esc", "esc")
	h.see("3 articles")
	h.keys("/", "since:yesterday", "enter")
	h.see("since:yesterday: want YYYY-MM-DD")

	h.keys("2")
	h.see("2 sites", "a.example", "b.example", "Articles", "Unread")
	h.keys("j", "enter")
	h.see("1 article · site:b.example", "Council approves")

	// d asks first; d again deletes, and the open pane closes.
	h.keys("enter", "d")
	h.see("Press d again to delete")
	h.keys("j", "d", "d")
	if _, err := st.GetArticle(transitURL); err == nil {
		t.Fatal("not deleted")
	}
	if h.m.pane {
		t.Error("pane still open on a deleted article")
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
	h := newHarness(t, backend(t, st), 120)
	h.keys("a", site.URL+testsite.TransitPath, "enter")
	h.see("City Council Approves New Transit Plan", "Saved City Council")
	if !h.m.pane {
		t.Error("the added article did not open")
	}
	if n, _ := st.CountArticles(store.Query{}); n != 4 {
		t.Errorf("%d articles, want 4", n)
	}
	h.keys("a", "not a url", "enter")
	h.see("Fetching: invalid argument")
}

func TestFind(t *testing.T) {
	site := testsite.New(t, "../../testdata")
	feed := `<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>
<item><title>Transit plan approved</title><link>` + site.URL + testsite.TransitPath + `</link>
<source url="https://www.citypaper.example">City Paper</source></item></channel></rss>`
	rss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(feed))
	}))
	t.Cleanup(rss.Close)
	old := newspaper.GoogleNewsBaseURL
	newspaper.GoogleNewsBaseURL = rss.URL + "/rss"
	t.Cleanup(func() { newspaper.GoogleNewsBaseURL = old })

	st := openStore(t)
	h := newHarness(t, backend(t, st), 120)
	h.keys(":", "find transit", "enter")
	h.see("Find “transit”: 1 found", "1 new sources")
	src, err := st.GetNewsSource("citypaper.example")
	if err != nil || src.Status != store.SourceActive || src.Queries[0] != "google-news: transit" {
		t.Errorf("source = %+v %v", src, err)
	}
}

func TestEmptyDatabase(t *testing.T) {
	h := newHarness(t, backend(t, openStore(t)), 120)
	h.see("No articles yet. Type :e URL to add one")
	h.keys("j", "enter", "s", "d", "d", "space", "G", "2")
	h.see("No sites yet.")
	h.click(10, tableRowTop)
}

func TestServers(t *testing.T) {
	one, two := seed(t), openStore(t)
	for _, a := range []struct{ url, title string }{
		{heatURL, "Heat pumps outsell gas boilers"}, // also on the first server
		{"https://c.example/2026/12/15/rail", "Rail line reopens after repairs"},
	} {
		art := newspaper.NewArticle(a.url)
		art.Title, art.Text = a.title, "Text."
		art.PublishDate = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
		if _, err := two.SaveArticle(art); err != nil {
			t.Fatal(err)
		}
	}
	b := backend(t, one, two)
	site := testsite.New(t, "../../testdata")
	h := newHarness(t, b, 120)
	h.see("3 articles", "Heat pumps", "s1")

	h.keys("3")
	h.see("All servers", "s1", "s2", "up ")
	h.keys("j", "j", "enter")
	h.see("Reading from s2", "2 articles", "Rail line reopens")
	h.keys("3", "g", "g", "enter")
	h.see("Reading from all servers", "4 articles", "Rail line reopens", "Harbor", "all servers (2)")
	if len(b.Skipped()) != 0 {
		t.Errorf("skipped %v", b.Skipped())
	}

	// Reviewing in the combined view reaches both copies.
	h.keys("g", "g", "j", "s")
	for _, st := range []*store.Store{one, two} {
		if !get(t, st, heatURL).Starred {
			t.Error("a copy is not starred")
		}
	}
	h.keys("enter")
	h.see("Heat pumps outsold gas boilers for the first time.")
	if !get(t, one, heatURL).Read || !get(t, two, heatURL).Read {
		t.Error("a copy is not read")
	}
	h.keys("esc", "d", "d")
	h.see("Deleted", "3 articles")
	if n, _ := two.CountArticles(store.Query{}); n != 1 {
		t.Errorf("second server has %d articles", n)
	}

	// New articles go to the current server.
	ctx := context.Background()
	if _, err := b.Fetch(ctx, site.URL+testsite.TransitPath); err != nil {
		t.Fatal(err)
	}
	if n, _ := one.CountArticles(store.Query{}); n != 3 {
		t.Errorf("first server has %d articles", n)
	}
	run, err := b.Collect(ctx, service.CollectRequest{Site: site.URL, OnlyHomepage: true, NLP: new(bool)})
	if err != nil || run.FinishedAt == nil || run.Found == 0 {
		t.Errorf("collect: %+v, %v", run, err)
	}
	if _, err := b.Collect(ctx, service.CollectRequest{}); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("empty collect: %v", err)
	}
	if _, err := b.Get(ctx, 9999); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("missing article: %v", err)
	}
	if err := b.Use("nope"); err == nil {
		t.Error("used an unknown server")
	}
}

func TestPaging(t *testing.T) {
	st := openStore(t)
	for i := range 7 {
		a := newspaper.NewArticle(fmt.Sprintf("https://p.example/%d", i))
		a.Title, a.Text = fmt.Sprintf("Story %d", i), "Text."
		a.PublishDate = time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC)
		if _, err := st.SaveArticle(a); err != nil {
			t.Fatal(err)
		}
	}
	r := backend(t, st)
	ctx := context.Background()

	titles := func(f Filter) []string {
		t.Helper()
		got, total, err := r.List(ctx, f)
		if err != nil || total != 7 {
			t.Fatalf("list %+v: total %d, %v", f, total, err)
		}
		var out []string
		for _, a := range got {
			out = append(out, a.Title)
		}
		return out
	}
	var all []string
	for off := 0; off < 7; off += 3 {
		all = append(all, titles(Filter{Limit: 3, Offset: off})...)
	}
	if strings.Join(all, ",") != "Story 6,Story 5,Story 4,Story 3,Story 2,Story 1,Story 0" {
		t.Errorf("scrolled: %v", all)
	}
	if got := titles(Filter{Limit: 2, Offset: 4}); strings.Join(got, ",") != "Story 2,Story 1" {
		t.Errorf("jump: %v", got)
	}
	if got := titles(Filter{Limit: 2, Offset: 10}); len(got) != 0 {
		t.Errorf("past the end: %v", got)
	}
}
