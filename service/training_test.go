// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	newspaper "github.com/rangertaha/gnews"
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
	// Fifteen sites, three of them held out.
	var hosts []string
	held := 0
	for i := 0; len(hosts) < 15; i++ {
		h := fmt.Sprintf("https://site%d.example/", i)
		if heldOut(h) {
			if held == 3 {
				continue
			}
			held++
		} else if len(hosts)-held == 12 {
			continue
		}
		hosts = append(hosts, h)
	}
	for i, f := range files[:15] {
		html, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.KeepTrainingPage(hosts[i]+filepath.Base(f), "", "sample", string(html), "", 100); err != nil {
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
	if res.Labeled != 15 || res.Holdout != 3 || res.Train != 12 {
		t.Errorf("split = %+v", res)
	}
	if !res.Accepted || res.F1 < res.ShippedF1 || s.extractor() == nil {
		t.Fatalf("not accepted: %+v", res)
	}
	// A restarted service uses the retrained model.
	s2 := New(s.conf(), st, nil, nil)
	if s2.extractor() == nil || s2.bodyInfo.labels != 15 {
		t.Errorf("retrained model not reloaded: %+v", s2.bodyInfo)
	}
	// Nothing new labelled: the schedule does not retrain.
	before := s.bodyInfo.at
	s.retrainIfNew(false)
	if s.bodyInfo.at != before {
		t.Error("retrained without new labels")
	}
}

func TestHeldOutBySite(t *testing.T) {
	if heldOut("https://www.a.example/1") != heldOut("https://a.example/2/x") {
		t.Error("pages of one site split between training and held out")
	}
	n := 0
	for i := range 200 {
		if heldOut(fmt.Sprintf("https://site%d.example/a", i)) {
			n++
		}
	}
	if n < 20 || n > 60 {
		t.Errorf("%d of 200 sites held out, want about 40", n)
	}
}

func TestAutoLabelKeepsPages(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  []\ntraining: {auto: 1, retrain: 'off'}"))
	var paras []string
	for i := range 8 {
		paras = append(paras, fmt.Sprintf("Paragraph %d says the council voted on the harbour plan after a long debate about costs, ferries, buses and riders.", i))
	}
	ld, _ := json.Marshal(map[string]any{"@type": "NewsArticle", "articleBody": strings.Join(paras, " ")})
	html := `<html><head><script type="application/ld+json">` + string(ld) + `</script></head><body><nav>Home World</nav><p>` +
		strings.Join(paras, "</p><p>") + `</p></body></html>`
	for i := range 2 {
		a := newspaper.NewArticle(fmt.Sprintf("https://a.example/%d", i))
		a.HTML = html
		s.autoLabel(a)
	}
	pages, err := st.TrainingPages(true, 0)
	if err != nil || len(pages) != 1 {
		t.Fatalf("labelled pages = %d %v (cap 1)", len(pages), err)
	}
	if p := pages[0]; p.LabeledBy != "jsonld" || !strings.Contains(p.Label, "Paragraph 7") || strings.Contains(p.Label, "Home") {
		t.Errorf("page = %+v", p)
	}
}
