// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const fakeGoogleNewsFeed = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Google News</title>
<item><title>Heat pumps outsell boilers - Daily Post</title><link>https://news.google.com/rss/articles/abc</link>
<pubDate>Tue, 15 Dec 2026 09:00:00 GMT</pubDate><source url="https://www.dailypost.example">Daily Post</source></item>
<item><title>Spam story</title><link>https://news.google.com/rss/articles/def</link>
<source url="https://spam.example">Spam</source></item>
<item><title>Grid upgrade approved - Herald</title><link>https://news.google.com/rss/articles/ghi</link>
<pubDate>Mon, 14 Dec 2026 08:00:00 GMT</pubDate><source url="https://herald.example">Herald</source></item>
</channel></rss>`

const fakeGDELT = `{"articles":[
{"url":"https://www.wire.example/a","title":"Heat pump sales rise","seendate":"20261215T101500Z","domain":"wire.example","language":"English","sourcecountry":"United Kingdom"},
{"url":"https://spam.example/b","title":"Spam","seendate":"20261215T090000Z","domain":"spam.example","language":"English","sourcecountry":"United States"},
{"url":"https://tageblatt.example/c","title":"Wärmepumpen","seendate":"20261214T080000Z","domain":"tageblatt.example","language":"German","sourcecountry":"Germany"}]}`

func fakeProviders(t *testing.T) (gotQuery *string) {
	t.Helper()
	var q string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.RawQuery
		switch {
		case strings.HasPrefix(r.URL.Path, "/gnews"):
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(fakeGoogleNewsFeed))
		case r.URL.Query().Get("query") == "busy":
			_, _ = w.Write([]byte("Please limit requests to one every 5 seconds or contact us."))
		case r.URL.Query().Get("query") == "nothing":
			_, _ = w.Write([]byte("{}"))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(fakeGDELT))
		}
	}))
	t.Cleanup(srv.Close)
	oldG, oldD := GoogleNewsBaseURL, GDELTBaseURL
	GoogleNewsBaseURL, GDELTBaseURL = srv.URL+"/gnews", srv.URL+"/gdelt"
	t.Cleanup(func() { GoogleNewsBaseURL, GDELTBaseURL = oldG, oldD })
	return &q
}

func TestSearchProviders(t *testing.T) {
	var names []string
	for _, p := range SearchProviders() {
		names = append(names, p.Name)
		if p.Title == "" || p.Description == "" || len(p.Fields) == 0 {
			t.Errorf("%s: incomplete info", p.Name)
		}
	}
	if strings.Join(names, ",") != "gdelt,google-news" {
		t.Errorf("providers = %v", names)
	}
	if info, err := LookupSearchProvider(""); err != nil || info.Name != DefaultSearchProvider {
		t.Errorf("default = %v, %v", info.Name, err)
	}
	if _, err := LookupSearchProvider("altavista"); !errors.Is(err, ErrUnknownProvider) || !strings.Contains(err.Error(), "gdelt, google-news") {
		t.Errorf("unknown: %v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("registering a name twice did not panic")
		}
	}()
	RegisterSearchProvider(SearchProviderInfo{Name: "gdelt", New: func(*Config) SearchProvider { return nil }})
}

func TestCheckSearchQuery(t *testing.T) {
	for _, c := range []struct {
		provider string
		q        SearchQuery
		bad      string
	}{
		{"", SearchQuery{Keyword: "x", Period: "7d"}, ""},
		{"", SearchQuery{Topic: "science"}, ""},
		{"", SearchQuery{Topic: "gossip"}, "no topic"},
		{"", SearchQuery{Keyword: "x", Period: "week"}, "invalid period"},
		{"gdelt", SearchQuery{Keyword: "x", Period: "30d"}, ""},
		{"gdelt", SearchQuery{Topic: "SCIENCE"}, "does not support topic"},
		{"gdelt", SearchQuery{Keyword: "x", Country: "DE"}, "does not support country"},
		{"gdelt", SearchQuery{Keyword: "x", Period: "2m"}, "hours or days"},
		{"gdelt", SearchQuery{}, "needs a keyword or a site"},
		{"gdelt", SearchQuery{Keyword: "x", MaxResults: -1}, "negative"},
		{"nope", SearchQuery{}, "unknown search provider"},
	} {
		err := CheckSearchQuery(c.provider, c.q)
		switch {
		case c.bad == "" && err != nil:
			t.Errorf("%s %+v: %v", c.provider, c.q, err)
		case c.bad != "" && (err == nil || !strings.Contains(err.Error(), c.bad)):
			t.Errorf("%s %+v: got %v, want %q", c.provider, c.q, err, c.bad)
		}
	}
}

func TestSearchNews(t *testing.T) {
	got := fakeProviders(t)
	ctx := context.Background()

	res, err := SearchNews(ctx, "", nil, SearchQuery{Keyword: "heat pumps", Exclude: []string{"spam.example"}, KeepLinks: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].Publisher != "Daily Post" || res[0].Domain() != "dailypost.example" ||
		!res[0].Published.Equal(time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("google-news = %+v", res)
	}

	res, err = SearchNews(ctx, "gdelt", nil, SearchQuery{Keyword: "heat pumps", Site: "", Period: "7d", Exclude: []string{"spam.example"}, MaxResults: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*got, "query=heat+pumps+-domain%3Aspam.example") || !strings.Contains(*got, "timespan=7d") || !strings.Contains(*got, "maxrecords=5") {
		t.Errorf("gdelt query = %s", *got)
	}
	if len(res) != 2 || res[0].Domain() != "wire.example" || res[0].PublisherURL != "https://wire.example/" ||
		res[1].Country != "Germany" || res[0].Published.IsZero() {
		t.Errorf("gdelt = %+v", res)
	}
	if arts := SearchArticles(res, nil); len(arts) != 2 || arts[0].URL != res[0].URL {
		t.Errorf("articles = %v", arts)
	}

	if _, err := SearchNews(ctx, "gdelt", nil, SearchQuery{Keyword: "busy"}); err == nil || !strings.Contains(err.Error(), "limit requests") {
		t.Errorf("rate limit: %v", err)
	}
	if res, err := SearchNews(ctx, "gdelt", nil, SearchQuery{Keyword: "nothing"}); err != nil || len(res) != 0 {
		t.Errorf("no matches: %v %v", res, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := SearchNews(cctx, "gdelt", nil, SearchQuery{Keyword: "x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
