// SPDX-License-Identifier: MIT

package stopwords

import "testing"

func TestForFallback(t *testing.T) {
	// Unknown language falls back to English (which has stopwords loaded).
	s := For("zz")
	if s.Size() == 0 {
		t.Error("fallback set is empty")
	}
	// Region subtags are stripped.
	if For("en-US").Lang() != "en" {
		t.Errorf("en-US should resolve to en, got %q", For("en-US").Lang())
	}
}

func TestStats(t *testing.T) {
	s := For("en")
	stats := s.Stats("The quick brown fox and the lazy dog")
	if stats.WordCount != 8 {
		t.Errorf("WordCount = %d, want 8", stats.WordCount)
	}
	// "the", "and", "the" are stopwords.
	if stats.StopwordCount != 3 {
		t.Errorf("StopwordCount = %d, want 3", stats.StopwordCount)
	}
	if r := stats.StopwordRatio(); r <= 0 || r >= 1 {
		t.Errorf("ratio out of range: %v", r)
	}
}

func TestAvailableIncludesEnglish(t *testing.T) {
	found := false
	for _, l := range Available() {
		if l == "en" {
			found = true
		}
	}
	if !found {
		t.Error("English not among available languages")
	}
}
