// SPDX-License-Identifier: MIT

package newspaper

import (
	"strings"
	"testing"
)

const bylinePage = `<html><head><title>Storm closes ports</title>
<meta property="og:site_name" content="Daily Example">
<script type="application/ld+json">{"@context":"https://schema.org","@type":"NewsArticle",
"headline":"Storm closes ports","datePublished":"2026-12-15T08:00:00Z",
"author":[{"@type":"Person","name":"Jane Reporter"},{"@type":"Organization","name":"Associated Press"}],
"publisher":{"@type":"NewsMediaOrganization","name":"The Daily Example Group"}}</script>
</head><body><article><h1>Storm closes ports</h1>
<p>Jane Reporter reports that the storm closed every port on the coast on Monday, and harbour officials in Portsmouth said ships would wait offshore until the wind dropped.</p>
<p>The coastguard asked small boats to stay in harbour. Forecasters expect the storm to move north by Wednesday, when the ports should open again for ferries and cargo ships alike.</p>
</article></body></html>`

func TestPublisherAndBylineEntities(t *testing.T) {
	a := NewArticle("https://example.com/2026/12/15/storm-closes-ports")
	a.SetHTML(bylinePage)
	if err := a.Parse(); err != nil {
		t.Fatal(err)
	}
	if a.Publisher != "The Daily Example Group" {
		t.Errorf("Publisher = %q, want the JSON-LD publisher", a.Publisher)
	}
	if a.SiteName != "Daily Example" {
		t.Errorf("SiteName = %q", a.SiteName)
	}
	if err := a.NLP(); err != nil {
		t.Fatal(err)
	}
	roles := map[string]Entity{}
	for _, e := range a.Entities {
		if e.Role != "" {
			roles[e.Text] = e
		}
	}
	if e := roles["Jane Reporter"]; e.Role != "author" || e.Type != "PERSON" {
		t.Errorf("Jane Reporter = %+v", e)
	}
	if e := roles["Associated Press"]; e.Role != "author" || e.Type != "ORG" {
		t.Errorf("Associated Press = %+v", e)
	}
	if e := roles["The Daily Example Group"]; e.Role != "publisher" || e.Type != "ORG" {
		t.Errorf("publisher = %+v", e)
	}
	b, err := a.MarshalJSON()
	if err != nil || !strings.Contains(string(b), `"publisher":"The Daily Example Group"`) || !strings.Contains(string(b), `"role":"author"`) {
		t.Errorf("JSON: %s, %v", b, err)
	}

	// With no JSON-LD publisher: og:site_name, else the domain.
	b2 := NewArticle("https://www.example.org/2026/12/15/x")
	b2.SetHTML(`<html><head><title>x</title></head><body><p>x</p></body></html>`)
	_ = b2.Parse()
	if b2.Publisher != "example.org" {
		t.Errorf("fallback publisher = %q", b2.Publisher)
	}
}

func TestBylineType(t *testing.T) {
	for in, want := range map[string]string{
		"Jane Reporter": "PERSON", "Associated Press": "ORG", "Reuters Staff": "ORG",
		"Newsroom": "ORG", "Editorial Board": "ORG", "AP": "ORG", "Pressley Jones": "PERSON",
		"The Straits Times": "ORG", "DER SPIEGEL": "ORG", "Fox News Digital": "ORG", "Gavin Blackburn": "PERSON",
	} {
		if got := BylineType(in); got != want {
			t.Errorf("BylineType(%q) = %s, want %s", in, got, want)
		}
	}
}

// A byline that names the publisher, or that the text took for a person,
// is an organisation.
func TestBylineOverridesTextType(t *testing.T) {
	ents := WithBylines([]Entity{{Text: "Fox News Digital", Type: "PERSON", Count: 2}},
		[]string{"Fox News Digital", "Le Monde"}, nil, "le monde")
	for _, e := range ents {
		if e.Type != "ORG" || e.Role == "" {
			t.Errorf("%+v: want an ORG with a role", e)
		}
	}
}
