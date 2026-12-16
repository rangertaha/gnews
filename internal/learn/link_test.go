// SPDX-License-Identifier: MIT

package learn

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
)

func TestLinkModelLearns(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	m := NewLinkModel()
	if p := m.Score(LinkFeatures("https://a.example/climate/x", time.Time{}, now)); p != 0.5 {
		t.Fatalf("untrained score = %v", p)
	}
	r := rand.New(rand.NewPCG(1, 2))
	// Wanted: recent /climate/ stories. Not: /sport/, /video/ and old links.
	for i := range 3000 {
		var link string
		var listed time.Time
		label := 0.0
		switch r.IntN(4) {
		case 0:
			link, listed, label = fmt.Sprintf("https://a.example/climate/story-%d-heat", i), now.Add(-3*time.Hour), 1
		case 1:
			link, listed = fmt.Sprintf("https://a.example/sport/match-%d-report", i), now.Add(-3*time.Hour)
		case 2:
			link = fmt.Sprintf("https://a.example/video/clip-%d", i)
		default:
			link, listed = fmt.Sprintf("https://a.example/climate/story-%d-archive", i), now.AddDate(-1, 0, 0)
		}
		m.Learn(LinkFeatures(link, listed, now), label)
	}
	good := m.Score(LinkFeatures("https://a.example/climate/new-flood-story", now.Add(-time.Hour), now))
	for _, bad := range []float64{
		m.Score(LinkFeatures("https://a.example/sport/new-cup-final", now.Add(-time.Hour), now)),
		m.Score(LinkFeatures("https://a.example/video/new-clip", time.Time{}, now)),
		m.Score(LinkFeatures("https://a.example/climate/older-flood-story", now.AddDate(0, -3, 0), now)),
	} {
		if good < 0.8 || bad > 0.3 {
			t.Errorf("good %.2f, bad %.2f", good, bad)
		}
	}

	b, _ := m.MarshalBinary()
	m2 := NewLinkModel()
	if err := m2.UnmarshalBinary(b); err != nil {
		t.Fatal(err)
	}
	f := LinkFeatures("https://a.example/climate/new-flood-story", now.Add(-time.Hour), now)
	if m2.Score(f) != m.Score(f) || m2.Examples() != 3000 {
		t.Errorf("round trip: %v vs %v, %d examples", m2.Score(f), m.Score(f), m2.Examples())
	}
	if err := m2.UnmarshalBinary([]byte("junk")); err == nil {
		t.Error("junk decoded")
	}
}
