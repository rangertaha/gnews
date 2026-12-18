// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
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
	// A rejected site is added again only once approved.
	if _, err := st.AddNewsSource("herald.example", "", now); !errors.Is(err, ErrRejected) {
		t.Errorf("re-add rejected site: %v", err)
	}
	if _, err := st.SetNewsSourceStatus("herald.example", SourceActive); err != nil {
		t.Fatal(err)
	}
	if site, _ := st.AddNewsSource("herald.example", "", now); site == nil || site.Status != SourceActive || site.Origin != OriginClient {
		t.Errorf("re-add approved site: %+v", site)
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
	}, time.Now(), false)
	if err != nil || added != 2 || existing != 2 || invalid != 1 {
		t.Fatalf("added %d existing %d invalid %d, %v", added, existing, invalid, err)
	}
	lm, _ := s.GetNewsSource("lemonde.fr")
	dw, _ := s.GetNewsSource("dw.com")
	if lm.Status != SourceActive || lm.Name != "Le Monde" || dw.Status != SourceCandidate || dw.Country != "DE" || dw.Origin != OriginImport {
		t.Errorf("lemonde %+v\ndw %+v", lm, dw)
	}
	// Approving: new sites come in active, known candidates become active,
	// a paused site stays paused.
	paused := SourcePaused
	if _, err := s.SetNewsSourceStatus("lemonde.fr", paused); err != nil {
		t.Fatal(err)
	}
	added, existing, _, err = s.ImportNewsSources([]SourceSeed{{URL: "dw.com"}, {URL: "lemonde.fr"}, {URL: "apnews.com"}}, time.Now(), true)
	if err != nil || added != 1 || existing != 2 {
		t.Fatalf("approve: added %d existing %d, %v", added, existing, err)
	}
	for d, want := range map[string]string{"dw.com": SourceActive, "apnews.com": SourceActive, "lemonde.fr": SourcePaused} {
		if got, _ := s.GetNewsSource(d); got.Status != want {
			t.Errorf("%s: %s, want %s", d, got.Status, want)
		}
	}
}

func TestSourceRanking(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, d := range []string{"busy.example", "quiet.example", "flaky.example", "new.example"} {
		if _, err := st.AddNewsSource(d, "", now); err != nil {
			t.Fatal(err)
		}
	}
	if s, _ := st.GetNewsSource("new.example"); s.Score != unrankedScore || s.Crawls != 0 {
		t.Fatalf("new site %+v", s)
	}
	for i := range 4 {
		at := now.Add(time.Duration(i) * time.Hour)
		_ = st.RecordSourceCrawl("busy.example", at, "", 10, 3, nil)
		_ = st.RecordSourceCrawl("quiet.example", at, "", 1, 0, nil)
		flakyErr := ""
		if i%2 == 0 {
			flakyErr = "timeout"
		}
		_ = st.RecordSourceCrawl("flaky.example", at, flakyErr, 10, 3, nil)
	}
	list, err := st.ListNewsSources("")
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, s := range list {
		order = append(order, s.Domain)
	}
	if want := []string{"busy.example", "flaky.example", "new.example", "quiet.example"}; !slices.Equal(order, want) {
		t.Errorf("ranked %v, want %v", order, want)
	}
	busy, _ := st.GetNewsSource("busy.example")
	if busy.Crawls != 4 || busy.SavedAvg != 10 || busy.MatchedAvg != 3 || busy.Reliability != 1 || busy.Score != 3+0.25*10 {
		t.Errorf("busy %+v", busy)
	}
	// A site that stops working drops quickly.
	for range 3 {
		_ = st.RecordSourceCrawl("busy.example", now, "status 503", 0, 0, nil)
	}
	if b, _ := st.GetNewsSource("busy.example"); b.Score >= unrankedScore*2 || b.Reliability > 0.4 {
		t.Errorf("busy after failures %+v", b)
	}
}

// Sites never crawled nor probed are listed for a probe, in import order;
// a probe ranks a live site and makes it due, waits a dead one out, and
// never overwrites a crawl recorded first.
func TestProbes(t *testing.T) {
	s := open(t)
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	if _, _, _, err := s.ImportNewsSources([]SourceSeed{{URL: "a.example"}, {URL: "b.example"}, {URL: "c.example"}, {URL: "d.example"}}, now, true); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSourceCrawl("d.example", now, "", 3, 0, nil); err != nil {
		t.Fatal(err)
	}
	list, err := s.NextUnprobed(10)
	if err != nil || len(list) != 3 || list[0].Domain != "a.example" || list[2].Domain != "c.example" {
		t.Fatalf("unprobed = %v, %v; want a, b, c (d was crawled)", list, err)
	}
	if err := s.RecordProbe("a.example", now, "", 2.5, now); err != nil {
		t.Fatal(err)
	}
	retry := now.Add(6 * time.Hour)
	if err := s.RecordProbe("b.example", now, "dial tcp: no such host", 0, retry); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordProbe("d.example", now, "", 9, now); err != nil {
		t.Fatal(err)
	}
	a, _ := s.GetNewsSource("a.example")
	b, _ := s.GetNewsSource("b.example")
	d, _ := s.GetNewsSource("d.example")
	if a.Probed == nil || a.Score != 2.5 || a.LastError != "" || a.NextCrawl == nil || !a.NextCrawl.Equal(now) {
		t.Errorf("live: %+v", a)
	}
	if b.Probed == nil || b.Score != 0 || b.LastError == "" || b.NextCrawl == nil || !b.NextCrawl.Equal(retry) {
		t.Errorf("dead: %+v", b)
	}
	if d.Probed != nil || d.Score == 9 {
		t.Errorf("crawled first, then probed: %+v", d)
	}
	if list, _ := s.NextUnprobed(10); len(list) != 1 || list[0].Domain != "c.example" {
		t.Errorf("unprobed after = %v, want c only", list)
	}
	// The best probed site is crawled first; the dead one is not due.
	if next, err := s.NextDueSource(now, nil); err != nil || next.Domain != "a.example" {
		t.Errorf("next due = %v, %v; want a.example (prior 2.5)", next, err)
	}
}

// NextUnprobed passes over the domains it is told to skip.
func TestNextUnprobedSkips(t *testing.T) {
	st := open(t)
	if _, _, _, err := st.ImportNewsSources([]SourceSeed{{URL: "a.example"}, {URL: "b.example"}, {URL: "c.example"}}, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	got, err := st.NextUnprobed(2, "a.example")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Domain != "b.example" || got[1].Domain != "c.example" {
		t.Errorf("got %+v", got)
	}
}

// The sites still to probe are read through their own index, not by
// walking every active site.
func TestNextUnprobedUsesIndex(t *testing.T) {
	st := open(t)
	var plan []struct {
		ID, Parent, Notused int
		Detail              string
	}
	q := "EXPLAIN QUERY PLAN SELECT * FROM sites INDEXED BY idx_sites_unprobed WHERE status = 'active' AND schedule = '' AND crawls = 0 AND probed IS NULL AND domain NOT IN ('a') ORDER BY id LIMIT 8"
	if err := st.DB().Raw(q).Scan(&plan).Error; err != nil {
		t.Fatal(err) // the index is missing
	}
	if _, err := st.NextUnprobed(8, "a"); err != nil {
		t.Fatal(err)
	}
	if len(plan) == 0 || !strings.Contains(plan[0].Detail, "idx_sites_unprobed") {
		t.Errorf("plan = %+v", plan)
	}
}
