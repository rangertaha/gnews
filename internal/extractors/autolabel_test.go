// SPDX-License-Identifier: MIT

package extractors

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

func autoPage(t *testing.T, body string, paras []string) BodyContext {
	t.Helper()
	ld, _ := json.Marshal(map[string]any{"@type": "NewsArticle", "headline": "H", "articleBody": body})
	var b strings.Builder
	fmt.Fprintf(&b, `<html><head><script type="application/ld+json">%s</script></head><body>`, ld)
	b.WriteString(`<nav><a href="/">Home</a> <a href="/world">World news and more</a></nav><h1>H</h1><button>Share</button><article>`)
	for _, p := range paras {
		fmt.Fprintf(&b, "<p>%s</p>", p)
	}
	b.WriteString(`</article><footer>Copyright the paper, all rights reserved, contact us for more information</footer></body></html>`)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if got := JSONLDBody(doc); got != strings.TrimSpace(body) {
		t.Fatalf("articleBody = %q", got)
	}
	return NewBodyContext(doc, stopwords.For("en"), Options{MinWordCount: 30, MinSentenceLength: 3})
}

func TestAutoLabel(t *testing.T) {
	var paras []string
	for i := range 8 {
		paras = append(paras, fmt.Sprintf("Paragraph %d says the council voted on the harbour plan after a long debate about costs, ferries, buses and the people who ride them every day.", i))
	}
	body := strings.Join(paras, "\n")

	c := autoPage(t, body, paras)
	label, blocks, ok := AutoLabel(c, body)
	if !ok || len(blocks) != len(paras) {
		t.Fatalf("ok=%v blocks=%v", ok, blocks)
	}
	for _, i := range blocks {
		if !strings.HasPrefix(c.Blocks[i].Text, "Paragraph") {
			t.Errorf("block %d %q labelled as body", i, c.Blocks[i].Text)
		}
	}
	if strings.Contains(label, "Copyright") || strings.Contains(label, "Share") {
		t.Errorf("label has page furniture: %q", label)
	}

	// A teaser articleBody is not a label.
	if _, _, ok := AutoLabel(c, paras[0]); ok {
		t.Error("short articleBody accepted")
	}
	// Nor is one whose text is mostly not on the page.
	c = autoPage(t, body, paras[:3])
	if _, _, ok := AutoLabel(c, body); ok {
		t.Error("articleBody missing from the page accepted")
	}
}
