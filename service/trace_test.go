// SPDX-License-Identifier: MIT

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestTracingWritesSpans(t *testing.T) {
	site := newFakeSite(t)
	var mu sync.Mutex
	var bodies [][]byte
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		if r.URL.Path == "/v1/traces" {
			bodies = append(bodies, b)
		}
		mu.Unlock()
	}))
	defer collector.Close()
	file := filepath.Join(t.TempDir(), "spans.jsonl")
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly', only_homepage: true}", site.URL)+
		fmt.Sprintf("\ntracing: {sample: 1, file: %q, endpoint: %q}", file, collector.URL))
	s, _ := newTestService(t, cfg)
	if rec := s.run(context.Background(), cfg.Jobs[0], "test"); rec.Saved == 0 {
		t.Fatalf("run = %+v", rec)
	}
	s.tracer.send(context.Background())

	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	names := map[string]int{}
	var root string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var sp span
		if err := json.Unmarshal(sc.Bytes(), &sp); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		if len(sp.TraceID) != 32 || len(sp.SpanID) != 16 || sp.End < sp.Start || sp.Attrs["site"] == "" {
			t.Errorf("bad span %+v", sp)
		}
		names[sp.Name]++
		if sp.Name == "article" {
			root = sp.SpanID
			if sp.ParentID != "" || sp.Attrs["outcome"] == "" {
				t.Errorf("root %+v", sp)
			}
		}
	}
	for _, n := range []string{"article", "discover", "queue_wait", "throttle_wait", "fetch", "extract", "save", "match"} {
		if names[n] == 0 {
			t.Errorf("no %s span (got %v)", n, names)
		}
	}
	if root == "" {
		t.Fatal("no root span")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("%d OTLP posts", len(bodies))
	}
	var otlp struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					TraceID, SpanID, Name string
				}
			}
		}
	}
	if err := json.Unmarshal(bodies[0], &otlp); err != nil || len(otlp.ResourceSpans[0].ScopeSpans[0].Spans) < 8 {
		t.Errorf("OTLP body %s: %v", bodies[0], err)
	}
}
