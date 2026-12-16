// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// GDELTBaseURL is the GDELT DOC 2.0 API endpoint; replaceable for tests.
var GDELTBaseURL = "https://api.gdeltproject.org/api/v2/doc/doc"

// gdeltMax is the most articles the API returns for one query.
const gdeltMax = 250

func init() {
	RegisterSearchProvider(SearchProviderInfo{
		Name:  "gdelt",
		Title: "GDELT",
		Description: "The GDELT Project's free DOC 2.0 API: news from around the world in the last three months, " +
			"with each article's domain and country. It asks for at most one request every five seconds.",
		Fields: []string{FieldKeyword, FieldSite, FieldPeriod, FieldDates, FieldExclude},
		New:    func(cfg *Config) SearchProvider { return &gdeltProvider{cfg: cfg} },
	})
}

type gdeltProvider struct{ cfg *Config }

// Check requires a keyword or site, and a period in hours or days.
func (*gdeltProvider) Check(q SearchQuery) error {
	if strings.TrimSpace(q.Keyword) == "" && q.Site == "" {
		return errors.New("newspaper: GDELT needs a keyword or a site")
	}
	if p := q.Period; p != "" && !strings.HasSuffix(p, "h") && !strings.HasSuffix(p, "d") {
		return fmt.Errorf("newspaper: GDELT period %q: want hours or days, e.g. 12h or 30d", p)
	}
	return nil
}

// gdeltURL is the API URL for q.
func gdeltURL(q SearchQuery) string {
	var terms []string
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		terms = append(terms, kw)
	}
	if q.Site != "" {
		terms = append(terms, "domain:"+q.Site)
	}
	for _, ex := range q.Exclude {
		terms = append(terms, "-domain:"+ex)
	}
	n := q.MaxResults
	if n <= 0 {
		n = 100
	}
	n = min(n, gdeltMax)
	p := url.Values{}
	p.Set("query", strings.Join(terms, " "))
	p.Set("mode", "artlist")
	p.Set("format", "json")
	p.Set("sort", "datedesc")
	p.Set("maxrecords", strconv.Itoa(n))
	switch {
	case !q.Start.IsZero() || !q.End.IsZero():
		if !q.Start.IsZero() {
			p.Set("startdatetime", q.Start.UTC().Format("20060102150405"))
		}
		if !q.End.IsZero() {
			p.Set("enddatetime", q.End.UTC().Format("20060102150405"))
		}
	case q.Period != "":
		p.Set("timespan", q.Period)
	}
	return GDELTBaseURL + "?" + p.Encode()
}

type gdeltReply struct {
	Articles []struct {
		URL      string `json:"url"`
		Title    string `json:"title"`
		SeenDate string `json:"seendate"`
		Domain   string `json:"domain"`
		Language string `json:"language"`
		Country  string `json:"sourcecountry"`
	} `json:"articles"`
}

func (g *gdeltProvider) Search(ctx context.Context, q SearchQuery) ([]SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, err := newFetcherFor(feedConfig(g.cfg), "search").fetch(gdeltURL(q))
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(r.HTML)
	if body == "" || body == "{}" {
		return []SearchResult{}, nil // no matches
	}
	if !strings.HasPrefix(body, "{") {
		// The API answers mistakes and rate limits in plain text.
		return nil, fmt.Errorf("newspaper: GDELT: %s", strings.TrimSpace(truncateText(body, 200)))
	}
	var reply gdeltReply
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		return nil, fmt.Errorf("newspaper: GDELT reply: %w", err)
	}
	out := make([]SearchResult, 0, len(reply.Articles))
	for _, a := range reply.Articles {
		if excludedDomain(a.Domain, q.Exclude) {
			continue
		}
		res := SearchResult{Title: a.Title, URL: a.URL, Publisher: a.Domain, Language: a.Language, Country: a.Country}
		if a.Domain != "" {
			res.PublisherURL = "https://" + a.Domain + "/"
		}
		if t, err := time.Parse("20060102T150405Z", a.SeenDate); err == nil {
			res.Published = t
		}
		out = append(out, res)
		if q.MaxResults > 0 && len(out) >= q.MaxResults {
			break
		}
	}
	return out, nil
}

func truncateText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
