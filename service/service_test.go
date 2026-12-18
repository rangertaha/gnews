// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// fakeSite is a news site with one good article, one that fails twice with
// 503 before it works, one that is gone, and one behind bot protection.
type fakeSite struct {
	*httptest.Server
	flakyHits atomic.Int32
	slow      chan struct{} // when set, the good article waits on it
}

const (
	goodPath    = "/2026/03/14/city-council-transit-plan"
	flakyPath   = "/2026/03/15/harbor-cleanup-wins-grant"
	gonePath    = "/2026/03/16/story-that-was-removed"
	blockedPath = "/2026/03/17/story-behind-a-bot-check"
)

func newFakeSite(t *testing.T) *fakeSite {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "article.html"))
	if err != nil {
		t.Fatal(err)
	}
	article := string(b)
	harbor := strings.ReplaceAll(article, "City Council Approves New Transit Plan", "Harbor Cleanup Wins Federal Grant")
	harbor = strings.Replace(harbor, "The city council voted on Tuesday", "The harbor commission announced on Monday", 1)

	fs := &fakeSite{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			fmt.Fprintf(w, `<html><head><title>Fake News</title></head><body>`+
				`<a href="%s">Transit</a> <a href="%s">Harbor</a> <a href="%s">Gone</a></body></html>`,
				goodPath, flakyPath, gonePath)
		case goodPath:
			if fs.slow != nil {
				<-fs.slow
			}
			fmt.Fprint(w, article)
		case flakyPath:
			if fs.flakyHits.Add(1) <= 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, "try later")
				return
			}
			fmt.Fprint(w, harbor)
		case blockedPath:
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `<html><body>Attention Required! | cloudflare</body></html>`)
		default:
			http.NotFound(w, r)
		}
	})
	fs.Server = httptest.NewServer(mux)
	t.Cleanup(fs.Close)
	return fs
}

func testConfig(t *testing.T, jobs string) *Config {
	t.Helper()
	cfg, err := Parse(`
run_overdue: false
politeness: {per_host: 4, delay: 1ms, concurrency: 2, timeout: 5s, adaptive: false}
retry: {attempts: 3, backoff: 1ms, later: 1h, max_attempts: 3}
# The machine running the tests is no measure: the governor and the pacing
# have tests of their own.
load: {min_free_memory_mb: -1, max_load_per_core: -1}
defaults: {nlp: false, max_age: "off"}
jobs:
` + jobs)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func newTestService(t *testing.T, cfg *Config) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// The fixture article is short: lower the full-article thresholds.
	base := newspaper.DefaultConfig()
	base.MinBodyWords, base.MinBodySentences = 50, 3
	if cfg.Notify.Desktop == nil { // never pop up real notifications from tests
		off := false
		cfg.Notify.Desktop = &off
	}
	s := New(cfg, st, base, nil)
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	return s, st
}

func TestParseConfig(t *testing.T) {
	cfg, err := Parse(`
listen: localhost:8080
jobs:
  - name: guardian
    site: https://www.theguardian.com
    schedule: "*/30 * * * *"
    limit: 100
  - name: herald
    site: https://herald.example
    schedule: "@hourly"
    nlp: false
sources: {activate_after: 0, schedule: "@daily"}
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Jobs) != 2 || cfg.Jobs[0].Limit != 100 || cfg.Jobs[1].Limit != 50 {
		t.Errorf("limits: %+v", cfg.Jobs)
	}
	if !*cfg.Jobs[0].NLP || *cfg.Jobs[1].NLP {
		t.Error("nlp defaults")
	}
	if *cfg.Sources.ActivateAfter != 0 || cfg.Sources.Schedule != "@daily" || cfg.Sources.Limit != 20 {
		t.Errorf("sources: %+v", cfg.Sources)
	}
	if cfg.Politeness.PerHost != 2 || cfg.Politeness.Delay.D() != time.Second || cfg.Retry.Attempts != 3 {
		t.Errorf("defaults: %+v %+v", cfg.Politeness, cfg.Retry)
	}

	for name, text := range map[string]string{
		"unknown field": "jobs: [{name: a, site: 'https://a.example', schedule: '@hourly', colour: red}]",
		"gnews job":     "jobs: [{name: a, gnews: {keyword: x}, schedule: '@hourly'}]",
		"reserved name": "jobs: [{name: sources, site: 'https://a.example', schedule: '@hourly'}]",
		"bad sources":   "sources: {schedule: 'now and then'}",
		"negative":      "sources: {activate_after: -1}",
		"neither kind":  "jobs: [{name: a, schedule: '@hourly'}]",
		"bad schedule":  "jobs: [{name: a, site: 'https://a.example', schedule: 'every so often'}]",
		"duplicate":     "jobs: [{name: a, site: 'https://a.example', schedule: '@hourly'}, {name: a, site: 'https://b.example', schedule: '@hourly'}]",
		"bad name":      "jobs: [{name: 'a b', site: 'https://a.example', schedule: '@hourly'}]",
		"bad duration":  "politeness: {delay: soon}\njobs: [{name: a, site: 'https://a.example', schedule: '@hourly'}]",
		"not a url":     "jobs: [{name: a, site: 'a.example', schedule: '@hourly'}]",
		"bad timezone":  "timezone: Mars/Olympus\njobs: [{name: a, site: 'https://a.example', schedule: '@hourly'}]",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestLoadExpandsEnv(t *testing.T) {
	t.Setenv("TEST_GNEWS_DB", "/srv/news.db")
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("database: ${TEST_GNEWS_DB}\njobs: [{name: a, site: 'https://a.example', schedule: '@hourly'}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil || cfg.Database != "/srv/news.db" {
		t.Fatalf("database = %q, %v", cfg.Database, err)
	}
}

func TestRunSavesNewArticlesAndRetries(t *testing.T) {
	site := newFakeSite(t)
	s, st := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@hourly', only_homepage: true}", site.URL)))
	ctx := context.Background()

	rec := s.run(ctx, s.conf().Jobs[0], "test")
	if rec.Error != "" || rec.Found != 3 || rec.New != 3 || rec.Saved != 2 || rec.Failed != 1 {
		t.Fatalf("first run = %+v", rec)
	}
	if got := site.flakyHits.Load(); got != 3 {
		t.Errorf("flaky article fetched %d times, want 3 (two 503s, then OK)", got)
	}
	f, _ := st.Failures([]string{site.URL + gonePath})
	if gone := f[site.URL+gonePath]; gone.Cause != "http_404" || !gone.GaveUp {
		t.Errorf("gone failure = %+v", gone)
	}

	// The second run downloads nothing: two are saved and the third was given up.
	rec = s.run(ctx, s.conf().Jobs[0], "test")
	if rec.Found != 3 || rec.New != 1 || rec.Saved != 0 || rec.Skipped != 1 {
		t.Fatalf("second run = %+v", rec)
	}
	if n, _ := st.CountArticles(store.Query{}); n != 2 {
		t.Errorf("saved %d articles, want 2", n)
	}
	runs, _ := st.ListRuns("fake", 0)
	if len(runs) != 2 || runs[0].FinishedAt == nil {
		t.Errorf("runs = %+v", runs)
	}
}

func TestBlockedHostIsSkipped(t *testing.T) {
	site := newFakeSite(t)
	s, st := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@hourly'}", site.URL+blockedPath)))
	rec := s.run(context.Background(), s.conf().Jobs[0], "test")
	if rec.Error == "" {
		t.Fatal("want an error for a blocked site")
	}
	blocked, _ := st.BlockedHosts(time.Now())
	if b, ok := blocked["127.0.0.1"]; !ok || b.Protection != "Cloudflare" {
		t.Fatalf("blocked = %+v", blocked)
	}
}

func TestRetryLaterBacksOff(t *testing.T) {
	cfg := testConfig(t, "  - {name: a, site: 'https://a.example', schedule: '@hourly'}")
	s, st := newTestService(t, cfg)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	j := cfg.Jobs[0]
	art := newspaper.NewArticle("https://a.example/2026/01/01/story")
	for want := range []time.Duration{time.Hour, 2 * time.Hour} {
		_ = s.fail(j, art, fmt.Errorf("fetch: %w", errTimeout{}))
		f, _ := st.Failures([]string{art.URL})
		got := f[art.URL]
		if exp := now.Add(time.Hour << want); !got.NextAttempt.Equal(exp) || got.Cause != "timeout" || got.GaveUp {
			t.Errorf("attempt %d: %+v, want next %v", want+1, got, exp)
		}
	}
	// A site that is down is not given up on after max_attempts...
	_ = s.fail(j, art, errTimeout{})
	if f, _ := st.Failures([]string{art.URL}); f[art.URL].GaveUp || f[art.URL].NextAttempt.Sub(now) > 24*time.Hour {
		t.Errorf("timeouts past max_attempts: %+v", f[art.URL])
	}
	// ...but after retry.give_up_after (30 days by default).
	now = now.Add(31 * 24 * time.Hour)
	_ = s.fail(j, art, errTimeout{})
	if f, _ := st.Failures([]string{art.URL}); !f[art.URL].GaveUp {
		t.Error("want gave_up after give_up_after")
	}
	// Other errors still give up after max_attempts.
	other := newspaper.NewArticle("https://a.example/2026/01/01/other")
	for range 3 {
		_ = s.fail(j, other, errors.New("parse: unexpected token"))
	}
	if f, _ := st.Failures([]string{other.URL}); !f[other.URL].GaveUp {
		t.Error("want gave_up after max_attempts for other errors")
	}
}

type errTimeout struct{}

func (errTimeout) Error() string   { return "i/o timeout" }
func (errTimeout) Timeout() bool   { return true }
func (errTimeout) Temporary() bool { return true }

func TestNoOverlappingRuns(t *testing.T) {
	site := newFakeSite(t)
	site.slow = make(chan struct{})
	s, _ := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@hourly', only_homepage: true}", site.URL)))
	if err := s.RunNow("fake"); err != nil {
		t.Fatal(err)
	}
	if err := s.RunNow("fake"); !errors.Is(err, ErrJobRunning) {
		t.Errorf("second RunNow = %v, want ErrJobRunning", err)
	}
	if err := s.RunNow("nope"); !errors.Is(err, ErrNoSuchJob) {
		t.Errorf("unknown job = %v", err)
	}
	close(site.slow)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestHTTP(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@hourly', only_homepage: true}", site.URL))
	s, _ := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.run(context.Background(), cfg.Jobs[0], "test")
	api := httptest.NewServer(s.Handler(nil))
	t.Cleanup(api.Close)

	call := func(method, path, ctype, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, api.URL+path, strings.NewReader(body))
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	for path, want := range map[string]int{"/healthz": 200, "/readyz": 200, "/metrics": 200, "/api/v1/articles": 404} {
		if code, _ := call("GET", path, "", ""); code != want {
			t.Errorf("GET %s = %d, want %d", path, code, want)
		}
	}
	_, metricsBody := call("GET", "/metrics", "", "")
	for _, name := range []string{"newspaper_articles_saved_total", "newspaper_dns_window", "newspaper_dns_answers_total",
		"newspaper_dns_no_name_total", "newspaper_dns_resolver_failures_total", "newspaper_dns_cached_total",
		"newspaper_entities{type=\"PERSON\"}", "newspaper_entities_split_names", "newspaper_entity_merges_total"} {
		if !strings.Contains(metricsBody, name) {
			t.Errorf("metrics without %s", name)
		}
	}

	// The API answers JSON as well as protobuf, so curl works.
	code, body := call("POST", "/newspaper.v1.NewspaperService/ListArticles", "application/json", `{"pageSize": 1}`)
	if code != 200 || !strings.Contains(body, `"totalSize":"2"`) || !strings.Contains(body, `"nextPageToken"`) {
		t.Errorf("JSON ListArticles: %d %s", code, body)
	}
	code, body = call("POST", "/newspaper.v1.NewspaperService/GetArticle", "application/json", `{"id": "999"}`)
	if code != 404 || !strings.Contains(body, `"code":"not_found"`) {
		t.Errorf("JSON GetArticle missing: %d %s", code, body)
	}
	if code, _ := call("POST", "/newspaper.v1.NewspaperService/ListArticles", "text/plain", "x"); code != 415 {
		t.Errorf("wrong content type: %d", code)
	}
}

func TestDefaultConfig(t *testing.T) {
	cfg, err := Parse(DefaultConfig)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Jobs) != 0 || cfg.Listen != DefaultListen || cfg.Socket == "" {
		t.Errorf("defaults: %+v", cfg)
	}
	path := filepath.Join(t.TempDir(), "etc", "service.yaml")
	if err := WriteDefaultConfig(path); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || len(got.Jobs) != 0 {
		t.Errorf("load the written file: %v", err)
	}
	if err := os.WriteFile(path, []byte("jobs: []\n# mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteDefaultConfig(path); !IsExist(err) {
		t.Errorf("second write: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "jobs: []\n# mine\n" {
		t.Error("replaced an existing file")
	}
}

func TestRunOverdue(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: a, site: %q, schedule: '@yearly', only_homepage: true}\n  - {name: b, site: %q, schedule: '@yearly', only_homepage: true}", site.URL, site.URL))
	on := true
	cfg.RunOverdue = &on
	overdueGap = time.Millisecond
	s, st := newTestService(t, cfg)
	// b ran recently: only a, which never ran, is overdue.
	r, _ := st.StartRun("b", "test", time.Now())
	done := time.Now()
	r.FinishedAt = &done
	_ = st.FinishRun(r)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second) // the machine may be busy
	for {
		last, _ := st.LastRuns()
		if a, ok := last["a"]; ok && a.FinishedAt != nil {
			if a.Trigger != "overdue" || last["b"].Trigger != "test" {
				t.Errorf("runs = %+v", last)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("overdue job a never ran")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A run a shutdown cut short did not do its work: the next start runs the
// job again, though its schedule says it is not due.
func TestRunOverdueAfterStoppedRun(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: a, site: %q, schedule: '@yearly', only_homepage: true}\n  - {name: b, site: %q, schedule: '@yearly', only_homepage: true}", site.URL, site.URL))
	on := true
	cfg.RunOverdue = &on
	overdueGap = time.Millisecond
	s, st := newTestService(t, cfg)
	r, _ := st.StartRun("a", "test", time.Now())
	done := time.Now()
	r.Stopped, r.FinishedAt = true, &done
	_ = st.FinishRun(r)
	r, _ = st.StartRun("b", "test", time.Now())
	r.FinishedAt = &done
	_ = st.FinishRun(r)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second) // the machine may be busy
	for {
		last, _ := st.LastRuns()
		if a := last["a"]; a.Trigger == "overdue" && a.FinishedAt != nil {
			if a.Stopped || last["b"].Trigger != "test" {
				t.Errorf("runs = %+v", last)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stopped job a was not run again")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMaxAge(t *testing.T) {
	cfg, err := Parse("defaults: {max_age: 3d}\njobs: [{name: a, site: 'https://a.example', schedule: '@daily'}, {name: b, site: 'https://b.example', schedule: '@daily', max_age: 'off'}]")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Jobs[0].MaxAge.D() != 72*time.Hour || cfg.Jobs[1].MaxAge != DurationOff {
		t.Errorf("max_age = %v, %v", cfg.Jobs[0].MaxAge.D(), cfg.Jobs[1].MaxAge.D())
	}
	if d := Defaults(); d.Defaults.MaxAge.D() != 7*24*time.Hour {
		t.Errorf("default max_age = %v", d.Defaults.MaxAge.D())
	}
}

// A run stops sending a site's links once dry_streak of them in a row
// saved nothing, and leaves the rest for the next run.
func TestRunStopsOnDryStreak(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			var b strings.Builder
			for i := range 20 {
				fmt.Fprintf(&b, `<a href="/2026/03/16/missing-story-number-%d">Story %d</a> `, i, i)
			}
			_, _ = w.Write([]byte("<html><body>" + b.String() + "</body></html>"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/2026/") {
			hits.Add(1)
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	cfg := testConfig(t, fmt.Sprintf("  - {name: dry, site: %q, schedule: '@hourly', only_homepage: true, limit: 20}", srv.URL))
	// One request to the site at a time, so the streak is counted in order.
	cfg.Politeness.DryStreak, cfg.Politeness.PerHost = 3, 1
	s, _ := newTestService(t, cfg)

	rec := s.run(context.Background(), s.conf().Jobs[0], "test")
	if rec.Saved != 0 || rec.Skipped == 0 || rec.Failed+rec.Skipped != 20 {
		t.Fatalf("run = %+v", rec)
	}
	if n := hits.Load(); n > 4 {
		t.Errorf("fetched %d story pages after a dry streak of 3", n)
	}
}

// A story behind a paywall is saved, flagged, from its lead; a short page
// that does not declare a paywall is still not an article.
func TestRunSavesPaywalledLead(t *testing.T) {
	lead := "<p>" + strings.Repeat("The council met on Monday to discuss the harbour plan in detail. ", 5) + "</p>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><body><a href="/2026/12/15/harbour-plan-vote-delayed">Harbour</a> <a href="/2026/12/15/short-free-page-here">Short</a></body></html>`))
		case "/2026/12/15/harbour-plan-vote-delayed":
			_, _ = w.Write([]byte(`<html><head><title>Harbour plan vote delayed</title><script type="application/ld+json">{"@type":"NewsArticle","isAccessibleForFree":false}</script></head><body><article><h1>Harbour plan vote delayed</h1>` + lead + `<p>Subscribe to read the rest.</p></article></body></html>`))
		case "/2026/12/15/short-free-page-here":
			_, _ = w.Write([]byte(`<html><head><title>Short free page</title></head><body><article><h1>Short free page</h1>` + lead + `</article></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s, st := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: pw, site: %q, schedule: '@hourly', only_homepage: true}", srv.URL)))
	// The fixture's full-article threshold is 50 words: the lead is shorter.
	s.base.MinBodyWords = 100

	rec := s.run(context.Background(), s.conf().Jobs[0], "test")
	if rec.Saved != 1 || rec.Failed != 1 {
		t.Fatalf("run = %+v", rec)
	}
	page, err := st.ListArticles(store.Query{})
	if err != nil || len(page) != 1 || !page[0].Paywalled || !strings.HasSuffix(page[0].URL, "harbour-plan-vote-delayed") {
		t.Fatalf("saved %+v, %v", page, err)
	}
}

// At most OverdueAtOnce overdue jobs run at once; the rest wait for a slot.
func TestRunOverdueCapped(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte(`<html><body><p>Home</p></body></html>`))
	}))
	t.Cleanup(slow.Close)
	var jobs []string
	for _, n := range []string{"a", "b", "c"} {
		jobs = append(jobs, fmt.Sprintf("  - {name: %s, site: %q, schedule: '@yearly', only_homepage: true}", n, slow.URL))
	}
	cfg := testConfig(t, strings.Join(jobs, "\n"))
	on := true
	cfg.RunOverdue, cfg.OverdueAtOnce = &on, 1
	overdueGap = time.Millisecond
	s, st := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(60 * time.Second) // three runs of a slow site, slower under -race on a busy machine
	var runs []store.JobRun
	for {
		last, _ := st.LastRuns()
		runs = runs[:0]
		for _, n := range []string{"a", "b", "c"} {
			if r, ok := last[n]; ok && r.FinishedAt != nil {
				runs = append(runs, r)
			}
		}
		if len(runs) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of 3 overdue jobs ran", len(runs))
		}
		time.Sleep(10 * time.Millisecond)
	}
	// With one slot, each run starts after the one before it finished.
	slices.SortFunc(runs, func(x, y store.JobRun) int { return x.StartedAt.Compare(y.StartedAt) })
	for i := 1; i < len(runs); i++ {
		if runs[i].StartedAt.Before(*runs[i-1].FinishedAt) {
			t.Errorf("%s started at %v, before %s finished at %v", runs[i].Job, runs[i].StartedAt, runs[i-1].Job, *runs[i-1].FinishedAt)
		}
	}
}

// In a run over many sites, one site's dry streak stops that site's links
// only: the others are still fetched.
func TestDryStreakPerSite(t *testing.T) {
	site := newFakeSite(t)
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	cfg := testConfig(t, "")
	cfg.Politeness.DryStreak, cfg.Politeness.PerHost = 3, 1
	cfg.Politeness.Concurrency = 1
	s, st := newTestService(t, cfg)
	var urls []string
	for i := range 10 {
		// localhost: another host than the good site's 127.0.0.1.
		urls = append(urls, fmt.Sprintf("%s/2026/03/16/missing-story-number-%d", strings.Replace(dead.URL, "127.0.0.1", "localhost", 1), i))
	}
	urls = append(urls, site.URL+goodPath)
	j := Job{Name: "mixed", urls: urls, JobOptions: JobOptions{Limit: 20}}
	s.conf().jobDefaults(&j)
	rec := s.run(context.Background(), j, "test")
	if _, err := st.GetArticle(site.URL + goodPath); err != nil || rec.Saved != 1 {
		t.Errorf("the good site's story was not saved after another site's dry streak: %+v, %v", rec, err)
	}
}

// A run drops the links of a rejected site before fetching them.
func TestRunSkipsRejectedSite(t *testing.T) {
	s, st := newTestService(t, testConfig(t, ""))
	if _, _, err := st.RejectNewsSource("spam.example", "spam", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	j := Job{Name: "urls", urls: []string{"https://www.spam.example/2026/03/14/story", "https://news.spam.example/2026/03/14/other"},
		JobOptions: JobOptions{Limit: 5}}
	s.conf().jobDefaults(&j)
	rec := s.run(context.Background(), j, "test")
	if rec.Saved != 0 || rec.Failed != 0 || rec.Skipped != 2 {
		t.Errorf("run over a rejected site: %+v", rec)
	}
}
