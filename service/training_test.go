// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTrainBody(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  []"))
	res, err := s.TrainBody(context.Background())
	if err != nil || res.Accepted || res.Labeled != 0 {
		t.Fatalf("no labels: %+v %v", res, err)
	}

	files, _ := filepath.Glob("../e2e/compare/testdata/*.html")
	if len(files) < 12 {
		t.Skipf("only %d fixtures", len(files))
	}
	for i, f := range files[:15] {
		html, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.KeepTrainingPage("https://fixture.example/"+filepath.Base(f), "", "sample", string(html), "", 100); err != nil {
			t.Fatal(err)
		}
		pages, _ := st.TrainingPages(false, 1)
		blocks, err := s.TrainingBlocks(&pages[0])
		if err != nil {
			t.Fatal(err)
		}
		// Label the blocks the extractor keeps; label one page as no article.
		var body []int
		for _, b := range blocks {
			if b.Extracted {
				body = append(body, b.Index)
			}
		}
		if i == 3 || len(body) == 0 {
			_, err = s.LabelPage(pages[0].ID, nil, true, "test")
		} else {
			_, err = s.LabelPage(pages[0].ID, body, false, "test")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	res, err = s.TrainBody(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Labeled != 15 || res.Holdout < 2 || res.Train+res.Holdout != 15 {
		t.Errorf("split = %+v", res)
	}
	if !res.Accepted || res.F1 < res.ShippedF1 || s.extractor() == nil {
		t.Fatalf("not accepted: %+v", res)
	}
	// A restarted service uses the retrained model.
	s2 := New(s.cfg, st, nil, nil)
	if s2.extractor() == nil || s2.bodyInfo.labels != 15 {
		t.Errorf("retrained model not reloaded: %+v", s2.bodyInfo)
	}
	// Nothing new labelled: the schedule does not retrain.
	before := s.bodyInfo.at
	s.retrainIfNew()
	if s.bodyInfo.at != before {
		t.Error("retrained without new labels")
	}
}
