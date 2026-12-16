// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestNewsSources(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	for _, c := range []struct{ in, want string }{
		{"https://www.Daily.example/news/1", "daily.example"}, {"herald.example", "herald.example"},
	} {
		if d, err := SiteDomain(c.in); err != nil || d != c.want {
			t.Errorf("SiteDomain(%q) = %q, %v", c.in, d, err)
		}
	}
	if _, err := SiteDomain("localhost"); !errors.Is(err, ErrInvalidSource) {
		t.Errorf("localhost: %v", err)
	}

	sites, added, err := st.RecordSightings("google-news: heat pumps", []Sighting{
		{Domain: "daily.example", Name: "Daily", Articles: []string{"https://daily.example/1", "https://daily.example/2"}},
		{Domain: "herald.example", Name: "Herald", Articles: []string{"https://herald.example/1"}},
	}, now)
	if err != nil || added != 2 || len(sites) != 2 || sites[0].Sent != 2 || sites[0].Status != SourceCandidate || sites[0].URL != "https://daily.example/" {
		t.Fatalf("first search: %+v %d %v", sites, added, err)
	}
	// A later search seeing one story again and one new story.
	sites, added, err = st.RecordSightings("gdelt: grid", []Sighting{
		{Domain: "daily.example", Articles: []string{"https://daily.example/2", "https://daily.example/3"}},
	}, now.Add(time.Hour))
	if err != nil || added != 0 || sites[0].Sent != 3 || sites[0].Name != "Daily" ||
		len(sites[0].Queries) != 2 || sites[0].Queries[0] != "gdelt: grid" || !sites[0].LastSeen.Equal(now.Add(time.Hour)) {
		t.Fatalf("second search: %+v %v", sites, err)
	}

	if _, err := st.SetNewsSourceStatus("herald.example", SourceRejected); err != nil {
		t.Fatal(err)
	}
	act, err := st.ActivateCandidates(1)
	if err != nil || len(act) != 1 || act[0].Domain != "daily.example" || act[0].Status != SourceActive {
		t.Errorf("activate: %+v %v", act, err)
	}
	if act, _ := st.ActivateCandidates(0); len(act) != 0 {
		t.Error("threshold 0 activated sites")
	}
	if active, _ := st.ListNewsSources(SourceActive); len(active) != 1 {
		t.Errorf("active = %+v", active)
	}

	site, err := st.AddNewsSource("http://www.wire.example/world", "Wire", now)
	if err != nil || site.Domain != "wire.example" || site.URL != "http://www.wire.example/" || site.Status != SourceActive || site.Origin != OriginManual {
		t.Errorf("add: %+v %v", site, err)
	}
	if site, _ := st.AddNewsSource("herald.example", "", now); site.Status != SourceActive || site.Origin != OriginClient {
		t.Errorf("re-add rejected site: %+v", site)
	}
	if err := st.MarkSourceCrawled("wire.example", now, "timeout"); err != nil {
		t.Fatal(err)
	}
	if site, _ := st.GetNewsSource("https://wire.example/x"); site.LastCrawl == nil || site.LastError != "timeout" {
		t.Errorf("crawled: %+v", site)
	}
	if _, err := st.SetNewsSourceStatus("wire.example", "gone"); !errors.Is(err, ErrInvalidSource) {
		t.Errorf("bad status: %v", err)
	}
	if err := st.DeleteNewsSource("daily.example"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetNewsSource("daily.example"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
	// Its sightings went too: seen again, it starts from scratch.
	sites, added, _ = st.RecordSightings("", []Sighting{{Domain: "daily.example", Articles: []string{"https://daily.example/1"}}}, now)
	if added != 1 || sites[0].Sent != 1 {
		t.Errorf("after delete: %+v", sites)
	}
	if all, _ := st.ListNewsSources(""); len(all) != 3 {
		t.Errorf("all = %d", len(all))
	}
}

func TestImportNewsSources(t *testing.T) {
	s := open(t)
	if _, err := s.AddNewsSource("https://www.lemonde.fr/", "Le Monde", time.Now()); err != nil {
		t.Fatal(err)
	}
	added, existing, invalid, err := s.ImportNewsSources([]SourceSeed{
		{URL: "lemonde.fr", Name: "Other"}, {URL: "https://www.dw.com/en/", Name: "DW", Country: "de"},
		{URL: "dw.com"}, {URL: "not a domain"}, {URL: "20minutes.fr", Country: "FR"},
	}, time.Now())
	if err != nil || added != 2 || existing != 2 || invalid != 1 {
		t.Fatalf("added %d existing %d invalid %d, %v", added, existing, invalid, err)
	}
	lm, _ := s.GetNewsSource("lemonde.fr")
	dw, _ := s.GetNewsSource("dw.com")
	if lm.Status != SourceActive || lm.Name != "Le Monde" || dw.Status != SourceCandidate || dw.Country != "DE" || dw.Origin != OriginImport {
		t.Errorf("lemonde %+v\ndw %+v", lm, dw)
	}
}
