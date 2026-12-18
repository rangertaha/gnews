// SPDX-License-Identifier: MIT

package newspaper

import "testing"

func TestNewsSites(t *testing.T) {
	all := NewsSites()
	if len(all) < 10000 {
		t.Fatalf("%d news sites", len(all))
	}
	s, ok := LookupNewsSite("www.ana.ad")
	if !ok || s.Country != "ad" || s.URL == "" {
		t.Errorf("ana.ad: %+v %v", s, ok)
	}
	if _, ok := LookupNewsSite("news.ana.ad"); !ok {
		t.Error("a subdomain is not matched")
	}
	if _, ok := LookupNewsSite("not-a-news-site.invalid"); ok {
		t.Error("an unknown host matched")
	}
}
