// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/store"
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
politeness: {per_host: 4, delay: 1ms, concurrency: 2, timeout: 5s}
retry: {attempts: 3, backoff: 1ms, later: 1h, max_attempts: 3}
defaults: {nlp: false}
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
  - name: heat-pumps
    gnews: {keyword: heat pumps, period: 1d}
    schedule: "@hourly"
    nlp: false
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
	if cfg.Politeness.PerHost != 2 || cfg.Politeness.Delay.D() != time.Second || cfg.Retry.Attempts != 3 {
		t.Errorf("defaults: %+v %+v", cfg.Politeness, cfg.Retry)
	}

	for name, text := range map[string]string{
		"no jobs":       `listen: x`,
		"unknown field": "jobs: [{name: a, site: 'https://a.example', schedule: '@hourly', colour: red}]",
		"both kinds":    "jobs: [{name: a, site: 'https://a.example', gnews: {keyword: x}, schedule: '@hourly'}]",
		"neither kind":  "jobs: [{name: a, schedule: '@hourly'}]",
		"bad schedule":  "jobs: [{name: a, site: 'https://a.example', schedule: 'every so often'}]",
		"duplicate":     "jobs: [{name: a, site: 'https://a.example', schedule: '@hourly'}, {name: a, site: 'https://b.example', schedule: '@hourly'}]",
		"bad name":      "jobs: [{name: 'a b', site: 'https://a.example', schedule: '@hourly'}]",
		"bad topic":     "jobs: [{name: a, gnews: {topic: WEATHER}, schedule: '@hourly'}]",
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
	t.Setenv("TEST_NEWSPAPER_TOKEN", "s3cret")
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("api_token: ${TEST_NEWSPAPER_TOKEN}\njobs: [{name: a, site: 'https://a.example', schedule: '@hourly'}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil || cfg.APIToken != "s3cret" {
		t.Fatalf("token = %q, %v", cfg.APIToken, err)
	}
}

func TestRunSavesNewArticlesAndRetries(t *testing.T) {
	site := newFakeSite(t)
	s, st := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@hourly', only_homepage: true}", site.URL)))
	ctx := context.Background()

	rec := s.run(ctx, s.cfg.Jobs[0], "test")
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
	rec = s.run(ctx, s.cfg.Jobs[0], "test")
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
	rec := s.run(context.Background(), s.cfg.Jobs[0], "test")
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
	_ = s.fail(j, art, errTimeout{})
	if f, _ := st.Failures([]string{art.URL}); !f[art.URL].GaveUp {
		t.Error("want gave_up after max_attempts")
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

func TestAPI(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@hourly', only_homepage: true}", site.URL))
	cfg.APIToken = "s3cret"
	s, _ := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.run(context.Background(), cfg.Jobs[0], "test")
	api := httptest.NewServer(s.Handler(nil))
	t.Cleanup(api.Close)

	type reply struct {
		StatusCode int
		Header     http.Header
	}
	call := func(method, path string, auth bool) (reply, string) {
		t.Helper()
		req, _ := http.NewRequest(method, api.URL+path, nil)
		if auth {
			req.Header.Set("Authorization", "Bearer s3cret")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return reply{res.StatusCode, res.Header}, string(b)
	}

	if res, _ := call("GET", "/healthz", false); res.StatusCode != 200 {
		t.Errorf("healthz = %d", res.StatusCode)
	}
	if res, _ := call("GET", "/readyz", false); res.StatusCode != 200 {
		t.Errorf("readyz = %d", res.StatusCode)
	}
	if res, body := call("GET", "/api/v1/articles", false); res.StatusCode != 401 ||
		res.Header.Get("Content-Type") != "application/problem+json" || res.Header.Get("WWW-Authenticate") == "" {
		t.Errorf("no token: %d %s", res.StatusCode, body)
	}

	res, body := call("GET", "/api/v1/articles?limit=10", true)
	var list articleList
	if err := json.Unmarshal([]byte(body), &list); err != nil || res.StatusCode != 200 || list.Total != 2 || len(list.Articles) != 2 {
		t.Fatalf("articles: %d %v %s", res.StatusCode, err, body)
	}
	if res, body := call("GET", fmt.Sprintf("/api/v1/articles/%d", list.Articles[0].ID), true); res.StatusCode != 200 || !strings.Contains(body, `"text"`) {
		t.Errorf("article: %d", res.StatusCode)
	}
	for path, want := range map[string]int{
		"/api/v1/articles/99999":       404,
		"/api/v1/articles/abc":         400,
		"/api/v1/articles?limit=0":     400,
		"/api/v1/articles?since=today": 400,
		"/api/v1/articles?order=size":  400,
		"/api/v1/jobs/nope/runs":       404,
		"/api/v1/nothing":              404,
	} {
		if res, body := call("GET", path, true); res.StatusCode != want || !strings.Contains(body, `"status"`) {
			t.Errorf("%s = %d, want %d (%s)", path, res.StatusCode, want, body)
		}
	}

	res, body = call("GET", "/api/v1/jobs", true)
	if res.StatusCode != 200 || !strings.Contains(body, `"next_run"`) || !strings.Contains(body, `"saved": 2`) {
		t.Errorf("jobs: %d %s", res.StatusCode, body)
	}
	if res, _ := call("GET", "/api/v1/sources", true); res.StatusCode != 200 {
		t.Errorf("sources = %d", res.StatusCode)
	}
	if res, body := call("GET", "/api/v1/failures", true); res.StatusCode != 200 || !strings.Contains(body, gonePath) {
		t.Errorf("failures: %d %s", res.StatusCode, body)
	}

	site.slow = make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(site.slow) }) }
	t.Cleanup(release)
	if res, _ := call("POST", "/api/v1/jobs/fake/run", true); res.StatusCode != 202 || res.Header.Get("Location") == "" {
		t.Errorf("run = %d", res.StatusCode)
	}
	if res, _ := call("POST", "/api/v1/jobs/fake/run", true); res.StatusCode != 409 {
		t.Errorf("run while running = %d, want 409", res.StatusCode)
	}
	release()
	if res, _ := call("POST", "/api/v1/jobs/nope/run", true); res.StatusCode != 404 {
		t.Errorf("run unknown = %d", res.StatusCode)
	}

	if _, body := call("GET", "/metrics", false); !strings.Contains(body, `newspaper_articles_saved_total{job="fake"} 2`) ||
		!strings.Contains(body, "newspaper_job_run_duration_seconds") {
		t.Errorf("metrics missing series:\n%s", body)
	}
}
