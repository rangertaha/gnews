// SPDX-License-Identifier: MIT

// Command trainbody trains the extractor's body model from labelled pages
// and reports, by cross-validation, how it compares with the density
// heuristic.
//
//	go run ./tools/trainbody -manifest pages.jsonl -out internal/learn/body.model
//
// The manifest has one JSON object per line: {"file": "page.html", "url":
// "https://…", "gold": "the article's text", "lang": "en"}.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/extractors"
	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/internal/stopwords"
)

type page struct {
	File string `json:"file"`
	URL  string `json:"url"`
	Gold string `json:"gold"`
	Lang string `json:"lang"`

	ctx    extractors.BodyContext
	labels []float64
	feats  []learn.Features
}

var report = flag.Float64("threshold", 0.6, "threshold for the per-dataset report")

func group(file string) string {
	switch {
	case strings.Contains(file, "/aeb-"):
		return "scrapinghub"
	case strings.Contains(file, "dragnet"):
		return "dragnet"
	}
	return "fixtures"
}

var smooth = flag.Float64("smooth", 0, "weight of each neighbour's score in a block's (0 to 0.5)")

var word = regexp.MustCompile(`[\p{L}\p{N}_]+`)

func tokens(s string) []string { return word.FindAllString(strings.ToLower(s), -1) }

func f1(pred, gold string) float64 {
	p, g := map[string]int{}, map[string]int{}
	np, ng := 0, 0
	for _, t := range tokens(pred) {
		p[t]++
		np++
	}
	for _, t := range tokens(gold) {
		g[t]++
		ng++
	}
	if np == 0 || ng == 0 {
		if np == ng {
			return 1
		}
		return 0
	}
	common := 0
	for t, c := range p {
		common += min(c, g[t])
	}
	if common == 0 {
		return 0
	}
	pr, rc := float64(common)/float64(np), float64(common)/float64(ng)
	return 2 * pr * rc / (pr + rc)
}

func main() {
	manifest := flag.String("manifest", "", "JSONL of labelled pages")
	out := flag.String("out", "", "write the model trained on every page here")
	epochs := flag.Int("epochs", 6, "passes over the training pages")
	folds := flag.Int("folds", 5, "cross-validation folds")
	flag.Parse()
	pages := load(*manifest)
	log.Printf("%d pages", len(pages))

	thresholds := []float64{0.3, 0.4, 0.5, 0.6, 0.7}
	dens := 0.0
	learned := make([]float64, len(thresholds))
	groupDens, groupModel, groupN := map[string]float64{}, map[string]float64{}, map[string]float64{}
	combos := []struct{ add, drop float64 }{{0.6, 0}, {0.7, 0}, {0.75, 0}, {0.8, 0}, {0.85, 0}, {0.8, 0.02}}
	comboScore := make([]map[string]float64, len(combos))
	for i := range combos {
		comboScore[i] = map[string]float64{}
	}
	for k := range *folds {
		var train, test []*page
		for i, p := range pages {
			if i%*folds == k {
				test = append(test, p)
			} else {
				train = append(train, p)
			}
		}
		m := fit(train, *epochs, uint64(k))
		for _, p := range test {
			dens += f1(p.ctx.Density.Text, p.Gold)
			for ti, t := range thresholds {
				learned[ti] += f1(selectText(m, p, t), p.Gold)
			}
			g := group(p.File)
			groupN[g]++
			groupDens[g] += f1(p.ctx.Density.Text, p.Gold)
			groupModel[g] += f1(selectText(m, p, *report), p.Gold)
			for ci, c := range combos {
				comboScore[ci][g] += f1(combine(m, p, c.add, c.drop), p.Gold)
			}
		}
	}
	oracle := 0.0
	for _, p := range pages {
		var parts []string
		for i, y := range p.labels {
			if y == 1 {
				parts = append(parts, p.ctx.Blocks[i].Text)
			}
		}
		oracle += f1(strings.Join(parts, "\n\n"), p.Gold)
	}
	n := float64(len(pages))
	fmt.Printf("  oracle (right blocks) %.4f\n", oracle/n)
	fmt.Printf("cross-validated text F1 over %d pages (%d folds)\n", len(pages), *folds)
	fmt.Printf("  density heuristic   %.4f\n", dens/n)
	for ti, t := range thresholds {
		fmt.Printf("  body model @%.1f     %.4f\n", t, learned[ti]/n)
	}
	for g, c := range groupN {
		fmt.Printf("  %-10s %3.0f pages: density %.4f, model @%.1f %.4f\n", g, c, groupDens[g]/c, *report, groupModel[g]/c)
	}
	for ci, c := range combos {
		tot := 0.0
		line := ""
		for _, g := range []string{"scrapinghub", "dragnet", "fixtures"} {
			tot += comboScore[ci][g]
			line += fmt.Sprintf(" %s %.4f", g, comboScore[ci][g]/groupN[g])
		}
		fmt.Printf("  density + model>=%.2f - model<%.2f: all %.4f |%s\n", c.add, c.drop, tot/n, line)
	}
	if *out != "" {
		m := fit(pages, *epochs, 99)
		b, _ := m.MarshalBinary()
		if err := os.WriteFile(*out, b, 0o644); err != nil {
			log.Fatal(err)
		}
		log.Printf("wrote %s (%d bytes, %d examples)", *out, len(b), m.Examples())
	}
}

func selectText(m *learn.Model, p *page, t float64) string {
	probs := make([]float64, len(p.feats))
	for i, f := range p.feats {
		probs[i] = m.Score(f)
	}
	probs = extractors.Smooth(probs, *smooth)
	var parts []string
	for i, pr := range probs {
		if pr >= t {
			parts = append(parts, p.ctx.Blocks[i].Text)
		}
	}
	if len(parts) == 0 {
		return p.ctx.Density.Text
	}
	return strings.Join(parts, "\n\n")
}

func fit(pages []*page, epochs int, seed uint64) *learn.Model {
	type ex struct {
		f learn.Features
		y float64
	}
	var all []ex
	for _, p := range pages {
		for i, f := range p.feats {
			all = append(all, ex{f, p.labels[i]})
		}
	}
	r := rand.New(rand.NewPCG(seed, 11))
	m := learn.NewModel()
	for range epochs {
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		for _, e := range all {
			m.Learn(e.f, e.y)
		}
	}
	return m
}

func load(path string) []*page {
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var pages []*page
	for sc.Scan() {
		var p page
		if err := json.Unmarshal(sc.Bytes(), &p); err != nil {
			log.Fatal(err)
		}
		h, err := os.Open(p.File)
		if err != nil {
			log.Fatal(err)
		}
		doc, err := goquery.NewDocumentFromReader(h)
		_ = h.Close()
		if err != nil {
			log.Printf("%s: %v", p.File, err)
			continue
		}
		lang := p.Lang
		if lang == "" {
			lang = strings.ToLower(doc.Find("html").AttrOr("lang", "en"))
			if i := strings.IndexAny(lang, "-_"); i > 0 {
				lang = lang[:i]
			}
		}
		set := stopwords.For(lang)
		p.ctx = extractors.NewBodyContext(doc, set, extractors.Options{MinWordCount: 30, MinSentenceLength: 3}) // newspaper.DefaultConfig's
		gold := map[string]bool{}
		for _, t := range tokens(p.Gold) {
			gold[t] = true
		}
		for i, b := range p.ctx.Blocks {
			ts := tokens(b.Text)
			in := 0
			for _, t := range ts {
				if gold[t] {
					in++
				}
			}
			y := 0.0
			if len(ts) > 0 && float64(in)/float64(len(ts)) >= 0.7 {
				y = 1
			}
			p.labels = append(p.labels, y)
			p.feats = append(p.feats, extractors.BlockFeatures(p.ctx, i))
		}
		pages = append(pages, &p)
	}
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}
	return pages
}

// combine keeps the density heuristic's blocks unless the model scores them
// under drop, and adds the blocks it left out that the model scores at add
// or more.
func combine(m *learn.Model, p *page, add, drop float64) string {
	probs := make([]float64, len(p.feats))
	for i, f := range p.feats {
		probs[i] = m.Score(f)
	}
	probs = extractors.Smooth(probs, *smooth)
	var parts []string
	changed := false
	for i, pr := range probs {
		switch {
		case p.ctx.InText[i] && pr >= drop:
			parts = append(parts, p.ctx.Blocks[i].Text)
		case p.ctx.InText[i]:
			changed = true
		case pr >= add:
			parts = append(parts, p.ctx.Blocks[i].Text)
			changed = true
		}
	}
	if !changed || len(parts) == 0 {
		return p.ctx.Density.Text
	}
	return strings.Join(parts, "\n\n")
}
