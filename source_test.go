// SPDX-License-Identifier: MIT

package newspaper

import "testing"

// /Politics and /politics/ are one section, visited once.
func TestSectionsDedupedByCaseAndSlash(t *testing.T) {
	home := `<html><body><a href="/Politics/">Politics</a><a href="/Politics">Politics</a>
		<a href="/politics">Politics</a><a href="/world/">World</a></body></html>`
	src := NewSource("https://example.com")
	if err := src.BuildWith(BuildOptions{InputHTML: home}); err != nil {
		t.Fatal(err)
	}
	if len(src.Categories) != 2 {
		t.Errorf("categories %v", src.Categories)
	}
}
