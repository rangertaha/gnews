// SPDX-License-Identifier: MIT

package newspaper

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPaywalled(t *testing.T) {
	lead := "<p>" + strings.Repeat("The council met on Monday to discuss the harbour plan in detail. ", 6) + "</p>"
	for name, c := range map[string]struct {
		head string
		want bool
	}{
		"json-ld false":   {`<script type="application/ld+json">{"@type":"NewsArticle","headline":"Harbour plan","isAccessibleForFree":false}</script>`, true},
		"json-ld string":  {`<script type="application/ld+json">{"@graph":[{"@type":"NewsArticle","isAccessibleForFree":"False"}]}</script>`, true},
		"json-ld free":    {`<script type="application/ld+json">{"@type":"NewsArticle","isAccessibleForFree":true}</script>`, false},
		"microdata false": {`<meta itemprop="isAccessibleForFree" content="false">`, true},
		"nothing":         {``, false},
	} {
		a := NewArticle("https://news.example/2026/12/15/harbour-plan")
		a.SetHTML(`<html><head><title>Harbour plan</title>` + c.head + `</head><body><article><h1>Harbour plan</h1>` + lead + `</article></body></html>`)
		if err := a.Parse(); err != nil {
			t.Fatal(err)
		}
		if a.Paywalled != c.want {
			t.Errorf("%s: Paywalled = %v", name, a.Paywalled)
		}
		b, _ := json.Marshal(a)
		if strings.Contains(string(b), `"paywalled":true`) != c.want {
			t.Errorf("%s: JSON %s", name, b)
		}
	}
}
