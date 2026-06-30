// SPDX-License-Identifier: MIT

package nlp

import (
	"strings"
	"testing"
)

const sample = `The transit plan will expand bus and rail service across the city.
The council approved the transit budget after a long debate about the city budget.
Supporters said the transit plan would reduce traffic in the city.`

func TestKeywords(t *testing.T) {
	kws := Keywords("City Transit Plan", sample, "en", 5)
	if len(kws) == 0 {
		t.Fatal("no keywords")
	}
	// "transit" and "city" recur and should rank near the top.
	joined := strings.Join(kws, " ")
	for _, want := range []string{"transit", "city"} {
		if !strings.Contains(joined, want) {
			t.Errorf("keywords %v missing %q", kws, want)
		}
	}
	// Stopwords must never appear.
	for _, kw := range kws {
		if kw == "the" || kw == "and" || kw == "will" {
			t.Errorf("stopword leaked into keywords: %q", kw)
		}
	}
}

func TestSummarize(t *testing.T) {
	out := Summarize("City Transit Plan", sample, "en", 1)
	if out == "" {
		t.Fatal("empty summary")
	}
	if got := len(SplitSentences(out)); got != 1 {
		t.Errorf("summary has %d sentences, want 1", got)
	}
}

func TestSplitSentences(t *testing.T) {
	got := SplitSentences("One. Two! Three? Four")
	if len(got) != 4 {
		t.Errorf("got %d sentences: %v", len(got), got)
	}
}

func TestEntities(t *testing.T) {
	text := "Mayor Patricia Gonzalez praised the plan. The Riverside Coalition agreed. " +
		"Michael Chen spoke in London."
	ents := Entities(text, "en")

	types := map[string]string{}
	for _, e := range ents {
		types[e.Text] = e.Type
	}
	if types["Patricia Gonzalez"] != TypePerson && types["Mayor Patricia Gonzalez"] != TypePerson {
		t.Errorf("expected a PERSON for Gonzalez, got %v", ents)
	}
	if types["Riverside Coalition"] != TypeOrg {
		t.Errorf("expected ORG for Coalition, got %v", ents)
	}
	if types["London"] != TypeLocation {
		t.Errorf("expected LOCATION for London, got %v", ents)
	}
}
