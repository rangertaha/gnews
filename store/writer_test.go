// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	newspaper "github.com/rangertaha/gnews"
)

// Writes from many goroutines are committed in groups; one that fails
// undoes only its own changes, and the others in its group are kept.
func TestGroupCommit(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	boom := errors.New("boom")
	var wg sync.WaitGroup
	errs := make([]error, 300)
	for i := range errs {
		wg.Go(func() {
			if i%10 == 0 { // writes a row, then fails: the row must go
				errs[i] = s.write(func(tx *gorm.DB) error {
					if err := tx.Create(&FetchFailure{URL: fmt.Sprintf("https://bad.example/%d", i), Attempts: 1}).Error; err != nil {
						return err
					}
					return boom
				})
				return
			}
			errs[i] = s.RecordFailure(&FetchFailure{URL: fmt.Sprintf("https://w.example/%d", i), Attempts: 1})
		})
	}
	wg.Wait()
	for i, err := range errs {
		if (i%10 == 0) != errors.Is(err, boom) || (i%10 != 0 && err != nil) {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	var good, bad int64
	s.db.Model(&FetchFailure{}).Where("url LIKE 'https://w.example/%'").Count(&good)
	s.db.Model(&FetchFailure{}).Where("url LIKE 'https://bad.example/%'").Count(&bad)
	if good != 270 || bad != 0 {
		t.Errorf("kept %d good, %d failed rows", good, bad)
	}
	// A panicking write is its caller's error; the writer goes on.
	if err := s.write(func(*gorm.DB) error { panic("no") }); err == nil {
		t.Error("panic not reported")
	}
	if err := s.BlockHost("b.example", "x", time.Now().Add(time.Hour)); err != nil {
		t.Errorf("after a panic: %v", err)
	}
}

// Close waits for the writer, and later writes fail instead of hanging.
func TestWriteAfterClose(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.RecordFailure(&FetchFailure{URL: "https://c.example/"}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("write after close succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("write after close hangs")
	}
}

// Articles assigned at the same time share writes and still make one
// story of one event.
func TestAssignStoriesTogether(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	var arts []*Article
	for i := range 40 {
		a, err := s.SaveArticle(&newspaper.Article{URL: fmt.Sprintf("https://s%d.example/a", i),
			Title: "Harbour bridge reopens after storm repairs", Text: "x"})
		if err != nil {
			t.Fatal(err)
		}
		arts = append(arts, a)
	}
	ids := make([]uint, len(arts))
	var wg sync.WaitGroup
	for i, a := range arts {
		wg.Go(func() {
			st, err := s.AssignStory(a, now)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = st.ID
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] || id == 0 {
			t.Fatalf("stories %v, want one", ids)
		}
	}
	st, err := s.GetStory(ids[0])
	if err != nil || st.Sites != 40 {
		t.Errorf("story %+v, %v", st, err)
	}
}
