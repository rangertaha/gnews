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

func TestAccountPromptLines(t *testing.T) {
	for _, p := range []string{
		"Already a subscriber? Log in here",
		"Already a subscriber to AWST or an AWIN customer? Log in with your existing email and password.",
		"Join or sign in",
		"You also acknowledge that this site is protected by reCAPTCHA, and that our Privacy Policy and Terms of Service apply.",
	} {
		if !widgetLine(p) {
			// The reCAPTCHA line starts with other words: it is matched
			// anywhere below.
			if !accountLine(p) {
				t.Errorf("kept %q", p)
			}
		}
	}
	for _, p := range []string{
		"Members who already subscribe to the union's newsletter said the vote was close.",
		"He told reporters he would sign in at the clinic on Monday.",
	} {
		if widgetLine(p) || accountLine(p) {
			t.Errorf("dropped prose %q", p)
		}
	}
}
