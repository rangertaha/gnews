// SPDX-License-Identifier: MIT

// Command evalbody scores body models on labelled pages, with the token
// F1 the competition arena uses (lower-cased \w+ tokens, bag of words), so
// a model trained from a crawl ships only if it beats the shipped one on
// pages it never saw.
//
//	go run ./tools/evalbody -manifest pages.jsonl shipped a.model b.model
//
// "shipped" names the model embedded in the binary. The manifest is
// trainbody's: one {"file", "url", "gold", "lang"} object per line.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"

	newspaper "github.com/rangertaha/gnews"
)

type page struct {
	File string `json:"file"`
	URL  string `json:"url"`
	Gold string `json:"gold"`
	Lang string `json:"lang"`
}

var word = regexp.MustCompile(`[\p{L}\p{N}_]+`)

// f1 is the bag-of-words F1 of pred against gold.
func f1(pred, gold string) (p, r, f float64) {
	count := func(s string) map[string]int {
		m := map[string]int{}
		for _, w := range word.FindAllString(strings.ToLower(s), -1) {
			m[w]++
		}
		return m
	}
	pc, gc := count(pred), count(gold)
	np, ng, common := 0, 0, 0
	for w, n := range pc {
		np += n
		common += min(n, gc[w])
	}
	for _, n := range gc {
		ng += n
	}
	if np == 0 || ng == 0 {
		if np == ng {
			return 1, 1, 1
		}
		return 0, 0, 0
	}
	if common == 0 {
		return 0, 0, 0
	}
	p, r = float64(common)/float64(np), float64(common)/float64(ng)
	return p, r, 2 * p * r / (p + r)
}

func main() {
	manifest := flag.String("manifest", "", "JSONL of labelled pages")
	flag.Parse()
	if *manifest == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: evalbody -manifest pages.jsonl shipped|MODEL...")
		os.Exit(2)
	}
	pages, err := readManifest(*manifest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%-40s %6s %6s %6s  %s\n", "model", "F1", "prec", "recall", "pages")
	for _, name := range flag.Args() {
		cfg := newspaper.DefaultConfig()
		if name != "shipped" {
			data, err := os.ReadFile(name)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			if cfg.ContentExtractor, err = newspaper.LearnedExtractor(data); err != nil {
				fmt.Fprintln(os.Stderr, name+":", err)
				os.Exit(1)
			}
		}
		var sp, sr, sf float64
		for _, pg := range pages {
			html, err := os.ReadFile(pg.File)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			a := newspaper.NewArticleWithConfig(pg.URL, cfg)
			a.SetHTML(string(html))
			text := ""
			if a.Parse() == nil {
				text = a.Text
			}
			p, r, f := f1(text, pg.Gold)
			sp, sr, sf = sp+p, sr+r, sf+f
		}
		n := float64(len(pages))
		fmt.Printf("%-40s %6.3f %6.3f %6.3f  %d\n", name, sf/n, sp/n, sr/n, len(pages))
	}
}

func readManifest(path string) ([]page, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var pages []page
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var p page
		if err := json.Unmarshal(sc.Bytes(), &p); err != nil {
			return nil, err
		}
		pages = append(pages, p)
	}
	return pages, sc.Err()
}
