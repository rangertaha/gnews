// SPDX-License-Identifier: MIT

package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	mrand "math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rangertaha/newspaper/internal/pipe"
)

// Tracing follows single articles through the pipeline: one trace per
// article, with spans discover, queue_wait, throttle_wait, fetch, extract,
// enrich, match and save (each stage of the article path also with its
// queue wait, e.g. extract_wait) under a root span "article", each with the site,
// page_type, outcome and cache. A sampled share of articles (and every one
// that failed) is kept, written as JSON lines to tracing.file and sent as
// OTLP/HTTP JSON to tracing.endpoint + /v1/traces. The line format is
// shared with newspaper-rs, so the arena reads both the same way:
//
//	{"trace_id":"…32 hex…","span_id":"…16 hex…","parent_id":"","name":"article",
//	 "start_unix_nano":1765900000000000000,"end_unix_nano":…,
//	 "attrs":{"site":"bbc.com","page_type":"article","outcome":"new","cache":"miss"}}
type Tracing struct {
	// Sample is the share of articles traced (default 0.01); failed ones
	// are always kept.
	Sample float64 `yaml:"sample"`
	// File receives the spans as JSON lines ("" for none).
	File string `yaml:"file"`
	// Endpoint is an OTLP/HTTP collector, e.g. http://localhost:4318
	// ("" for none).
	Endpoint string `yaml:"endpoint"`
}

// span is one traced step, as written to the JSON lines.
type span struct {
	TraceID  string            `json:"trace_id"`
	SpanID   string            `json:"span_id"`
	ParentID string            `json:"parent_id"`
	Name     string            `json:"name"`
	Start    int64             `json:"start_unix_nano"`
	End      int64             `json:"end_unix_nano"`
	Attrs    map[string]string `json:"attrs"`
}

// tracer keeps and exports the sampled traces. A nil tracer traces
// nothing.
type tracer struct {
	sample   float64
	endpoint string
	client   *http.Client

	mu      sync.Mutex
	file    *os.File
	w       *bufio.Writer
	pending []span // for the endpoint
	open    map[string]*articleTrace
}

func newTracer(c Tracing) (*tracer, error) {
	if c.File == "" && c.Endpoint == "" {
		return nil, nil
	}
	t := &tracer{sample: c.Sample, endpoint: strings.TrimSuffix(c.Endpoint, "/"),
		client: &http.Client{Timeout: 10 * time.Second}, open: map[string]*articleTrace{}}
	if c.File != "" {
		f, err := os.OpenFile(c.File, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
		if err != nil {
			return nil, fmt.Errorf("tracing.file: %w", err)
		}
		t.file, t.w = f, bufio.NewWriter(f)
	}
	return t, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// articleTrace collects one article's spans until it is done.
type articleTrace struct {
	t     *tracer
	url   string
	root  span
	mu    sync.Mutex
	spans []span
}

// start opens the trace of an article fetched from the URL, its root span
// starting at from. It returns nil when t is nil.
func (t *tracer) start(rawURL, site string, from time.Time) *articleTrace {
	if t == nil {
		return nil
	}
	id := randHex(16)
	at := &articleTrace{t: t, url: rawURL, root: span{TraceID: id, SpanID: randHex(8), Name: "article",
		Start: from.UnixNano(), Attrs: map[string]string{"site": site, "page_type": "article"}}}
	t.mu.Lock()
	t.open[rawURL] = at
	t.mu.Unlock()
	return at
}

// lookup returns the open trace of the article at rawURL, or nil.
func (t *tracer) lookup(rawURL string) *articleTrace {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.open[rawURL]
}

// span records a step from start to end, with attributes.
func (at *articleTrace) span(name string, start, end time.Time, attrs map[string]string) {
	if at == nil {
		return
	}
	at.mu.Lock()
	defer at.mu.Unlock()
	a := map[string]string{"site": at.root.Attrs["site"], "page_type": "article"}
	for k, v := range attrs {
		a[k] = v
	}
	at.spans = append(at.spans, span{TraceID: at.root.TraceID, SpanID: randHex(8), ParentID: at.root.SpanID,
		Name: name, Start: start.UnixNano(), End: end.UnixNano(), Attrs: a})
}

// step times fn as a span.
// stage runs fn on a stage of the article path, recording the time it
// waited for a replica as name_wait and its run as name. Stopping the
// service finishes the article in hand, so the wait is not cancelled.
func (at *articleTrace) stage(name string, st *pipe.Stage, fn func()) {
	queued := time.Now()
	wait, _, _ := st.DoTimed(context.Background(), fn)
	if at == nil {
		return
	}
	at.span(name+"_wait", queued, queued.Add(wait), nil)
	at.span(name, queued.Add(wait), time.Now(), nil)
}

func (at *articleTrace) step(name string, fn func()) {
	if at == nil {
		fn()
		return
	}
	from := time.Now()
	fn()
	at.span(name, from, time.Now(), nil)
}

// finish closes the trace with the article's outcome and keeps it when
// sampled or failed.
func (at *articleTrace) finish(outcome string, failed bool) {
	if at == nil {
		return
	}
	t := at.t
	t.mu.Lock()
	delete(t.open, at.url)
	t.mu.Unlock()
	t.mu.Lock()
	sample := t.sample
	t.mu.Unlock()
	if !failed && mrand.Float64() >= sample {
		return
	}
	at.mu.Lock()
	at.root.End = time.Now().UnixNano()
	at.root.Attrs["outcome"] = outcome
	spans := append([]span{at.root}, at.spans...)
	at.mu.Unlock()
	for i := range spans {
		if spans[i].Attrs["outcome"] == "" {
			spans[i].Attrs["outcome"] = outcome
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.w != nil {
		enc := json.NewEncoder(t.w)
		for _, s := range spans {
			_ = enc.Encode(s)
		}
		_ = t.w.Flush()
	}
	if t.endpoint != "" {
		t.pending = append(t.pending, spans...)
		if len(t.pending) > 10000 { // the collector is gone: keep the newest
			t.pending = t.pending[len(t.pending)-10000:]
		}
	}
}

// loop sends the pending spans to the endpoint every few seconds until ctx
// ends, then once more.
func (t *tracer) loop(ctx context.Context) {
	if t == nil || t.endpoint == "" {
		return
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			t.send(context.Background())
			return
		case <-tick.C:
			t.send(ctx)
		}
	}
}

// send posts the pending spans as OTLP/HTTP JSON.
func (t *tracer) send(ctx context.Context) {
	t.mu.Lock()
	spans := t.pending
	t.pending = nil
	t.mu.Unlock()
	if len(spans) == 0 {
		return
	}
	body, _ := json.Marshal(otlpBody(spans))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint+"/v1/traces", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return // traces are best effort
	}
	_ = resp.Body.Close()
}

// setSample changes the share of articles traced.
func (t *tracer) setSample(p float64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.sample = p
	t.mu.Unlock()
}

func (t *tracer) close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.file != nil {
		_ = t.w.Flush()
		_ = t.file.Close()
		t.file, t.w = nil, nil
	}
}

type otlpValue struct {
	StringValue string `json:"stringValue"`
}

type otlpAttr struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

type otlpSpan struct {
	TraceID      string     `json:"traceId"`
	SpanID       string     `json:"spanId"`
	ParentSpanID string     `json:"parentSpanId,omitempty"`
	Name         string     `json:"name"`
	Kind         int        `json:"kind"`
	Start        string     `json:"startTimeUnixNano"`
	End          string     `json:"endTimeUnixNano"`
	Attributes   []otlpAttr `json:"attributes"`
}

// otlpBody is spans as an OTLP ExportTraceServiceRequest in JSON.
func otlpBody(spans []span) map[string]any {
	out := make([]otlpSpan, len(spans))
	for i, s := range spans {
		o := otlpSpan{TraceID: s.TraceID, SpanID: s.SpanID, ParentSpanID: s.ParentID, Name: s.Name, Kind: 1,
			Start: strconv.FormatInt(s.Start, 10), End: strconv.FormatInt(s.End, 10)}
		for k, v := range s.Attrs {
			o.Attributes = append(o.Attributes, otlpAttr{Key: k, Value: otlpValue{StringValue: v}})
		}
		out[i] = o
	}
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []otlpAttr{{Key: "service.name", Value: otlpValue{StringValue: "newspaper"}}}},
		"scopeSpans": []any{map[string]any{"scope": map[string]string{"name": "newspaper"}, "spans": out}},
	}}}
}
