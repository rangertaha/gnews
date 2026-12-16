// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

type story struct {
	url, canonical, title string
	day                   int // publish day in December 2026
}

// server runs a service over the given stories and returns its URL.
func server(t *testing.T, stories []story) string {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, s := range stories {
		a := newspaper.NewArticle(s.url)
		a.CanonicalURL, a.Title, a.Text = s.canonical, s.title, "Text of "+s.title+"."
		a.PublishDate = time.Date(2026, 12, s.day, 9, 0, 0, 0, time.UTC)
		if _, err := st.SaveArticle(a); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ := service.Parse("load: {min_free_memory_mb: -1, max_load_per_core: -1}\njobs: []\n")
	svc := service.New(cfg, st, nil, nil)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = svc.Server("", nil)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestPool(t *testing.T) {
	home := server(t, []story{
		{"https://a.example/heat?utm_source=x", "https://www.a.example/heat/", "Heat pumps outsell gas boilers in record year", 14},
		{"https://a.example/harbor", "", "Harbor cleanup wins federal grant", 12},
		{"https://wire.example/storm", "", "Storm closes coastal roads across the region", 10},
	})
	work := server(t, []story{
		{"https://a.example/heat", "", "Heat pumps outsell gas boilers in record year", 14},        // same URL
		{"https://b.example/storm-roads", "", "Storm Closes Coastal Roads Across the Region!", 11}, // same headline, a day later
		{"https://b.example/budget", "", "City budget passes after late-night vote", 13},           // only here
		{"https://b.example/old-storm", "", "Storm closes coastal roads across the region", 1},     // same headline, weeks earlier: a different story
	})
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	down := "http://" + l.Addr().String()
	_ = l.Close()

	cfg, err := client.ParseConfig([]byte(fmt.Sprintf("servers:\n  - {name: home, url: %q}\n  - {name: work, url: %q}\n  - {name: down, url: %q}\n", home, work, down)))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NEWSPAPER_SERVER", "")
	p := client.NewPool(cfg)
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if p.Current().Name != "home" {
		t.Errorf("current = %+v", p.Current())
	}
	st := p.Status(ctx)
	if len(st) != 3 || !st[0].Up() || !st[1].Up() || st[2].Up() || !errors.Is(st[2].Err, client.ErrUnavailable) {
		t.Errorf("status: %+v", st)
	}

	// One server at a time.
	if _, err := p.Use("work"); err != nil {
		t.Fatal(err)
	}
	c, _ := p.Client("")
	if pg, err := c.ListArticles(ctx, client.ListOptions{}); err != nil || pg.Total != 4 {
		t.Errorf("work: %+v %v", pg, err)
	}
	if _, err := p.Use("nope"); err == nil {
		t.Error("used an unknown server")
	}
	if s, err := p.Use(home + "/"); err != nil || len(p.Servers()) != 4 || s.URL != home+"/" {
		t.Errorf("use a URL: %+v %v", s, err)
	}

	// All together, newest first, each story once.
	v := p.View(client.ListOptions{PageSize: 2}, "home", "work", "down")
	items, err := v.Items(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, fmt.Sprintf("%s×%d", strings.Fields(it.Title)[0], len(it.Copies)))
	}
	if want := "Heat×2 City×1 Harbor×1 Storm×2 Storm×1"; strings.Join(got, " ") != want {
		t.Errorf("view = %s, want %s", strings.Join(got, " "), want)
	}
	if n, exact := v.Total(); n != 5 || !exact {
		t.Errorf("total = %d %v", n, exact)
	}
	if errs := v.Errors(); len(errs) != 1 || !strings.HasPrefix(errs[0].Error(), "down:") {
		t.Errorf("errors = %v", errs)
	}
	if more, _ := v.Items(ctx, 5, 10); len(more) != 0 {
		t.Errorf("past the end: %v", more)
	}

	// Reviewing acts on every copy.
	heat := items[0]
	yes := true
	if err := p.SetFlags(ctx, heat, &yes, &yes); err != nil {
		t.Fatal(err)
	}
	for _, cp := range heat.Copies {
		c, _ := p.Client(cp.Server)
		if a, err := c.Article(ctx, cp.ID); err != nil || !a.Read || !a.Starred {
			t.Errorf("%s copy not flagged: %v", cp.Server, err)
		}
	}
	if a, err := p.Article(ctx, heat); err != nil || !strings.HasPrefix(a.Text, "Text of Heat") {
		t.Errorf("article: %v", err)
	}
	v2 := p.View(client.ListOptions{StarredOnly: true}, "home", "work")
	if starred, _ := v2.Items(ctx, 0, 10); len(starred) != 1 || len(starred[0].Copies) != 2 {
		t.Errorf("starred view: %+v", starred)
	}
	if err := p.Delete(ctx, heat); err != nil {
		t.Fatal(err)
	}
	v.Remove(0)
	if items, _ := v.Items(ctx, 0, 10); len(items) != 4 || items[0].Title == heat.Title {
		t.Errorf("after delete: %d items", len(items))
	}
	if _, err := p.Article(ctx, heat); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("deleted article: %v", err)
	}

	// Search spans the servers too.
	sv := p.View(client.ListOptions{Search: "storm"}, "home", "work")
	if found, _ := sv.Items(ctx, 0, 10); len(found) != 2 {
		t.Errorf("search: %d items", len(found))
	}
}

func TestDedupeKeys(t *testing.T) {
	for _, pair := range [][2]client.Article{
		{{URL: "https://www.a.example/x/?utm_source=a&id=3#top"}, {URL: "http://a.example/x?id=3"}},
		{{URL: "https://m.a.example/1", CanonicalURL: "https://a.example/story"}, {URL: "https://a.example/story/"}},
		{{URL: "https://a.example/s?fbclid=1"}, {URL: "https://A.example/s"}},
	} {
		if a, b := client.DedupeURL(pair[0]), client.DedupeURL(pair[1]); a != b {
			t.Errorf("%q != %q", a, b)
		}
	}
	if client.DedupeURL(client.Article{URL: "https://a.example/s?id=1"}) == client.DedupeURL(client.Article{URL: "https://a.example/s?id=2"}) {
		t.Error("different ids share a key")
	}
	if client.DedupeTitle("Storm closes roads!") != "" {
		t.Error("short headline has a key")
	}
	if client.DedupeTitle("Storm — closes coastal ROADS") != client.DedupeTitle("storm closes coastal roads") {
		t.Error("headlines differ by case and punctuation")
	}
}
