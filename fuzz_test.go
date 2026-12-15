// SPDX-License-Identifier: MIT

package newspaper

import (
	"os"
	"testing"
)

// FuzzParseArticle checks that no HTML makes parsing or NLP panic.
func FuzzParseArticle(f *testing.F) {
	for _, name := range []string{"testdata/article.html"} {
		if b, err := os.ReadFile(name); err == nil {
			f.Add(string(b))
		}
	}
	f.Add(`<html><head><script type="application/ld+json">{"@graph":[{"@type":"NewsArticle","author":{"name":null},"datePublished":7}]}</script></head></html>`)
	f.Add(`<html lang="zh"><body><p>我们的城市今天宣布了一个新的交通计划。</p></body></html>`)
	f.Add(`<meta http-equiv="refresh" content="0;url=">`)
	f.Add("<p>" + "a " + "</p><div><div><div>")
	f.Fuzz(func(t *testing.T, html string) {
		a, err := ParseArticle("https://example.com/2026/01/02/story", html, nil)
		if err != nil {
			return
		}
		_ = a.NLP()
		_, _ = a.MarshalJSON()
		_ = metaRefreshURL(html)
		_ = Fulltext(html, "")
	})
}
