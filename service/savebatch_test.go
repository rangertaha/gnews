// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"fmt"
	"sync"
	"testing"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// Saves made at once are written together, each gets its own row, and
// the same URL twice in a batch still saves.
func TestSaveBatch(t *testing.T) {
	s, _ := newTestService(t, testConfig(t, ""))
	var wg sync.WaitGroup
	ids := make([]uint, 40)
	errs := make([]error, 40)
	for i := range 40 {
		wg.Go(func() {
			u := fmt.Sprintf("https://batch.example/story-%d", i%38) // two repeat
			rec, err := s.saveArticle(context.Background(), &newspaper.Article{URL: u, Title: fmt.Sprintf("Story %d", i), Text: "Some text"})
			errs[i] = err
			if rec != nil {
				ids[i] = rec.ID
			}
		})
	}
	wg.Wait()
	for i := range 40 {
		if errs[i] != nil || ids[i] == 0 {
			t.Fatalf("save %d: id %d err %v", i, ids[i], errs[i])
		}
	}
	for i := range 38 {
		if i < 2 && ids[i] != ids[i+38] {
			t.Errorf("story-%d saved as %d and %d", i, ids[i], ids[i+38])
		}
	}
	if n, err := s.store.CountArticles(store.Query{}); err != nil || n != 38 {
		t.Errorf("%d articles (%v), want 38", n, err)
	}
}
