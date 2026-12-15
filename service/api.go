// SPDX-License-Identifier: MIT

package service

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/rangertaha/newspaper/store"
)

// API routes. Everything under /api/v1 and /mcp needs the API token when one
// is configured; /healthz, /readyz and /metrics do not.
//
//	GET  /healthz                    the process is up
//	GET  /readyz                     the database answers
//	GET  /metrics                    Prometheus metrics
//	GET  /api/v1/articles            saved articles (filters as `db list`)
//	GET  /api/v1/articles/{id}       one article in full
//	GET  /api/v1/sources             crawled sites
//	GET  /api/v1/jobs                jobs with last and next run
//	GET  /api/v1/jobs/{name}/runs    a job's recent runs
//	POST /api/v1/jobs/{name}/run     run a job now
//	GET  /api/v1/failures            URLs that failed and when they are retried
//	*    /mcp                        MCP over streamable HTTP (when enabled)

// apiTimeout bounds the API handlers (not /mcp, whose streams stay open).
const apiTimeout = 30 * time.Second

// Handler returns the HTTP handler. mcp, when not nil, is served at /mcp.
func (s *Service) Handler(mcp http.Handler) http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/articles", s.listArticles)
	api.HandleFunc("GET /api/v1/articles/{id}", s.getArticle)
	api.HandleFunc("GET /api/v1/sources", s.listSources)
	api.HandleFunc("GET /api/v1/jobs", s.listJobs)
	api.HandleFunc("GET /api/v1/jobs/{name}/runs", s.listRuns)
	api.HandleFunc("POST /api/v1/jobs/{name}/run", s.runJob)
	api.HandleFunc("GET /api/v1/failures", s.listFailures)
	api.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, http.StatusNotFound, "no such endpoint")
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", s.ready)
	mux.Handle("GET /metrics", promhttp.HandlerFor(s.metrics.reg, promhttp.HandlerOpts{}))
	mux.Handle("/api/", s.auth(http.TimeoutHandler(api, apiTimeout, `{"title":"request timed out","status":503}`)))
	if mcp != nil {
		mux.Handle("/mcp", s.auth(mcp))
		mux.Handle("/mcp/", s.auth(mcp))
	}
	return s.logRequests(limitBody(mux))
}

// Server returns an http.Server for Handler with the usual timeouts. There is
// no write timeout, since MCP streams stay open; API handlers have their own.
func (s *Service) Server(addr string, mcp http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           s.Handler(mcp),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
}

func (s *Service) ready(w http.ResponseWriter, r *http.Request) {
	db, err := s.store.DB().DB()
	if err == nil {
		err = db.PingContext(r.Context())
	}
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// auth requires "Authorization: Bearer <APIToken>" when a token is set.
func (s *Service) auth(next http.Handler) http.Handler {
	if s.cfg.APIToken == "" {
		return next
	}
	want := []byte("Bearer " + s.cfg.APIToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="newspaper"`)
			problem(w, http.StatusUnauthorized, "missing or wrong API token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// limitBody caps request bodies; the API takes none larger than an MCP call.
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

// Flush keeps streaming responses (MCP) working through the wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Service) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/metrics" {
			return
		}
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"ms", time.Since(start).Milliseconds(), "remote", r.RemoteAddr)
	})
}

// ArticleSummary is an article in a list: everything but the text and HTML.
type ArticleSummary struct {
	ID          uint       `json:"id"`
	URL         string     `json:"url"`
	Title       string     `json:"title"`
	Site        string     `json:"site"`
	Authors     []string   `json:"authors"`
	PublishDate *time.Time `json:"publish_date"`
	Language    string     `json:"language"`
	Summary     string     `json:"summary"`
	Keywords    []string   `json:"keywords"`
	TopImage    string     `json:"top_image"`
	WordCount   int        `json:"word_count"`
	SavedAt     time.Time  `json:"saved_at"`
}

type articleList struct {
	Total    int64            `json:"total"`
	Limit    int              `json:"limit"`
	Offset   int              `json:"offset"`
	Articles []ArticleSummary `json:"articles"`
}

func (s *Service) listArticles(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	q := store.Query{Site: v.Get("site"), Language: v.Get("language"), Search: v.Get("search"), Order: v.Get("order")}
	var err error
	if q.Limit, err = intParam(v.Get("limit"), 50, 1, 500); err != nil {
		problem(w, http.StatusBadRequest, "limit: "+err.Error())
		return
	}
	if q.Offset, err = intParam(v.Get("offset"), 0, 0, 1<<30); err != nil {
		problem(w, http.StatusBadRequest, "offset: "+err.Error())
		return
	}
	switch q.Order {
	case "", "published", "saved", "title":
	default:
		problem(w, http.StatusBadRequest, "order: want published, saved or title")
		return
	}
	for _, d := range []struct {
		name string
		dst  *time.Time
	}{{"since", &q.Since}, {"until", &q.Until}} {
		if s := v.Get(d.name); s != "" {
			t, err := time.Parse("2006-01-02", s)
			if err != nil {
				problem(w, http.StatusBadRequest, d.name+": want YYYY-MM-DD")
				return
			}
			*d.dst = t
		}
	}
	total, err := s.store.CountArticles(q)
	if err != nil {
		s.internal(w, err)
		return
	}
	recs, err := s.store.ListArticles(q)
	if err != nil {
		s.internal(w, err)
		return
	}
	out := articleList{Total: total, Limit: q.Limit, Offset: q.Offset, Articles: make([]ArticleSummary, 0, len(recs))}
	for _, a := range recs {
		out.Articles = append(out.Articles, ArticleSummary{
			ID: a.ID, URL: a.URL, Title: a.Title, Site: a.Site, Authors: nonNil(a.Authors), PublishDate: a.PublishDate,
			Language: a.Language, Summary: a.Summary, Keywords: nonNil(a.Keywords), TopImage: a.TopImage,
			WordCount: a.WordCount, SavedAt: a.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) getArticle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusBadRequest, "id must be a number")
		return
	}
	a, err := s.store.GetArticleByID(uint(id))
	if errors.Is(err, store.ErrNotFound) {
		problem(w, http.StatusNotFound, "no article with that id")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Service) listSources(w http.ResponseWriter, _ *http.Request) {
	src, err := s.store.ListSources()
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": src})
}

func (s *Service) listJobs(w http.ResponseWriter, _ *http.Request) {
	jobs, err := s.Jobs()
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Service) listRuns(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.jobs[name]; !ok {
		problem(w, http.StatusNotFound, "no such job")
		return
	}
	limit, err := intParam(r.URL.Query().Get("limit"), 20, 1, 500)
	if err != nil {
		problem(w, http.StatusBadRequest, "limit: "+err.Error())
		return
	}
	runs, err := s.store.ListRuns(name, limit)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Service) runJob(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	switch err := s.RunNow(name); {
	case errors.Is(err, ErrNoSuchJob):
		problem(w, http.StatusNotFound, "no such job")
	case errors.Is(err, ErrJobRunning):
		problem(w, http.StatusConflict, "job is already running")
	case err != nil:
		problem(w, http.StatusServiceUnavailable, "the service is shutting down")
	default:
		w.Header().Set("Location", "/api/v1/jobs/"+name+"/runs")
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "started", "job": name})
	}
}

func (s *Service) listFailures(w http.ResponseWriter, r *http.Request) {
	limit, err := intParam(r.URL.Query().Get("limit"), 100, 1, 1000)
	if err != nil {
		problem(w, http.StatusBadRequest, "limit: "+err.Error())
		return
	}
	f, err := s.store.ListFailures(limit)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"failures": f})
}

func (s *Service) internal(w http.ResponseWriter, err error) {
	s.log.Error("request failed", "err", err)
	problem(w, http.StatusInternalServerError, "internal error")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// problem writes an RFC 9457 problem details response.
func problem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "about:blank", "title": http.StatusText(status), "status": status, "detail": detail,
	})
}

func intParam(s string, def, lo, hi int) (int, error) {
	if strings.TrimSpace(s) == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("want a whole number from %d to %d", lo, hi)
	}
	return n, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
