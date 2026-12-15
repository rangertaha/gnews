// SPDX-License-Identifier: MIT

package extractors

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

func density(t *testing.T, page string) string {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	return Density(doc, stopwords.For("en"), Options{MinWordCount: 10, MinSentenceLength: 3}).Text
}

const prose = "The committee said that it would review all of the evidence before it made any decision about the future of the program."

// A live blog or ranked list keeps its entries in <li> items, each with an
// inline link. The goose link score grows with the number of links, so the
// whole list must not be judged by it.
func TestDensityKeepsListOfProseItems(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><body><article><div class=body>")
	for i := 0; i < 4; i++ {
		b.WriteString("<p>" + prose + "</p>")
	}
	b.WriteString("<ul class=posts>")
	for i := 0; i < 20; i++ {
		b.WriteString(`<li><h2>Update</h2><p>Later in the day <a href="/x">the city officials</a> said that they were still waiting for the results and that more news would come.</p></li>`)
	}
	b.WriteString("</ul></div></article></body></html>")

	text := density(t, b.String())
	if got := strings.Count(text, "still waiting for the results"); got != 20 {
		t.Fatalf("kept %d of 20 list entries:\n%s", got, text)
	}
}

func TestDensityKeepsLinkListOut(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><body><article><div class=body>")
	for i := 0; i < 4; i++ {
		b.WriteString("<p>" + prose + "</p>")
	}
	b.WriteString("<ul>")
	for i := 0; i < 6; i++ {
		b.WriteString(`<li><p><a href="/a">Read the other story about the vote in the city</a></p></li>`)
	}
	b.WriteString("</ul></div></article></body></html>")

	if text := density(t, b.String()); strings.Contains(text, "Read the other story") {
		t.Fatalf("link list leaked into the body:\n%s", text)
	}
}

func TestDensitySeparatesBrLines(t *testing.T) {
	page := "<html><body><div>" + strings.Repeat("<p>"+prose+"</p>", 3) +
		"<p>" + prose + "<br>Second line of the same paragraph is here.</p></div></body></html>"
	text := density(t, page)
	if strings.Contains(text, "program.Second") {
		t.Fatalf("<br> glued words together:\n%s", text)
	}
	if !strings.Contains(text, "program. Second line") {
		t.Fatalf("missing br-separated line:\n%s", text)
	}
}
