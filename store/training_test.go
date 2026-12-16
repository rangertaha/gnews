// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestTrainingPages(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	html := "<html><body><p>Some article text.</p></body></html>"
	if err := st.KeepTrainingPage("https://a.example/1", "en", "sample", html, "Some article text.", 2); err != nil {
		t.Fatal(err)
	}
	_ = st.KeepTrainingPage("https://a.example/1", "en", "sample", html, "", 2) // kept already: no-op
	if err := st.KeepTrainingPage("https://a.example/2", "en", "not_article", html, "", 2); err != nil {
		t.Fatal(err)
	}
	if err := st.KeepTrainingPage("https://a.example/3", "en", "sample", html, "", 2); !errors.Is(err, ErrTrainingFull) {
		t.Errorf("third page: %v, want ErrTrainingFull", err)
	}
	pages, _ := st.TrainingPages(false, 0)
	if len(pages) != 2 {
		t.Fatalf("unlabelled = %d", len(pages))
	}
	if h, err := pages[0].HTML(); err != nil || h != html {
		t.Errorf("html = %q %v", h, err)
	}
	if err := st.LabelTrainingPage(pages[0].ID, "Some article text.", false, "claude", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.LabelTrainingPage(999, "", true, "x", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown page: %v", err)
	}
	l, u, _ := st.TrainingCounts()
	if l != 1 || u != 1 {
		t.Errorf("counts = %d labelled, %d unlabelled", l, u)
	}
	// Labelling one frees room for another.
	if err := st.KeepTrainingPage("https://a.example/3", "en", "sample", html, "", 2); err != nil {
		t.Errorf("after labelling: %v", err)
	}
	labeled, _ := st.TrainingPages(true, 0)
	if len(labeled) != 1 || !labeled[0].Labeled() || labeled[0].LabeledBy != "claude" {
		t.Errorf("labelled = %+v", labeled)
	}
}
