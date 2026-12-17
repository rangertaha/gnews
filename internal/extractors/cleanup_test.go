// SPDX-License-Identifier: MIT

package extractors

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
)

func metaOf(t *testing.T, head, pageURL string) Meta {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader("<html><head>" + head + "</head><body></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	return ExtractMetadata(doc, pageURL)
}

// Cases from an audit of saved articles.
func TestMetadataCleanup(t *testing.T) {
	// og:title ends with the site name; the publish time has no zone but
	// the modified time is the same moment in UTC (Mexico City, UTC-6).
	m := metaOf(t, `<meta property="og:site_name" content="Grupo Animal">`+
		`<meta property="og:title" content="Aplazan hasta marzo la audiencia penal | Grupo Animal">`+
		`<meta property="article:published_time" content="2026-12-14T17:32:36">`+
		`<meta property="article:modified_time" content="2026-12-14T23:32:36Z">`+
		`<meta property="article:author" content="Alfredo Maza">`, "https://grupoanimal.mx/politica/aplazan")
	if m.Title != "Aplazan hasta marzo la audiencia penal" {
		t.Errorf("title = %q", m.Title)
	}
	if want := time.Date(2026, 12, 14, 23, 32, 36, 0, time.UTC); !m.PublishDate.Equal(want) {
		t.Errorf("date = %v, want %v", m.PublishDate, want)
	}
	// Modified later, not the same moment: the time without a zone stays.
	m = metaOf(t, `<meta property="article:published_time" content="2026-12-14T17:32:36">`+
		`<meta property="article:modified_time" content="2026-12-15T09:10:00Z">`, "https://x.example/a")
	if want := time.Date(2026, 12, 14, 17, 32, 36, 0, time.UTC); !m.PublishDate.Equal(want) {
		t.Errorf("date with a later change = %v", m.PublishDate)
	}

	// The site's own name and a section are not authors; a person stays.
	m = metaOf(t, `<meta property="og:site_name" content="البيان"><meta name="author" content="البيان">`,
		"https://www.albayan.ae/economy/1571819")
	if len(m.Authors) != 0 {
		t.Errorf("site name as author: %q", m.Authors)
	}
	m = metaOf(t, `<meta name="author" content="Nekrolog">`, "https://www.aftenposten.no/nekrolog/i/pMA7WW/x")
	if len(m.Authors) != 0 {
		t.Errorf("section as author: %q", m.Authors)
	}
	m = metaOf(t, `<meta name="author" content="Jane Doe &amp;amp; John Roe">`, "https://x.example/a")
	if !slices.Equal(m.Authors, []string{"Jane Doe", "John Roe"}) {
		t.Errorf("escaped twice: %q", m.Authors)
	}
}

// Prompts an embedded audio player puts at the top of articles are not
// body text (40 local news sites in the live run).
func TestWidgetLinesDropped(t *testing.T) {
	parts := []string{"Getting your Trinity Audio player ready...", "Listen to this article",
		"Local municipalities are being asked to join the regional transit plan before spring.",
		"Getting your news from many sources helps readers see the whole picture of the council vote."}
	got := dedupeParts(parts)
	if len(got) != 2 || !strings.HasPrefix(got[0], "Local") || !strings.HasPrefix(got[1], "Getting your news") {
		t.Errorf("dedupeParts = %q", got)
	}
}
