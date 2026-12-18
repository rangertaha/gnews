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
		"Kanye West said in Los Angeles before the New Year. Le Monde reported it. The Department said nothing.", "en") {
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

// Cases from the hourly Claude review of live entities: names typed
// PERSON for want of a cue, titles kept, words glued on.
func TestEntityTypesFromReview(t *testing.T) {
	got := map[string]string{}
	for _, e := range Entities("The plan came from Vertical Aerospace and the Clinton Township Public Library. "+
		"Coroner Tracey Fitzgibbon said the road was closed. A truck stopped on Maloney Rd near Fair St. "+
		"Officials in Estados Unidos agreed, and we heard from Scott Jennings CNN later. "+
		"The Hartford Courant reported that Carter Skalberg of Red Oak won. Ana Torres dijo que no.", "en") {
		got[e.Text] = e.Type
	}
	for name, typ := range map[string]string{
		"Vertical Aerospace": TypeOrg, "Clinton Township Public Library": TypeOrg, "Tracey Fitzgibbon": TypePerson,
		"Maloney Rd": TypeLocation, "Fair St": TypeLocation, "Estados Unidos": TypeLocation, "Scott Jennings": TypePerson,
		"Hartford Courant": TypeOrg, "Carter Skalberg": TypePerson, "Ana Torres": TypePerson,
	} {
		if got[name] != typ {
			t.Errorf("%q: %q, want %s (all: %v)", name, got[name], typ, got)
		}
	}
	for _, bad := range []string{"Coroner Tracey Fitzgibbon", "Scott Jennings CNN", "Carter Skalberg of Red Oak"} {
		if _, ok := got[bad]; ok {
			t.Errorf("kept %q", bad)
		}
	}
	de := map[string]string{}
	for _, e := range Entities("In den Bereichen Wasser und Energie sagte Justizminister Todd Blanche nichts. Die Erzählungen Glauben machen.", "de") {
		de[e.Text] = e.Type
	}
	for _, bad := range []string{"Bereichen Wasser", "Erzählungen Glauben", "Justizminister Todd Blanche"} {
		if _, ok := de[bad]; ok {
			t.Errorf("de: kept %q: %v", bad, de)
		}
	}
	if de["Todd Blanche"] != TypePerson {
		t.Errorf("de: Todd Blanche %q: %v", de["Todd Blanche"], de)
	}
}

// Given names match whatever their accents: the list has josé and andrés.
func TestGivenNameAccents(t *testing.T) {
	for _, w := range []string{"José", "Jose", "ANDRÉS", "Donald"} {
		if !isGivenName(w) {
			t.Errorf("%s is not a given name", w)
		}
	}
	if isGivenName("Bereichen") {
		t.Error("Bereichen is a given name")
	}
}
