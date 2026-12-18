// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	newspaper "github.com/rangertaha/gnews"
)

// The public address answers gzipped JSON to clients that accept it, and
// leaves small answers alone.
func TestPublicResponsesGzipped(t *testing.T) {
	s, st := newTestService(t, testConfig(t, ""))
	body := strings.Repeat("The council met on Tuesday to discuss the budget. ", 200)
	for _, u := range []string{"https://a.example/1", "https://a.example/2"} {
		if _, err := st.SaveArticle(&newspaper.Article{URL: u, Title: "T " + u, Text: body}); err != nil {
			t.Fatal(err)
		}
	}
	api := httptest.NewServer(s.Server("127.0.0.1:0", nil).Handler)
	t.Cleanup(api.Close)
	// post returns the answer's status, Content-Encoding and body as sent.
	post := func(method, payload string) (int, string, []byte) {
		t.Helper()
		req, _ := http.NewRequest("POST", api.URL+"/newspaper.v1.NewspaperService/"+method, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Encoding", "gzip") // set by hand: Go then leaves the body compressed
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Content-Encoding"), b
	}

	code, enc, sent := post("ListArticles", `{"view": "ARTICLE_VIEW_FULL"}`)
	if code != 200 || enc != "gzip" {
		t.Fatalf("status %d, Content-Encoding %q", code, enc)
	}
	zr, err := gzip.NewReader(bytes.NewReader(sent))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	var got struct {
		Articles []struct{ Text string } `json:"articles"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Articles) != 2 || got.Articles[0].Text != body {
		t.Fatalf("decoded %d articles, err %v", len(got.Articles), err)
	}

	if _, enc, _ := post("ListSites", `{}`); enc != "" {
		t.Errorf("small answer compressed: %q", enc)
	}

	// Payload sizes are measured as sent: the list gzipped, ListSites not.
	_, _, metrics := func() (int, string, []byte) {
		res, err := http.Get(api.URL + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, "", b
	}()
	for _, want := range []string{
		`newspaper_api_response_bytes_sum{codec="json",encoding="gzip",procedure="ListArticles"} ` + strconv.Itoa(len(sent)),
		`newspaper_api_response_bytes_count{codec="json",encoding="identity",procedure="ListSites"} 1`,
		`newspaper_api_request_bytes_count{codec="json",encoding="identity",procedure="ListArticles"} 1`,
	} {
		if !strings.Contains(string(metrics), want) {
			t.Errorf("metrics without %s", want)
		}
	}
}

// pprof serves Go's profiles only when the setting is on.
func TestPprofOptIn(t *testing.T) {
	for _, on := range []bool{false, true} {
		cfg := testConfig(t, "  []")
		cfg.Pprof = on
		s, _ := newTestService(t, cfg)
		rec := httptest.NewRecorder()
		s.Handler(nil).ServeHTTP(rec, httptest.NewRequest("GET", "/debug/pprof/goroutine?debug=1", nil))
		if got := rec.Code == http.StatusOK; got != on {
			t.Errorf("pprof %v: status %d", on, rec.Code)
		}
	}
}
