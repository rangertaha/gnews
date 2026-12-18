// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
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

func TestAssignStoryAndMatches(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	save := func(u, title string) *Article {
		a, err := s.SaveArticle(&newspaper.Article{URL: u, Title: title, Text: title})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := save("https://a.com/1", "Heavy storm floods coastal towns in Brittany")
	b := save("https://b.com/2", "Storm floods coastal towns across Brittany")
	c := save("https://c.com/3", "Central bank raises interest rates again")
	sa, _ := s.AssignStory(a, now)
	sb, _ := s.AssignStory(b, now)
	sc, _ := s.AssignStory(c, now)
	if sa.ID != sb.ID || sc.ID == sa.ID || sb.Sources != 2 {
		t.Fatalf("stories a=%d b=%d (%d sources) c=%d", sa.ID, sb.ID, sb.Sources, sc.ID)
	}
	if sb.Sites != 2 || sb.Words == 0 || sb.LastSeen.IsZero() || sb.Rate != 2 || sc.Sites != 1 {
		t.Errorf("metrics: %+v", sb)
	}
	if again, _ := s.AssignStory(a, now); again.ID != sa.ID {
		t.Errorf("an article assigned again moved to story %d", again.ID)
	}
	// The first article of a story to match a watch is notified; the second
	// is recorded but not notified.
	r1, n1, _ := s.RecordMatches(a, sa.ID, []Match{{Watch: "storm"}}, now)
	r2, n2, _ := s.RecordMatches(b, sa.ID, []Match{{Watch: "storm"}, {Watch: "brittany"}}, now)
	if len(r1) != 1 || len(n1) != 1 || len(r2) != 2 || len(n2) != 1 || n2[0].Watch != "brittany" {
		t.Fatalf("recorded %v, notified %v; then recorded %v, notified %v", r1, n1, r2, n2)
	}
	if w, _ := s.ArticleWatches([]uint{b.ID}); len(w[b.ID]) != 2 {
		t.Errorf("b's recorded watches %v", w[b.ID])
	}
}

func TestStoryTimesOutsideUTC(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("UTC-5", -5*3600)
	t.Cleanup(func() { time.Local = old })
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	pub := now.Add(-3 * time.Hour)
	a, _ := s.SaveArticle(&newspaper.Article{URL: "https://a.com/1", Title: "Storm floods coastal towns in Brittany", Text: "x", PublishDate: pub})
	b, _ := s.SaveArticle(&newspaper.Article{URL: "https://b.com/2", Title: "Storm floods coastal towns across Brittany", Text: "x"})
	if _, err := s.AssignStory(a, now); err != nil {
		t.Fatal(err)
	}
	st, err := s.AssignStory(b, now)
	if err != nil {
		t.Fatal(err)
	}
	if d := st.FirstSeen.Sub(pub); d < -time.Second || d > time.Second {
		t.Errorf("first seen %v, want %v", st.FirstSeen, pub)
	}
	if d := st.LastSeen.Sub(now); d < -time.Minute || d > time.Minute {
		t.Errorf("last seen %v, want about %v", st.LastSeen, now)
	}
}

func TestSaveStoryMerges(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var arts []Article
	for i, title := range []string{"Storm floods coastal towns in Brittany", "Storm floods coastal towns across Brittany", "Brittany clean-up begins after the storm"} {
		a, _ := s.SaveArticle(&newspaper.Article{URL: "https://s" + string(rune('a'+i)) + ".com/x", Title: title, Text: title})
		arts = append(arts, *a)
	}
	first, _ := s.AssignStory(&arts[0], now)
	s.AssignStory(&arts[1], now)
	third, _ := s.AssignStory(&arts[2], now)
	if first.ID == third.ID {
		t.Fatal("setup: the third article joined the first story by title")
	}
	if _, _, err := s.RecordMatches(&arts[2], third.ID, []Match{{Watch: "storm"}}, now); err != nil {
		t.Fatal(err)
	}
	// A writer groups all three: the story holding two of them is kept,
	// the third's story is left empty and deleted, its match follows.
	st := &Story{Title: "Storm in Brittany", Body: "…"}
	if err := s.SaveStory(st, arts); err != nil {
		t.Fatal(err)
	}
	if st.ID != first.ID || st.Sources != 3 || st.Matches != 1 {
		t.Errorf("merged story %+v, want id %d with 3 sources and 1 match", st, first.ID)
	}
	if _, err := s.GetStory(third.ID); !errors.Is(err, ErrStoryNotFound) {
		t.Errorf("emptied story still there: %v", err)
	}
	if got, _ := s.AssignStory(&arts[2], now); got.ID != first.ID {
		t.Errorf("third article is in story %d", got.ID)
	}
}

func TestResavedArticleRefreshesStory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.SaveArticle(&newspaper.Article{URL: "https://a.com/1", Title: "Bridge closes for repairs", Text: "one"})
	st, err := s.AssignStory(a, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if st.Words != 1 {
		t.Fatalf("words %d", st.Words)
	}
	pub := time.Now().Add(-24 * time.Hour).UTC().Truncate(time.Second)
	a, _ = s.SaveArticle(&newspaper.Article{URL: "https://a.com/1", Title: "Bridge closes for repairs", Text: "one two three four five", PublishDate: pub})
	st, err = s.AssignStory(a, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if st.Words != 5 || !st.FirstSeen.Equal(pub) {
		t.Errorf("after re-save: words %d, first seen %v (want %v)", st.Words, st.FirstSeen, pub)
	}

	// Writing a summary over it keeps its creation time and metrics.
	created := st.CreatedAt
	w := &Story{Title: "Bridge shut", Body: "The bridge is shut.", Model: "m", Unsupported: []string{"9"}}
	if err := s.SaveStory(w, []Article{*a}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetStory(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w.ID != st.ID || !got.CreatedAt.Equal(created) || got.Words != 5 || got.Body != "The bridge is shut." || len(got.Unsupported) != 1 {
		t.Errorf("after SaveStory: %+v", got)
	}
}

// The in-memory index groups as the query did, follows a deleted story,
// and an article from days ago still finds its day's story by query.
func TestStoryIndex(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	save := func(u, title string, pub *time.Time) *Article {
		na := &newspaper.Article{URL: u, Title: title, Text: title}
		if pub != nil {
			na.PublishDate = *pub
		}
		a, err := s.SaveArticle(na)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	s1, _ := s.AssignStory(save("https://a.com/1", "Wildfire forces evacuation near Marseille", nil), now)
	s2, _ := s.AssignStory(save("https://b.com/1", "Wildfire forces evacuation of towns near Marseille", nil), now)
	if s1.ID != s2.ID || s.sidx == nil {
		t.Fatalf("stories %d %d, index %v", s1.ID, s2.ID, s.sidx != nil)
	}
	if err := s.DeleteStory(s1.ID); err != nil {
		t.Fatal(err)
	}
	if s.sidx != nil {
		t.Fatal("the index outlived a deleted story")
	}
	s3, _ := s.AssignStory(save("https://c.com/1", "Wildfire forces evacuation near Marseille again", nil), now)
	if s3.ID == s1.ID || s3.Sources != 1 {
		t.Errorf("joined the deleted story: %+v", s3)
	}
	old := now.Add(-5 * 24 * time.Hour)
	o1, _ := s.AssignStory(save("https://d.com/1", "Parliament passes the budget bill late", &old), now)
	o2, _ := s.AssignStory(save("https://e.com/1", "Parliament passes the budget bill", &old), now)
	if o1.ID != o2.ID {
		t.Errorf("backfilled articles of one day: stories %d and %d", o1.ID, o2.ID)
	}
}

func BenchmarkAssignStory(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "n.db"))
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	var arts []*Article
	for i := range 3000 {
		a, err := s.SaveArticle(&newspaper.Article{URL: fmt.Sprintf("https://s%d.com/%d", i%50, i),
			Title: fmt.Sprintf("Event number %d happens somewhere word%d word%d", i, i%97, i%89)})
		if err != nil {
			b.Fatal(err)
		}
		arts = append(arts, a)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.AssignStory(arts[i%len(arts)], now); err != nil {
			b.Fatal(err)
		}
	}
}
