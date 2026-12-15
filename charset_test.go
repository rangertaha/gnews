// SPDX-License-Identifier: MIT

package newspaper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestMetaCharsetIsDecoded(t *testing.T) {
	page := func(cs, title, para string) string {
		return `<html><head><meta charset="` + cs + `"><title>` + title + `</title></head><body><article>` +
			strings.Repeat("<p>"+para+"</p>", 6) + `</article></body></html>`
	}
	cases := []struct {
		name, charset, title, para string
		enc                        *charmap.Charmap
	}{
		{"cp1251", "windows-1251", "Новости дня", "Это было очень важное событие для всех жителей города, и они говорили о нём весь день.", charmap.Windows1251},
		{"latin1", "iso-8859-1", "Café à la crème", "Le café était très crème, et la fenêtre donnait sur la forêt où les élèves jouaient.", charmap.ISO8859_1},
	}
	for _, c := range cases {
		raw, err := c.enc.NewEncoder().String(page(c.charset, c.title, c.para))
		if err != nil {
			t.Fatal(err)
		}
		// Supplied directly (--html-from-file) …
		a, err := ParseArticle("https://x.example/2026/01/01/story", raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		if a.Title != c.title || !strings.Contains(a.Text, c.para) {
			t.Errorf("%s via SetHTML: title %q", c.name, a.Title)
		}
		// … and downloaded with no charset in the Content-Type header.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(raw))
		}))
		a, err = FetchArticle(srv.URL+"/2026/01/01/story", nil)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if a.Title != c.title {
			t.Errorf("%s downloaded: title %q", c.name, a.Title)
		}
	}
}

func TestUTF8IsKeptWhenMislabelled(t *testing.T) {
	html := `<html><head><meta charset="iso-8859-1"><title>Café ☕</title></head><body></body></html>`
	if got := toUTF8(html); got != html {
		t.Errorf("valid UTF-8 was re-decoded: %q", got)
	}
}

func TestGoogleNewsPeriodValidated(t *testing.T) {
	g := NewGoogleNewsSource(nil)
	for _, p := range []string{"7x", "banana", "0d", "-1d", "7"} {
		g.Period = p
		if _, err := g.FeedURL(GoogleNewsQuery{Keyword: "x"}); err == nil {
			t.Errorf("period %q accepted", p)
		}
	}
	for _, p := range []string{"12h", "7d", "1m", "2y"} {
		g.Period = p
		if _, err := g.FeedURL(GoogleNewsQuery{Keyword: "x"}); err != nil {
			t.Errorf("period %q: %v", p, err)
		}
	}
}
