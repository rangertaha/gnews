// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/testsite"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

// serve starts a service on a local socket and a public address, and
// returns a gRPC client for the socket and a JSON client for the address.
func serve(t *testing.T) (local, public *client.Client, siteURL string) {
	t.Helper()
	site := testsite.New(t, "../testdata")
	cfg, err := service.Parse("load: {min_free_memory_mb: -1, max_load_per_core: -1}\nrun_overdue: false\ndefaults: {max_age: \"off\"}\njobs: [{name: news, site: '" + site.URL + "', schedule: '@yearly', only_homepage: true}]\n" +
		"politeness: {delay: 1ms}\nwatches: [{name: transit, keywords: [transit plan]}]\nnotify: {desktop: false}\ntraining: {sample: 1}\n")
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
	sock := filepath.Join(t.TempDir(), "newspaper.sock")
	l, err := service.ListenSocket(sock)
	if err != nil {
		t.Fatal(err)
	}
	ls := svc.LocalServer(nil)
	go func() { _ = ls.Serve(l) }()
	pub := httptest.NewUnstartedServer(nil)
	pub.Config = svc.Server("", nil)
	pub.Start()
	t.Cleanup(func() {
		pub.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ls.Shutdown(ctx)
		_ = svc.Stop(ctx)
	})
	if local, err = client.New("unix:" + sock); err != nil {
		t.Fatal(err)
	}
	if public, err = client.New(pub.URL + "/"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close(); _ = public.Close() })
	return local, public, site.URL
}

func TestClient(t *testing.T) {
	c, _, site := serve(t)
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
	if err != nil || len(jobs) != 2 || jobs[0].Name != "news" || jobs[0].NextRun == nil || jobs[1].Kind != "sources" {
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

func TestClientJSON(t *testing.T) {
	local, public, site := serve(t)
	ctx := context.Background()
	if public.Target() == local.Target() || !strings.HasPrefix(local.Target(), "unix:/") {
		t.Errorf("targets %s %s", local.Target(), public.Target())
	}
	if err := public.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := public.Fetch(ctx, site+testsite.TransitPath, false)
	if err != nil || a.Title != "City Council Approves New Transit Plan" {
		t.Fatalf("fetch over JSON: %+v %v", a, err)
	}
	// The same article through either door.
	got, err := local.Article(ctx, a.ID)
	if err != nil || got.Text != a.Text {
		t.Errorf("over gRPC: %v", err)
	}
	if _, err := public.Article(ctx, 999); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("missing over JSON: %v", err)
	}
	run, err := public.Collect(ctx, client.CollectRequest{Site: site, OnlyHomepage: true, NoNLP: true})
	if err != nil {
		t.Fatal(err)
	}
	if run, err = public.Wait(ctx, run.ID); err != nil || !run.Done() {
		t.Errorf("watch over JSON: %+v %v", run, err)
	}
	var n int
	for _, err := range public.Articles(ctx, client.ListOptions{PageSize: 1}) {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n < 2 {
		t.Errorf("paged %d over JSON", n)
	}

	// The public address refuses gRPC and protobuf.
	for _, ct := range []string{"application/grpc", "application/proto", "application/connect+proto"} {
		req, _ := http.NewRequest("POST", strings.TrimPrefix(public.Target(), "")+"/newspaper.v1.NewspaperService/ListSites", strings.NewReader(""))
		req.Header.Set("Content-Type", ct)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnsupportedMediaType {
			t.Errorf("public %s = %d", ct, res.StatusCode)
		}
	}
}

func TestNew(t *testing.T) {
	for _, bad := range []string{"localhost:8080", "ftp://x", "http://", "", "unix:relative.sock"} {
		if _, err := client.New(bad); !errors.Is(err, client.ErrInvalidArgument) {
			t.Errorf("New(%q) = %v", bad, err)
		}
	}
	// Nothing listens: Ping says so rather than hanging.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	c, err := client.New("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Ping(ctx); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("ping nobody: %v", err)
	}
	if _, err := c.Sites(ctx); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("call nobody: %v", err)
	}
}

func TestSources(t *testing.T) {
	c, _, site := serve(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Search results sent to the server: the article on the job's site is
	// saved, and the other sites become news sources.
	found := []newspaper.SearchResult{
		{Title: "Transit", URL: site + testsite.TransitPath, Publisher: "Test"},
		{Title: "a", URL: "https://www.daily.example/a", Publisher: "Daily", PublisherURL: "https://www.daily.example/"},
	}
	added, err := c.AddArticles(ctx, client.QueryLabel("google-news", newspaper.SearchQuery{Keyword: "transit", Topic: "WORLD"}),
		client.Links(found), true)
	if err != nil {
		t.Fatal(err)
	}
	if added.NewSources != 1 || added.Activated != 1 || len(added.Sources) != 1 || added.Run == nil {
		t.Fatalf("added = %+v", added)
	}
	if s := added.Sources[0]; s.Domain != "daily.example" || s.Status != client.SourceActive || s.Sent != 1 ||
		s.Queries[0] != "google-news: transit topic:WORLD" || s.URL != "https://www.daily.example/" {
		t.Errorf("source = %+v", s)
	}
	run, err := c.Wait(ctx, added.Run.ID)
	if err != nil || run.Saved != 1 || run.Job != "client" {
		t.Errorf("run = %+v %v", run, err)
	}
	// Training: every fetched page was kept (sample: 1); label one.
	st, err := c.TrainingStatus(ctx)
	if err != nil || st.Unlabeled == 0 || st.BodyModel != "shipped" {
		t.Fatalf("training status = %+v %v", st, err)
	}
	pages, err := c.TrainingPages(ctx, false, 10)
	if err != nil || len(pages) == 0 {
		t.Fatalf("training pages = %v %v", pages, err)
	}
	tp, blocks, err := c.TrainingPage(ctx, pages[0].ID)
	if err != nil || len(blocks) == 0 || tp.Labeled {
		t.Fatalf("training page = %+v %d blocks %v", tp, len(blocks), err)
	}
	var body []int
	for _, b := range blocks {
		if b.Extracted {
			body = append(body, b.Index)
		}
	}
	if len(body) == 0 {
		t.Fatalf("no block extracted: %+v", blocks)
	}
	if lp, err := c.LabelPage(ctx, tp.ID, body, false, "test"); err != nil || !lp.Labeled || lp.LabeledBy != "test" {
		t.Errorf("label = %+v %v", lp, err)
	}
	if _, err := c.LabelPage(ctx, tp.ID, []int{len(blocks) + 5}, false, "test"); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("bad block index: %v", err)
	}
	if _, err := c.LabelPage(ctx, tp.ID, nil, false, "test"); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("no blocks: %v", err)
	}
	if _, blocks, _ := c.TrainingPage(ctx, tp.ID); !blocks[body[0]].Labeled {
		t.Errorf("labelled block not marked: %+v", blocks[body[0]])
	}
	ws, err := c.Watches(ctx)
	if err != nil || len(ws) != 1 || ws[0].Name != "transit" || ws[0].Matches != 1 || ws[0].LastMatch.IsZero() {
		t.Errorf("watches = %+v %v", ws, err)
	}
	page, err := c.ListArticles(ctx, client.ListOptions{Watch: "transit"})
	if err != nil || len(page.Articles) != 1 || len(page.Articles[0].Watches) != 1 {
		t.Errorf("transit articles = %+v %v", page, err)
	}
	if _, err := c.AddArticles(ctx, "", nil, true); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("no articles: %v", err)
	}

	all, err := c.Sources(ctx, "")
	if err != nil || len(all) != 2 { // daily.example and the job's site
		t.Fatalf("sources = %+v %v", all, err)
	}
	if _, err := c.Sources(ctx, "sleeping"); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("bad status: %v", err)
	}
	if s, err := c.SetSourceStatus(ctx, "daily.example", client.SourcePaused); err != nil || s.Status != client.SourcePaused {
		t.Errorf("pause: %+v %v", s, err)
	}
	if paused, _ := c.Sources(ctx, client.SourcePaused); len(paused) != 1 {
		t.Errorf("paused = %+v", paused)
	}
	if s, err := c.AddSource(ctx, "gazette.example", client.SourceOptions{Name: "Gazette", Schedule: "@hourly"}); err != nil ||
		s.Status != client.SourceActive || s.Origin != "manual" || s.Schedule != "@hourly" {
		t.Errorf("add: %+v %v", s, err)
	}
	if jobs, _ := c.Jobs(ctx); len(jobs) != 3 || jobs[2].Name != "source:gazette.example" || jobs[2].Kind != "source" {
		t.Errorf("jobs with a scheduled source: %+v", jobs)
	}
	if s, err := c.SetSourceSchedule(ctx, "gazette.example", ""); err != nil || s.Schedule != "" {
		t.Errorf("shared schedule: %+v %v", s, err)
	}
	if _, err := c.SetSourceSchedule(ctx, "gazette.example", "sometimes"); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("bad schedule: %v", err)
	}
	if err := c.RemoveSource(ctx, "gazette.example"); err != nil {
		t.Error(err)
	}
	if err := c.RemoveSource(ctx, "gazette.example"); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("remove twice: %v", err)
	}
}

func TestSearchSettings(t *testing.T) {
	t.Setenv("TEST_PROVIDER_KEY", "s3cret")
	cfg, err := client.ParseConfig([]byte(`
search:
  provider: gdelt
  providers:
    gdelt: {country: DE, period: 3d, max_results: 70, exclude: [ads.example], options: {api_key: "${TEST_PROVIDER_KEY}"}}
`))
	if err != nil {
		t.Fatal(err)
	}
	provider, q := cfg.SearchQuery("", newspaper.SearchQuery{Keyword: "x", Country: "FR", Exclude: []string{"spam.example"}})
	if provider != "gdelt" || q.Country != "FR" || q.Period != "3d" || q.MaxResults != 70 ||
		len(q.Exclude) != 2 || q.Options["api_key"] != "s3cret" {
		t.Errorf("SearchQuery = %s %+v", provider, q)
	}
	if p, q := cfg.SearchQuery("google-news", newspaper.SearchQuery{Keyword: "x"}); p != "google-news" || q.Period != "" {
		t.Errorf("another provider: %s %+v", p, q)
	}
	if p, _ := (&client.Config{}).SearchQuery("", newspaper.SearchQuery{}); p != newspaper.DefaultSearchProvider {
		t.Errorf("default provider = %s", p)
	}
	for _, bad := range []string{
		"search: {provider: altavista}",
		"search: {providers: {altavista: {}}}",
		"search: {providers: {gdelt: {colour: red}}}",
	} {
		if _, err := client.ParseConfig([]byte(bad)); err == nil {
			t.Errorf("ParseConfig(%q) passed", bad)
		}
	}
}

func TestConfig(t *testing.T) {
	t.Setenv("NEWSPAPER_SERVER", "")
	path := filepath.Join(t.TempDir(), "newspaper", "client.yaml")
	cfg, err := client.LoadConfig(path)
	if err != nil || !cfg.Created() || cfg.Path() != path {
		t.Fatalf("first load: %+v %v", cfg, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file: %v %v", fi, err)
	}
	if s, err := cfg.Server(""); err != nil || s.Name != "local" || s.URL != "local" {
		t.Errorf("default server: %+v %v", s, err)
	}
	again, err := client.LoadConfig(path)
	if err != nil || again.Created() {
		t.Errorf("second load: %+v %v", again, err)
	}

	two := "servers:\n  - {name: home, url: 'http://nas.lan:8080'}\n  - {name: work, url: 'https://news.example'}\n"
	if err := os.WriteFile(path, []byte(two), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = client.LoadConfig(path)
	if err != nil || len(cfg.Servers) != 2 {
		t.Fatalf("two servers: %+v %v", cfg, err)
	}
	for name, want := range map[string]string{
		"":                      "home",
		"work":                  "work",
		"https://news.example/": "work",
		"http://other.lan:8080": "http://other.lan:8080",
	} {
		if s, err := cfg.Server(name); err != nil || s.Name != want {
			t.Errorf("Server(%q) = %+v %v", name, s, err)
		}
	}
	t.Setenv("NEWSPAPER_SERVER", "work")
	if s, _ := cfg.Server(""); s.Name != "work" {
		t.Errorf("NEWSPAPER_SERVER: %+v", s)
	}
	if _, err := cfg.Server("nope"); err == nil || !strings.Contains(err.Error(), "have home, work") {
		t.Errorf("unknown server: %v", err)
	}

	for _, bad := range []string{
		"servers: [{url: 'http://a'}]",
		"servers: [{name: a, url: 'http://a'}, {name: a, url: 'http://b'}]",
		"servers: [{name: a, url: 'a.lan:8080'}]",
		"servers: [{name: a, url: 'unix:x.sock'}]",
		"server: []",
	} {
		if _, err := client.ParseConfig([]byte(bad)); err == nil {
			t.Errorf("ParseConfig(%q) passed", bad)
		}
	}
	if c, err := client.ParseConfig(nil); err != nil || len(c.Servers) != 0 {
		t.Errorf("empty file: %v", err)
	}
	t.Setenv("NEWSPAPER_CLIENT_CONFIG", "/etc/x.yaml")
	if p, _ := client.ConfigPath(); p != "/etc/x.yaml" {
		t.Errorf("ConfigPath = %s", p)
	}
}

func TestLocalSocket(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RUNTIME_DIRECTORY", "")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	want := filepath.Join(dir, "newspaper", "newspaper.sock")
	if got := client.LocalSocket(); got != want && got != "/run/newspaper/newspaper.sock" {
		t.Errorf("no socket yet: %s", got)
	}
	l, err := service.ListenSocket(want)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if got := client.LocalSocket(); got != want {
		t.Errorf("user socket: %s", got)
	}
	if fi, err := os.Stat(want); err != nil || fi.Mode().Perm() != 0o666 {
		t.Errorf("socket mode: %v %v", fi, err)
	}
	if _, err := service.ListenSocket(want); err == nil {
		t.Error("second server on a socket in use")
	}
	c, err := client.New("local")
	if err != nil || c.Target() != "unix:"+want {
		t.Errorf("New(local) = %v %v", c, err)
	}
}

func TestFeeds(t *testing.T) {
	c, public, site := serve(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := c.AddFeed(ctx, site+"/no-such-feed.xml", ""); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("adding a missing feed: %v", err)
	}
	f, err := c.AddFeed(ctx, site+"/feed.xml", "@every 10m")
	if err != nil || f.Status != client.FeedActive || f.Origin != "user" || f.Schedule != "@every 10m" || f.ID == 0 {
		t.Fatalf("AddFeed = %+v, %v", f, err)
	}
	r, err := c.CheckFeeds(ctx)
	if err != nil || r.Checked != 1 || r.New != 2 || r.Saved == 0 {
		t.Fatalf("CheckFeeds = %+v, %v", r, err)
	}
	// Over the public JSON API too.
	list, err := public.Feeds(ctx, "", client.FeedActive)
	if err != nil || len(list) != 1 || list[0].Kind != "rss" || list[0].Title != "Example" || list[0].Checks != 1 ||
		list[0].Items != 2 || list[0].NextCheck.Before(time.Now().Add(5*time.Minute)) {
		t.Fatalf("Feeds = %+v, %v", list, err)
	}
	id := strconv.FormatInt(f.ID, 10)
	if f, err = c.SetFeedSchedule(ctx, id, ""); err != nil || f.Schedule != "" {
		t.Errorf("SetFeedSchedule = %+v, %v", f, err)
	}
	if f, err = c.SetFeedStatus(ctx, id, client.FeedPaused); err != nil || f.Status != client.FeedPaused {
		t.Errorf("pause = %+v, %v", f, err)
	}
	if _, err = c.SetFeedSchedule(ctx, id, "every tuesday"); !errors.Is(err, client.ErrInvalidArgument) {
		t.Errorf("a bad schedule: %v", err)
	}
	if err := c.RemoveFeed(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetFeedStatus(ctx, id, client.FeedActive); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("a removed feed: %v", err)
	}
}
