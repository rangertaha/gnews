// SPDX-License-Identifier: MIT

package newspaper

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestOnFetchReportsEachFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("<html><body><p>Hello there.</p></body></html>"))
	}))
	defer srv.Close()
	var mu sync.Mutex
	var got []FetchEvent
	cfg := DefaultConfig()
	cfg.OnFetch = func(e FetchEvent) { mu.Lock(); got = append(got, e); mu.Unlock() }
	if _, err := newFetcherFor(cfg, "section").fetch(srv.URL + "/a"); err != nil {
		t.Fatal(err)
	}
	_, _ = newFetcherFor(cfg, "article").fetch(srv.URL + "/missing")
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("%d events", len(got))
	}
	if e := got[0]; e.Kind != "section" || e.Status != 200 || e.Err != nil || e.Took <= 0 || e.Start.IsZero() {
		t.Errorf("first = %+v", e)
	}
	if e := got[1]; e.Kind != "article" || e.Status != 404 {
		t.Errorf("second = %+v", e)
	}
}
