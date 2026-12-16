// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/iptc"
	"github.com/rangertaha/newspaper/internal/ollama"
	"github.com/rangertaha/newspaper/store"
)

// fakeOllama embeds a text as (mentions politics, mentions sport, 0.1).
func fakeOllama(t *testing.T) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		var in struct{ Input []string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		out := make([][]float32, len(in.Input))
		for i, s := range in.Input {
			s = strings.ToLower(s)
			v := []float32{0, 0, 0.1}
			if strings.Contains(s, "politic") {
				v[0] = 1
			}
			if strings.Contains(s, "sport") {
				v[1] = 1
			}
			out[i] = v
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestTagTopics(t *testing.T) {
	srv, calls := fakeOllama(t)
	cfg := testConfig(t, "")
	cfg.Ollama.URL = srv.URL
	cfg.setDefaults()
	s, st := newTestService(t, cfg)
	a, err := st.SaveArticle(&newspaper.Article{URL: "https://x.com/vote", Title: "Parliament politics after the vote", Text: "Politics."})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n, err := s.TagTopics(ctx, ollama.New(srv.URL))
	if err != nil || n != 1 {
		t.Fatalf("tagged %d, %v", n, err)
	}
	tags, _ := st.ArticleTopics(a.ID)
	if len(tags) == 0 || tags[0].Code != "11000000" { // politics
		t.Fatalf("tags %+v", tags)
	}
	// A story over the article gets its 5 closest topics, politics first.
	b, _ := st.SaveArticle(&newspaper.Article{URL: "https://y.com/vote", Title: "Politics: the vote", Text: "Politics."})
	story := &store.Story{Title: "The vote"}
	if err := st.SaveStory(story, []store.Article{*a, *b}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TagTopics(ctx, ollama.New(srv.URL)); err != nil {
		t.Fatal(err)
	}
	stags, _ := st.StoryTopics(story.ID)
	if len(stags) != DefaultStoryTopics || stags[0].Rank != 1 || stags[0].Score < stags[4].Score {
		t.Fatalf("story topics %+v", stags)
	}
	if tp, ok := iptc.Get(stags[0].Code); !ok || iptc.Path(tp.Code)[0].Code != "11000000" {
		t.Errorf("story's first topic %s is not under politics", stags[0].Code)
	}
	// A second pass embeds and tags nothing new, and the taxonomy is not
	// embedded again.
	before := calls.Load()
	if n, err := s.TagTopics(ctx, ollama.New(srv.URL)); err != nil || n != 0 || calls.Load() != before {
		t.Errorf("second pass: %d tagged, %v, %d more calls", n, err, calls.Load()-before)
	}
}
