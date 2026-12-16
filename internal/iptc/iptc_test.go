// SPDX-License-Identifier: MIT

package iptc

import (
	"strings"
	"testing"
)

func TestTaxonomy(t *testing.T) {
	all := Topics()
	if len(all) < 1000 {
		t.Fatalf("%d topics", len(all))
	}
	top := 0
	for _, tp := range all {
		if tp.Level == 1 {
			top++
			if tp.Parent != "" {
				t.Errorf("%s: top-level with a parent", tp.Code)
			}
		} else if _, ok := Get(tp.Parent); !ok {
			t.Errorf("%s: parent %q missing", tp.Code, tp.Parent)
		}
		if tp.Label["en"] == "" {
			t.Errorf("%s: no English label", tp.Code)
		}
	}
	if top != 17 {
		t.Errorf("%d top-level topics, want 17", top)
	}
	p := Path("20000007") // dance
	if len(p) < 2 || p[0].Level != 1 || p[len(p)-1].Code != "20000007" {
		t.Fatalf("path %v", p)
	}
	dance, _ := Get("20000007")
	if dance.Name("de") != "Tanz" || dance.Name("xx") != "dance" {
		t.Errorf("names %q %q", dance.Name("de"), dance.Name("xx"))
	}
	if txt := dance.Text(); !strings.HasPrefix(txt, "arts, culture, entertainment and media > ") || !strings.Contains(txt, "dance: ") {
		t.Errorf("text %q", txt)
	}
}

func TestFindAndNarrower(t *testing.T) {
	el, ok := Find("election")
	if !ok {
		t.Fatal("election not found by label")
	}
	if byCode, ok := Find("medtop:" + el.Code); !ok || byCode != el {
		t.Error("not found by qcode")
	}
	if _, ok := Find("no such topic"); ok {
		t.Error("found a topic that does not exist")
	}
	under := Narrower(el.Code)
	if len(under) < 2 || under[0] != el {
		t.Fatalf("narrower than election: %d topics", len(under))
	}
	for _, u := range under[1:] {
		found := false
		for _, p := range Path(u.Code) {
			if p.Code == el.Code {
				found = true
			}
		}
		if !found {
			t.Errorf("%s (%s) is not under election", u.Label["en"], u.Code)
		}
	}
}
