// SPDX-License-Identifier: MIT

package extractors

import (
	"slices"
	"testing"
)

func TestBodyEdges(t *testing.T) {
	if !linkTeaser(Block{WordCount: 9, LinkWords: 9}) {
		t.Error("an all-link headline is a teaser")
	}
	if linkTeaser(Block{WordCount: 40, LinkWords: 40}) || linkTeaser(Block{WordCount: 20, LinkWords: 4}) {
		t.Error("a long block, or one linking a few words, is not")
	}
	body := []string{"First sentence of the story.", "Second, longer sentence of the story goes on."}
	menu := append([]string{"Haute-Marne", "Haut-Rhin", "Marne", "Meuse"}, body...)
	if got := trimNavRun(menu); !slices.Equal(got, body) {
		t.Errorf("menu: %q", got)
	}
	short := append([]string{"WASHINGTON", "Updated"}, body...) // two items: a dateline, not a menu
	if got := trimNavRun(short); len(got) != len(short) {
		t.Errorf("dateline trimmed: %q", got)
	}
	tail := append(slices.Clone(body), "Third sentence ends here.", "Inside Old Main, a campus landmark", "Lincoln restaurant struggles to stay open")
	if got := trimHeadlineTail(tail); len(got) != 3 {
		t.Errorf("tail: %q", got)
	}
	ends := append(slices.Clone(body), "It ended there.", "“We will be back,” she said.")
	if got := trimHeadlineTail(ends); len(got) != len(ends) {
		t.Errorf("sentence ends trimmed: %q", got)
	}
}
