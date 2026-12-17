// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/pprof"
	"runtime"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/rangertaha/newspaper/store"
)

// HTTP routes, on the local socket and the public address alike. There is
// no authentication: on the public address, keep the service on localhost
// or a network you trust.
//
//	POST /newspaper.v1.NewspaperService/*  the API: gRPC on the socket, JSON on the public address
//	GET  /healthz                          the process is up
//	GET  /readyz                           the database answers
//	GET  /metrics                          Prometheus metrics
//	*    /mcp                              MCP over streamable HTTP (when enabled)

// apiTimeout bounds each unary API call, a download included. Streams
// (WatchRun, /mcp) are not bounded.
const apiTimeout = 2 * time.Minute

// maxBody caps request bodies; no API call or MCP message is larger.
const maxBody = 4 << 20

// Handler returns the HTTP handler. mcp, when not nil, is served at /mcp.
func (s *Service) Handler(mcp http.Handler) http.Handler {
	mux := http.NewServeMux()
	path, rpc := s.rpcHandler()
	mux.Handle(path, s.metrics.payload.wrap(rpc))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", s.ready)
	mux.Handle("GET /metrics", promhttp.HandlerFor(s.metrics.reg, promhttp.HandlerOpts{}))
	if s.conf().Pprof {
		// Lock and blocking profiles too, sampled: what downloads and
		// stages wait on (a mutex, the database connection, a channel).
		runtime.SetMutexProfileFraction(100)
		runtime.SetBlockProfileRate(int(time.Millisecond))
		mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	}
	if mcp != nil {
		mux.Handle("/mcp", mcp)
		mux.Handle("/mcp/", mcp)
	}
	return s.logRequests(limitBody(mux))
}

func (s *Service) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	db, err := s.store.DB().DB()
	if err == nil {
		err = db.PingContext(ctx)
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "database unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// limitBody caps request bodies.
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

// Flush keeps streaming responses (WatchRun, MCP) working through the
// wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests logs requests other than API calls (logged with their
// procedure and code) and probes.
func (s *Service) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		switch r.URL.Path {
		case "/healthz", "/readyz", "/metrics":
			return
		}
		if strings.HasPrefix(r.URL.Path, "/newspaper.v1.") && sw.status < 500 {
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
	Read        bool       `json:"read"`
	Starred     bool       `json:"starred"`
}

// Summarize lists an article without its text and HTML.
func Summarize(a *store.Article) ArticleSummary {
	return ArticleSummary{
		ID: a.ID, URL: a.URL, Title: a.Title, Site: a.Site, Authors: nonNil(a.Authors), PublishDate: a.PublishDate,
		Language: a.Language, Summary: a.Summary, Keywords: nonNil(a.Keywords), TopImage: a.TopImage,
		WordCount: a.WordCount, SavedAt: a.UpdatedAt, Read: a.Read, Starred: a.Starred,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
