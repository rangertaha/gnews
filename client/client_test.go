// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/testsite"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

// serve starts a service with gRPC on a Unix socket and returns a client
// for it.
func serve(t *testing.T) (*client.Client, string) {
	t.Helper()
	site := testsite.New(t, "../testdata")
	cfg, err := service.Parse("jobs: [{name: news, site: '" + site.URL + "', schedule: '@yearly', only_homepage: true}]\n" +
		"politeness: {delay: 1ms}\n")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	base := newspaper.DefaultConfig()
	base.MinBodyWords, base.MinBodySentences = 50, 3 // the test site's stories are short
	svc := service.New(cfg, st, base, nil)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(t.TempDir(), "grpc.sock")
	lis, err := service.ListenGRPC("unix:" + sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := svc.GRPCServer()
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		svc.StopGRPC(ctx, srv)
		_ = svc.Stop(ctx)
	})
	c, err := client.Dial("unix:" + sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, site.URL
}

func TestClient(t *testing.T) {
	c, site := serve(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	a, err := c.Fetch(ctx, site+testsite.TransitPath, false)
	if err != nil || a.ID == 0 || a.Title != "City Council Approves New Transit Plan" || a.Text == "" {
		t.Fatalf("fetch: %+v %v", a, err)
	}
	if _, err := c.Fetch(ctx, "not a url", false); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("fetch bad URL: %v", err)
	}

	run, err := c.Collect(ctx, client.CollectRequest{Site: site, OnlyHomepage: true, NoNLP: true})
	if err != nil || run.ID == 0 {
		t.Fatalf("collect: %+v %v", run, err)
	}
	var seen int
	for r, err := range c.Watch(ctx, run.ID) {
		if err != nil {
			t.Fatal(err)
		}
		seen++
		run = r
	}
	if seen == 0 || !run.Done() || run.Found == 0 {
		t.Errorf("watch: %d updates, last %+v", seen, run)
	}
	if done, err := c.Wait(ctx, run.ID); err != nil || done.Saved != run.Saved {
		t.Errorf("wait on a finished run: %+v %v", done, err)
	}
	if _, err := c.Collect(ctx, client.CollectRequest{}); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("empty collect: %v", err)
	}
	if _, err := c.Collect(ctx, client.CollectRequest{Site: site, GNews: &client.GNewsQuery{Keyword: "x"}}); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("site and gnews: %v", err)
	}
	if _, err := c.Run(ctx, 9999); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("missing run: %v", err)
	}
	if _, err := c.Wait(ctx, 9999); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("wait on a missing run: %v", err)
	}

	// Paging: every article once, over pages of one.
	p, err := c.ListArticles(ctx, client.ListOptions{PageSize: 1})
	if err != nil || p.Total < 2 || len(p.Articles) != 1 || p.NextPageToken == "" || p.Articles[0].Text != "" {
		t.Fatalf("first page: %+v %v", p, err)
	}
	ids := map[uint64]bool{}
	for a, err := range c.Articles(ctx, client.ListOptions{PageSize: 1, Full: true, Order: client.ByTitle}) {
		if err != nil {
			t.Fatal(err)
		}
		if ids[a.ID] || a.Text == "" {
			t.Errorf("article %d repeated or without text", a.ID)
		}
		ids[a.ID] = true
	}
	if int64(len(ids)) != p.Total {
		t.Errorf("iterated %d of %d", len(ids), p.Total)
	}
	for _, err := range c.Articles(ctx, client.ListOptions{PageSize: 501}) {
		if !errors.Is(err, client.ErrInvalidArgument) {
			t.Errorf("bad page size: %v", err)
		}
	}

	yes := true
	if u, err := c.SetFlags(ctx, a.ID, &yes, &yes); err != nil || !u.Read || !u.Starred {
		t.Errorf("set flags: %+v %v", u, err)
	}
	if p, _ := c.ListArticles(ctx, client.ListOptions{StarredOnly: true}); p.Total != 1 {
		t.Errorf("starred = %d", p.Total)
	}
	if got, err := c.Article(ctx, a.ID); err != nil || got.URL != a.URL || !got.Starred {
		t.Errorf("article: %+v %v", got, err)
	}
	sites, err := c.Sites(ctx)
	if err != nil || len(sites) != 1 || sites[0].Articles != p.Total {
		t.Errorf("sites: %+v %v", sites, err)
	}
	if err := c.DeleteArticle(ctx, a.ID); err != nil {
		t.Error(err)
	}
	if _, err := c.Article(ctx, a.ID); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("deleted article: %v", err)
	}

	jobs, err := c.Jobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "news" || jobs[0].NextRun == nil {
		t.Fatalf("jobs: %+v %v", jobs, err)
	}
	if err := c.RunJob(ctx, "nope"); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("unknown job: %v", err)
	}
	if runs, err := c.Runs(ctx, service.CollectJob, 0); err != nil || len(runs) != 1 {
		t.Errorf("runs: %+v %v", runs, err)
	}
	if _, err := c.Failures(ctx, 0); err != nil {
		t.Error(err)
	}
}

func TestDialDefault(t *testing.T) {
	t.Setenv("NEWSPAPER_SERVER", "")
	t.Setenv("RUNTIME_DIRECTORY", "")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if a, _ := client.DefaultAddr(); a != "unix:/run/user/1000/newspaper/grpc.sock" {
		t.Errorf("default = %s", a)
	}
	t.Setenv("NEWSPAPER_SERVER", "localhost:9090")
	c, err := client.Dial("")
	if err != nil || c.Addr() != "localhost:9090" {
		t.Fatalf("dial: %v %v", c, err)
	}
	defer func() { _ = c.Close() }()

	// Nothing listens: Ping says so rather than hanging.
	nobody, err := client.Dial("unix:" + filepath.Join(t.TempDir(), "none.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nobody.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := nobody.Ping(ctx); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("ping nobody: %v", err)
	}
}
