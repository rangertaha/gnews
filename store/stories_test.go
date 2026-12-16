// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/rangertaha/newspaper"
)

func TestStories(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var arts []Article
	for i, u := range []string{"https://a.com/1", "https://b.com/2", "https://c.com/3"} {
		a, err := s.SaveArticle(&newspaper.Article{URL: u, Title: "Storm " + string(rune('A'+i)), Text: "Storm text."})
		if err != nil {
			t.Fatal(err)
		}
		arts = append(arts, *a)
		if err := s.SaveVector(a.ID, "m", []float32{1, float32(i), -0.5}, now); err != nil {
			t.Fatal(err)
		}
	}
	vs, err := s.VectorsSince("m", now.Add(-time.Hour))
	if err != nil || len(vs) != 3 || vs[arts[2].ID][1] != 2 || vs[arts[2].ID][2] != -0.5 {
		t.Fatalf("vectors %v %v", vs, err)
	}
	if un, err := s.Unembedded("m", now.Add(-time.Hour), 10); err != nil || len(un) != 0 {
		t.Fatalf("unembedded %d %v", len(un), err)
	}
	if un, _ := s.Unembedded("other", now.Add(-time.Hour), 10); len(un) != 3 {
		t.Fatalf("unembedded under another model: %d", len(un))
	}

	st := &Story{Title: "Storm hits coast", Body: "…", Model: "qwen2.5:3b", Prompt: "v1"}
	if err := s.SaveStory(st, arts[:2]); err != nil || st.ID == 0 || st.Sources != 2 {
		t.Fatalf("save %+v %v", st, err)
	}
	got, err := s.StoryFor([]uint{arts[1].ID, arts[2].ID})
	if err != nil || got.ID != st.ID {
		t.Fatalf("story for %v %v", got, err)
	}
	// The group grows: the same story is rewritten with three sources.
	got.Body = "longer"
	if err := s.SaveStory(got, arts); err != nil {
		t.Fatal(err)
	}
	srcs, _ := s.StorySources(st.ID)
	list, _ := s.ListStories(10, 0)
	if len(srcs) != 3 || len(list) != 1 || list[0].Body != "longer" || list[0].Sources != 3 {
		t.Fatalf("after rewrite: %d sources, %d stories", len(srcs), len(list))
	}
	if err := s.DeleteStory(st.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetStory(st.ID); !errors.Is(err, ErrStoryNotFound) {
		t.Errorf("after delete: %v", err)
	}
	if srcs, _ := s.StorySources(st.ID); len(srcs) != 0 {
		t.Errorf("links left: %d", len(srcs))
	}
	if _, err := s.StoryFor([]uint{arts[0].ID}); !errors.Is(err, ErrStoryNotFound) {
		t.Errorf("story for after delete: %v", err)
	}
}
