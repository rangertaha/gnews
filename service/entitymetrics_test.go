// SPDX-License-Identifier: MIT

package service

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	newspaper "github.com/rangertaha/gnews"
)

// Saved articles are counted by what they name, and the table's totals
// show a surname saved before its full name and a name under two types.
func TestEntityMetrics(t *testing.T) {
	s, st := newTestService(t, testConfig(t, ""))
	m := s.metrics.entity
	for _, a := range []*newspaper.Article{
		{URL: "https://m.example/1", Title: "t", Text: "x", Publisher: "m.example",
			Entities: []newspaper.Entity{{Text: "Starmer", Type: "PERSON", Count: 1}, {Text: "Jordan", Type: "LOCATION", Count: 1}}},
		{URL: "https://m.example/2", Title: "t", Text: "x", Authors: []string{"Ann Lee"}, Publisher: "Daily Example",
			Entities: []newspaper.Entity{{Text: "Keir Starmer", Type: "PERSON", Count: 1}, {Text: "Jordan", Type: "PERSON", Count: 1}}},
		{URL: "https://m.example/3", Title: "t", Text: "x", Publisher: "m.example"},
	} {
		if _, err := st.SaveArticle(a); err != nil {
			t.Fatal(err)
		}
		m.saved(a, "m.example")
	}
	for has, want := range map[string]float64{"entities": 2, "none": 1, "authors": 1, "publisher": 1} {
		if got := counterValue(m.articles.WithLabelValues(has)); got != want {
			t.Errorf("articles with %s: %v, want %v", has, got, want)
		}
	}
	if got := counterValue(m.found.WithLabelValues("PERSON")); got != 3 {
		t.Errorf("persons found: %v", got)
	}
	stats := m.current()
	if stats.ByType["PERSON"] != 3 || stats.SplitNames != 1 || stats.CrossType != 1 || stats.Mentions != 4 {
		t.Errorf("stats %+v", stats)
	}
}

func counterValue(c prometheus.Counter) float64 {
	var d dto.Metric
	_ = c.Write(&d)
	return d.GetCounter().GetValue()
}
