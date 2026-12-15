// SPDX-License-Identifier: MIT

package newspaper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// loadFixture returns an Article seeded with offline fixture HTML, with no network.
func loadFixture(t *testing.T, name string) *Article {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	a := NewArticle("https://example.com/2026/03/14/city-council-transit-plan")
	a.SetHTML(string(data))
	return a
}

func TestParseMetadata(t *testing.T) {
	a := loadFixture(t, "article.html")
	if err := a.Parse(); err != nil {
		t.Fatalf("parse: %v", err)
	}

	if a.Title != "City Council Approves New Transit Plan" {
		t.Errorf("Title = %q", a.Title)
	}
	if len(a.Authors) != 1 || a.Authors[0] != "Jane Reporter" {
		t.Errorf("Authors = %v", a.Authors)
	}
	if a.Language != "en" {
		t.Errorf("Language = %q, want en", a.Language)
	}
	if a.SiteName != "The Daily Example" {
		t.Errorf("SiteName = %q", a.SiteName)
	}
	if a.PublishDate.IsZero() {
		t.Error("PublishDate is zero")
	}
	if y, m, d := a.PublishDate.Date(); y != 2026 || m != 3 || d != 14 {
		t.Errorf("PublishDate = %v, want 2026-03-14", a.PublishDate)
	}
	if a.TopImage != "https://example.com/images/transit-hero.jpg" {
		t.Errorf("TopImage = %q", a.TopImage)
	}
	if a.CanonicalURL != "https://example.com/2026/03/14/city-council-transit-plan" {
		t.Errorf("CanonicalURL = %q", a.CanonicalURL)
	}
	if len(a.Tags) != 2 {
		t.Errorf("Tags = %v, want 2", a.Tags)
	}
}

func TestParseContentDensity(t *testing.T) {
	a := loadFixture(t, "article.html")
	if err := a.Parse(); err != nil {
		t.Fatalf("parse: %v", err)
	}
	assertBody(t, a.Text)
}

func TestParseContentHMM(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "article.html"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	cfg := DefaultConfig()
	cfg.Extractor = ExtractorHMM
	a := NewArticleWithConfig("https://example.com/2026/03/14/city-council-transit-plan", cfg)
	a.SetHTML(string(data))
	if err := a.Parse(); err != nil {
		t.Fatalf("parse: %v", err)
	}
	assertBody(t, a.Text)
}

// assertBody checks that the extracted text keeps article prose and drops chrome.
func assertBody(t *testing.T, text string) {
	t.Helper()
	mustContain := []string{
		"sweeping new transit plan",
		"Mayor Patricia Gonzalez",
		"Riverside Transit Coalition",
	}
	for _, s := range mustContain {
		if !strings.Contains(text, s) {
			t.Errorf("body missing %q\n--- body ---\n%s", s, text)
		}
	}
	mustNotContain := []string{"Login", "Privacy", "Terms", "More transit stories"}
	for _, s := range mustNotContain {
		if strings.Contains(text, s) {
			t.Errorf("body unexpectedly contains chrome %q", s)
		}
	}
}

func TestNLP(t *testing.T) {
	a := loadFixture(t, "article.html")
	if err := a.Parse(); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := a.NLP(); err != nil {
		t.Fatalf("nlp: %v", err)
	}

	if len(a.Keywords) == 0 {
		t.Error("no keywords")
	}
	if !containsAny(a.Keywords, "transit", "council", "city") {
		t.Errorf("keywords missing expected terms: %v", a.Keywords)
	}
	if a.Summary == "" {
		t.Error("empty summary")
	}
	// NER should find people and an organisation.
	var foundPerson, foundOrg bool
	for _, e := range a.Entities {
		switch e.Type {
		case "PERSON":
			foundPerson = true
		case "ORG":
			foundOrg = true
		}
	}
	if !foundPerson {
		t.Errorf("no PERSON entity found: %v", a.Entities)
	}
	if !foundOrg {
		t.Errorf("no ORG entity found: %v", a.Entities)
	}
}

func TestParseBeforeDownload(t *testing.T) {
	a := NewArticle("https://example.com")
	if err := a.Parse(); err == nil {
		t.Error("expected error parsing before download")
	}
}

func containsAny(haystack []string, needles ...string) bool {
	set := map[string]struct{}{}
	for _, h := range haystack {
		set[h] = struct{}{}
	}
	for _, n := range needles {
		if _, ok := set[n]; ok {
			return true
		}
	}
	return false
}
