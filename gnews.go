// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/rss"
)

// Google News topics accepted by GoogleNewsQuery.Topic.
var GoogleNewsTopics = []string{
	"WORLD", "NATION", "BUSINESS", "TECHNOLOGY", "ENTERTAINMENT", "SPORTS", "SCIENCE", "HEALTH",
}

// GoogleNewsSource finds articles through Google News instead of by crawling a
// site: top stories, keyword searches, topics, locations, or one publisher.
// It reads Google News' public RSS endpoints, which Google may change or
// rate-limit at any time, so treat it as best effort.
//
//	g := newspaper.NewGoogleNewsSource(nil)
//	g.Country, g.Language, g.Period = "US", "en", "7d"
//	err := g.Build(newspaper.GoogleNewsQuery{Keyword: "climate"})
//	arts := g.DownloadArticles()
type GoogleNewsSource struct {
	Country  string // ISO-3166 country, default "US"
	Language string // ISO-639-1 language, default "en"

	// Period restricts results to the last N hours/days/months/years, e.g.
	// "12h", "7d", "1m", "1y". Ignored when StartDate or EndDate is set.
	Period    string
	StartDate time.Time
	EndDate   time.Time

	MaxResults      int      // default 100
	ExcludeWebsites []string // domains to leave out

	// DecodeURLs resolves Google's news.google.com redirect links to the
	// publishers' own URLs (one or two extra requests per result). Default
	// true; without it articles cannot be downloaded.
	DecodeURLs bool

	// Results are the raw search results from the last Build.
	Results []GoogleNewsResult
	// Articles has one undownloaded Article per result.
	Articles []*Article

	cfg *Config
}

// GoogleNewsResult is one Google News item.
type GoogleNewsResult struct {
	Title        string    `json:"title"`
	URL          string    `json:"url"`        // publisher URL (when decoded)
	GoogleURL    string    `json:"google_url"` // news.google.com link
	Published    time.Time `json:"published"`
	Publisher    string    `json:"publisher"`
	PublisherURL string    `json:"publisher_url"`
}

// periodRe is the form Google News accepts in when: (hours, days, months, years).
var periodRe = regexp.MustCompile(`^[1-9][0-9]*[hdmy]$`)

// GoogleNewsQuery selects what to fetch. With none of the fields set, Build
// returns the top stories.
type GoogleNewsQuery struct {
	Keyword  string
	Topic    string // one of GoogleNewsTopics
	Location string // a place name, e.g. "Berlin"
	Site     string // a publisher domain, e.g. "bbc.com"
}

// GoogleNewsBaseURL is the RSS root Build queries.
var GoogleNewsBaseURL = "https://news.google.com/rss"

// NewGoogleNewsSource returns a GoogleNewsSource with defaults. A nil cfg uses
// DefaultConfig.
func NewGoogleNewsSource(cfg *Config) *GoogleNewsSource {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	return &GoogleNewsSource{Country: "US", Language: "en", MaxResults: 100, DecodeURLs: true, cfg: cfg}
}

// FeedURL is the Google News RSS URL for q.
func (g *GoogleNewsSource) FeedURL(q GoogleNewsQuery) (string, error) {
	lang, country := strings.ToLower(g.Language), strings.ToUpper(g.Country)
	params := url.Values{}
	params.Set("hl", lang)
	params.Set("gl", country)
	params.Set("ceid", country+":"+lang)

	if g.Period != "" && !periodRe.MatchString(g.Period) {
		return "", fmt.Errorf("newspaper: invalid period %q: want a number and h, d, m or y, e.g. 12h or 7d", g.Period)
	}
	switch {
	case q.Keyword != "" || q.Site != "":
		var terms []string
		if q.Keyword != "" {
			terms = append(terms, q.Keyword)
		}
		if q.Site != "" {
			terms = append(terms, "site:"+q.Site)
		}
		for _, ex := range g.ExcludeWebsites {
			terms = append(terms, "-site:"+ex)
		}
		switch {
		case !g.StartDate.IsZero() || !g.EndDate.IsZero():
			if !g.StartDate.IsZero() {
				terms = append(terms, "after:"+g.StartDate.Format("2006-01-02"))
			}
			if !g.EndDate.IsZero() {
				terms = append(terms, "before:"+g.EndDate.Format("2006-01-02"))
			}
		case g.Period != "":
			terms = append(terms, "when:"+g.Period)
		}
		params.Set("q", strings.Join(terms, " "))
		return GoogleNewsBaseURL + "/search?" + params.Encode(), nil
	case q.Topic != "":
		topic := strings.ToUpper(q.Topic)
		for _, t := range GoogleNewsTopics {
			if t == topic {
				return GoogleNewsBaseURL + "/headlines/section/topic/" + topic + "?" + params.Encode(), nil
			}
		}
		return "", fmt.Errorf("newspaper: unknown Google News topic %q (want one of %s)", q.Topic, strings.Join(GoogleNewsTopics, ", "))
	case q.Location != "":
		return GoogleNewsBaseURL + "/headlines/section/geo/" + url.PathEscape(q.Location) + "?" + params.Encode(), nil
	}
	return GoogleNewsBaseURL + "?" + params.Encode(), nil
}

// Build runs the query and fills Results and Articles. Articles are not
// downloaded.
func (g *GoogleNewsSource) Build(q GoogleNewsQuery) error {
	feedURL, err := g.FeedURL(q)
	if err != nil {
		return err
	}
	r, err := newFetcherFor(feedConfig(g.cfg), "search").fetch(feedURL)
	if err != nil {
		return err
	}
	feed, err := (&rss.Parser{}).Parse(strings.NewReader(r.HTML))
	if err != nil {
		return fmt.Errorf("newspaper: parse Google News feed: %w", err)
	}

	g.Results = g.Results[:0]
	for _, it := range feed.Items {
		if g.MaxResults > 0 && len(g.Results) >= g.MaxResults {
			break
		}
		res := GoogleNewsResult{Title: it.Title, URL: it.Link, GoogleURL: it.Link}
		if it.PubDateParsed != nil {
			res.Published = *it.PubDateParsed
		}
		if it.Source != nil {
			res.Publisher, res.PublisherURL = it.Source.Title, it.Source.URL
		}
		if g.excluded(res.PublisherURL) {
			continue
		}
		g.Results = append(g.Results, res)
	}

	if g.DecodeURLs {
		client := httpClient(g.cfg)
		idx := make([]int, len(g.Results))
		for i := range idx {
			idx[i] = i
		}
		parallel(g.cfg.MaxConcurrency, idx, func(i int) {
			if u, err := DecodeGoogleNewsURL(client, g.Results[i].GoogleURL); err == nil {
				g.Results[i].URL = u
			}
		})
	}

	g.Articles = make([]*Article, len(g.Results))
	for i, res := range g.Results {
		a := NewArticleWithConfig(res.URL, g.cfg)
		a.SourceURL = feedURL
		g.Articles[i] = a
	}
	return nil
}

func (g *GoogleNewsSource) excluded(publisherURL string) bool {
	if publisherURL == "" {
		return false
	}
	host := publisherURL
	if u, err := url.Parse(publisherURL); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	for _, ex := range g.ExcludeWebsites {
		ex = strings.TrimPrefix(strings.ToLower(ex), "www.")
		h := strings.TrimPrefix(strings.ToLower(host), "www.")
		if h == ex || strings.HasSuffix(h, "."+ex) {
			return true
		}
	}
	return false
}

// DownloadArticles downloads every article concurrently.
func (g *GoogleNewsSource) DownloadArticles() []*Article {
	parallel(g.cfg.MaxConcurrency, g.Articles, func(a *Article) { _ = a.Download() })
	return g.Articles
}

// feedConfig is cfg for fetching Google's public RSS feeds, which are published
// for feed readers: robots.txt (written for crawlers) is not consulted, as
// newspaper4k does not consult it either. Article downloads still honour it.
func feedConfig(cfg *Config) *Config {
	c := cfg.Clone()
	c.IgnoreRobotsTxt = true
	return c
}

// httpClient is a plain net/http client honouring the Config's network
// settings, for the few requests that do not go through Colly.
func httpClient(cfg *Config) *http.Client {
	t := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if cfg.Proxy != "" {
		if p, err := url.Parse(cfg.Proxy); err == nil {
			t.Proxy = http.ProxyURL(p)
		} else {
			// Fail every request rather than silently connecting directly.
			perr := fmt.Errorf("invalid proxy %q: %w", cfg.Proxy, err)
			t.Proxy = func(*http.Request) (*url.URL, error) { return nil, perr }
		}
	}
	if cfg.InsecureSkipVerify {
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // opt-in
	}
	return &http.Client{Transport: t, Timeout: cfg.RequestTimeout}
}

var (
	gnewsIDRe  = regexp.MustCompile(`/(?:rss/)?articles/([^/?#]+)`)
	gnewsSigRe = regexp.MustCompile(`data-n-a-sg="([^"]+)"`)
	gnewsTSRe  = regexp.MustCompile(`data-n-a-ts="([^"]+)"`)
)

// DecodeGoogleNewsURL turns a news.google.com article link into the
// publisher's URL. Older links carry the URL base64-encoded in the id; newer
// ones need a lookup against Google's own endpoint, so this may make two
// requests. A nil client uses http.DefaultClient.
func DecodeGoogleNewsURL(client *http.Client, googleURL string) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	m := gnewsIDRe.FindStringSubmatch(googleURL)
	if m == nil {
		return "", errors.New("newspaper: not a Google News article URL")
	}
	id := m[1]
	if u := decodeGNewsID(id); u != "" {
		return u, nil
	}

	// New-style id: fetch the signature and timestamp, then ask batchexecute.
	resp, err := client.Get("https://news.google.com/rss/articles/" + id)
	if err != nil {
		return "", err
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = resp.Body.Close()
	if err != nil {
		return "", err
	}
	sig, ts := gnewsSigRe.FindSubmatch(page), gnewsTSRe.FindSubmatch(page)
	if sig == nil || ts == nil {
		return "", errors.New("newspaper: Google News decoding parameters not found")
	}

	inner := fmt.Sprintf(`["garturlreq",[["X","X",["X","X"],null,null,1,1,"US:en",null,1,null,null,null,null,null,0,1],"X","X",1,[1,1,1],1,1,null,0,0,null,0],%q,%s,%q]`,
		id, ts[1], sig[1])
	req, _ := json.Marshal([][][]any{{{"Fbv4je", inner, nil, "generic"}}})
	body := "f.req=" + url.QueryEscape(string(req))
	resp, err = client.Post("https://news.google.com/_/DotsSplashUi/data/batchexecute",
		"application/x-www-form-urlencoded;charset=UTF-8", strings.NewReader(body))
	if err != nil {
		return "", err
	}
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = resp.Body.Close()
	if err != nil {
		return "", err
	}
	return parseBatchExecute(string(out))
}

// parseBatchExecute digs the URL out of a batchexecute reply:
// )]}'\n\n[["wrb.fr","Fbv4je","[\"garturlres\",\"https://…\",1]",…]]
func parseBatchExecute(reply string) (string, error) {
	parts := strings.SplitN(reply, "\n\n", 2)
	if len(parts) < 2 {
		return "", errors.New("newspaper: unexpected Google News reply")
	}
	var outer [][]any
	if err := json.NewDecoder(strings.NewReader(parts[1])).Decode(&outer); err != nil {
		return "", fmt.Errorf("newspaper: unexpected Google News reply: %w", err)
	}
	for _, row := range outer {
		if len(row) < 3 {
			continue
		}
		payload, ok := row[2].(string)
		if !ok {
			continue
		}
		var inner []any
		if json.Unmarshal([]byte(payload), &inner) == nil && len(inner) > 1 {
			if u, ok := inner[1].(string); ok && strings.HasPrefix(u, "http") {
				return u, nil
			}
		}
	}
	return "", errors.New("newspaper: URL not found in Google News reply")
}

// decodeGNewsID extracts a URL embedded directly in an old-style article id.
func decodeGNewsID(id string) string {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(id, "="))
	if err != nil {
		return ""
	}
	s := string(raw)
	i := strings.Index(s, "http")
	if i < 0 {
		return ""
	}
	end := i
	for end < len(s) && s[end] > 0x20 && s[end] < 0x7f {
		end++
	}
	u := s[i:end]
	if _, err := url.ParseRequestURI(u); err != nil {
		return ""
	}
	return u
}

func init() {
	RegisterSearchProvider(SearchProviderInfo{
		Name:  "google-news",
		Title: "Google News",
		Description: "Google News's public RSS feeds: top stories, searches, topics, places and publishers, " +
			"with links resolved to the publishers' URLs. Free and without a key, but not an official API.",
		Fields: []string{FieldKeyword, FieldTopic, FieldLocation, FieldSite, FieldCountry, FieldLanguage,
			FieldPeriod, FieldDates, FieldExclude},
		Topics: GoogleNewsTopics,
		New:    func(cfg *Config) SearchProvider { return &googleNewsProvider{cfg: cfg} },
	})
}

// googleNewsProvider is GoogleNewsSource as a SearchProvider.
type googleNewsProvider struct{ cfg *Config }

func (p *googleNewsProvider) source(q SearchQuery) (*GoogleNewsSource, GoogleNewsQuery) {
	g := NewGoogleNewsSource(p.cfg)
	if q.Country != "" {
		g.Country = q.Country
	}
	if q.Language != "" {
		g.Language = q.Language
	}
	g.Period, g.StartDate, g.EndDate, g.ExcludeWebsites = q.Period, q.Start, q.End, q.Exclude
	if q.MaxResults > 0 {
		g.MaxResults = q.MaxResults
	}
	g.DecodeURLs = !q.KeepLinks
	return g, GoogleNewsQuery{Keyword: q.Keyword, Topic: q.Topic, Location: q.Location, Site: q.Site}
}

// Check builds the feed URL, which catches what the feeds cannot answer.
func (p *googleNewsProvider) Check(q SearchQuery) error {
	g, gq := p.source(q)
	_, err := g.FeedURL(gq)
	return err
}

func (p *googleNewsProvider) Search(ctx context.Context, q SearchQuery) ([]SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g, gq := p.source(q)
	if err := g.Build(gq); err != nil {
		return nil, err
	}
	out := make([]SearchResult, len(g.Results))
	for i, r := range g.Results {
		out[i] = SearchResult{Title: r.Title, URL: r.URL, Published: r.Published, Publisher: r.Publisher,
			PublisherURL: r.PublisherURL}
		if r.GoogleURL != r.URL {
			out[i].ProviderURL = r.GoogleURL
		}
	}
	return out, nil
}
