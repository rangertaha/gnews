// SPDX-License-Identifier: MIT

package uagent

import (
	"strings"
	"testing"
)

func TestBrowsers(t *testing.T) {
	b := Browsers()
	if len(b) != 9371 {
		t.Errorf("got %d strings, want 9371", len(b))
	}
	seen := map[string]bool{}
	for i, s := range b {
		if s == "" || strings.TrimSpace(s) != s || seen[s] {
			t.Fatalf("string %d is empty, padded or repeated: %q", i, s)
		}
		seen[s] = true
	}
}
