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

// Names are trimmed of the words glued to them, page furniture is dropped,
// and events are typed.
func TestEntityCleaning(t *testing.T) {
	text := "However Trump said on Monday that talks would go on. Donald Trump met leaders in New York. " +
		"Reporters followed as the G20 Mr Trump arrived with Kristalina Georgieva. Photo: Getty Images. " +
		"Get ST app for the latest. Independent Membership offers new ideas. The Olympic Games begin soon in Paris."
	got := map[string]string{}
	for _, e := range Entities(text, "en") {
		got[e.Text] = e.Type
	}
	for _, want := range []string{"Trump", "Donald Trump", "New York", "Kristalina Georgieva", "Paris"} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	for _, bad := range []string{"However Trump", "G20 Mr Trump", "Getty Images", "Photo Getty Images", "ST", "Get ST", "Independent Membership", "York"} {
		if _, ok := got[bad]; ok {
			t.Errorf("kept %q: %v", bad, got)
		}
	}
	more := map[string]string{}
	for _, e := range Entities("Secretary of State Marco Rubio spoke. Donald Trump’s G20 plan was new. "+
		"Ships crossed the Red Sea near the Middle East. The Supreme Court ruled and the White House answered. "+
		"Kanye West sang in Los Angeles before the New Year. Le Monde reported it. The Department said nothing.", "en") {
		more[e.Text] = e.Type
	}
	for name, typ := range map[string]string{"Marco Rubio": TypePerson, "Donald Trump": TypePerson, "Red Sea": TypeLocation,
		"Middle East": TypeLocation, "Supreme Court": TypeOrg, "White House": TypeOrg, "Kanye West": TypePerson, "Le Monde": "", "Los Angeles": TypeLocation, "New Year": TypeEvent} {
		got, ok := more[name]
		if !ok || typ != "" && got != typ {
			t.Errorf("%q: %q (found %v), want %s in %v", name, got, ok, typ, more)
		}
	}
	for _, bad := range []string{"of State Marco Rubio", "Donald Trump’s", "Donald Trump’s G20", "Department", "Monde"} {
		if _, ok := more[bad]; ok {
			t.Errorf("kept %q: %v", bad, more)
		}
	}
	if got["Olympic Games"] != TypeEvent {
		t.Errorf("Olympic Games: %q, want EVENT (%v)", got["Olympic Games"], got)
	}
}

// Names listed with commas or set off by punctuation are separate names
// (cases from the live run: share bars and lists in article text).
func TestEntitiesEndAtPunctuation(t *testing.T) {
	text := "Comments on this story were republished on our Facebook, Instagram, and TikTok pages. " +
		"The Federal Reserve Bank of New York said rates would hold. Sports | Weather | Opinion."
	got := map[string]string{}
	for _, e := range Entities(text, "en") {
		got[e.Text] = e.Type
	}
	for _, bad := range []string{"Facebook Instagram", "Facebook Instagram TikTok", "Sports Weather"} {
		if _, ok := got[bad]; ok {
			t.Errorf("%q was taken as one name: %v", bad, got)
		}
	}
	for _, want := range []string{"Facebook", "Instagram", "TikTok", "Federal Reserve Bank of New York"} {
		if _, ok := got[want]; !ok {
			t.Errorf("%q missing: %v", want, got)
		}
	}
}
