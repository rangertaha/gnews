// SPDX-License-Identifier: MIT

package newspaper

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDateParsingEdgeCases(t *testing.T) {
	head := func(h string) string { return "<html><head>" + h + "</head><body><p>x</p></body></html>" }
	cases := []struct{ url, html, want string }{
		// Unix timestamps are UTC whatever the machine's zone.
		{"https://x.example/a", head(`<meta property="article:published_time" content="1734220800">`), "2024-12-15T00:00:00Z"},
		// dd.mm.yyyy is day-first.
		{"https://x.example/a", head(`<meta name="date" content="14.12.2026">`), "2026-12-14T00:00:00Z"},
		// Placeholder dates are rejected; the next candidate wins.
		{"https://x.example/2026/01/02/a", head(`<meta property="article:published_time" content="2099-01-01T00:00:00Z">`), "2026-01-02T00:00:00Z"},
		{"https://x.example/a", head(`<meta property="article:published_time" content="0001-01-01T00:00:00Z">`), ""},
		// A written-out dateline, day precision.
		{"https://x.example/a", `<html><body><p class="date">Published December 14, 2026 at 3:45 pm ET</p></body></html>`, "2026-12-14T00:00:00Z"},
		{"https://x.example/a", `<html><body><span class="dateline">Mon 1st December 2025</span></body></html>`, "2025-12-01T00:00:00Z"},
	}
	for _, c := range cases {
		a, err := ParseArticle(c.url, c.html, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if !a.PublishDate.IsZero() {
			got = a.PublishDate.Format(time.RFC3339)
		}
		if got != c.want {
			t.Errorf("%s %.60s: got %q, want %q", c.url, c.html, got, c.want)
		}
	}
}

func TestNLPAbbreviationsAndEntities(t *testing.T) {
	a := NewArticle("https://x.example/a")
	a.SetHTML("<html><head><title>Talks</title></head><body></body></html>")
	if err := a.Parse(); err != nil {
		t.Fatal(err)
	}
	a.Text = "Dr. Smith met Mr. Jones at 3 p.m. on Jan. 5. They talked about the U.S. economy. It was long. " +
		"The end came at 5 p.m. The next day was quiet. " + strings.Repeat("x", 5000)
	if err := a.NLP(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(a.Summary, "Dr. Smith met Mr. Jones at 3 p.m. on Jan. 5.") {
		t.Errorf("summary split an abbreviation: %q", a.Summary)
	}
	got := map[string]string{}
	for _, e := range a.Entities {
		got[e.Text] = e.Type
	}
	want := map[string]string{"Smith": "PERSON", "Jones": "PERSON", "U.S.": "LOCATION"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entities = %v, want %v", got, want)
	}
	for _, k := range a.Keywords {
		if len(k) > 40 || k == "jan" {
			t.Errorf("bad keyword %q", k)
		}
	}
}

func TestHeadMatterTrimmed(t *testing.T) {
	text := "City Council Approves Plan\n\nBy Jane Reporter | March 14\n\nThe council voted.\n\nBy the end, all agreed."
	got := trimHeadMatter(text, "City Council Approves Plan", []string{"Jane Reporter"})
	if got != "The council voted.\n\nBy the end, all agreed." {
		t.Errorf("got %q", got)
	}
	// Body text that merely mentions the author is kept.
	body := "Jane Reporter, who covered the story for a decade and more, retired today after a long career in news."
	if got := trimHeadMatter(body, "T", []string{"Jane Reporter"}); got != body {
		t.Errorf("trimmed a body paragraph: %q", got)
	}
}

// Page furniture around the body, from an audit of saved articles.
func TestBodyMatterTrimmed(t *testing.T) {
	body := "The first paragraph of the story says what happened in the town today.\n\n" +
		"The second paragraph gives the details that readers need to follow it."
	for name, c := range map[string]struct{ in, title string }{
		"menu and kicker": {"Sport\n\nEconomy\n\nMiscellaneous\n\nNekrolog: Storm in the town\n\n" + body, "Storm in the town"},
		"section, title":  {"Fotball\n\nMjøndalen IF\n\nStorm in the town\n\n" + body, "Storm in the town"},
		"dateline":        {"The first paragraph of the story says what happened in the town today.\n\nPublisert: 16.12.2026 19:30\n\nAv Odd Inge Skjævesland\n\nThe second paragraph gives the details that readers need to follow it.", "T"},
		"arabic byline":   {"بقلم: عصام كاظم\n\n" + body, "T"},
		"tags":            {body + "\n\nEuropean Union\n\nKaja Kallas\n\noccupied Jerusalem", "T"},
		"read also":       {body + "\n\nLes hele saken med abonnement\n\nLes også\n\n60 personer forteller fra innsiden av norske topprestauranter.", "T"},
		"before you go":   {body + "\n\nAntes de que te vayas: Paro en la UAS: trabajadores toman planteles en Sinaloa", "T"},
		"promos": {"If you want more Action Network content, be sure to add us as a preferred source on Google.\n\n" + body +
			"\n\nPersonnalisez votre actualité en ajoutant vos villes et médias en favori avec Mon Actu.", "T"},
	} {
		if got := trimTailMatter(trimHeadMatter(c.in, c.title, nil)); got != body {
			t.Errorf("%s: got %q", name, got)
		}
	}
	// A body ending in a short line with punctuation, or naming "related"
	// things in prose, is kept whole.
	keep := body + "\n\nRelated companies in the region have filed similar complaints with the court this year.\n\nThank you."
	if got := trimTailMatter(trimHeadMatter(keep, "T", nil)); got != keep {
		t.Errorf("trimmed a real body: %q", got)
	}
}
