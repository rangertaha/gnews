// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// News search providers find articles by subject rather than by site.
// Each is a plugin: it registers itself with RegisterSearchProvider, usually
// from an init function, and is then available by name to SearchNews, the
// search command, the service's search and discovery jobs, and the MCP
// tools. Two are built in: "google-news" (the default) and "gdelt".

// DefaultSearchProvider is the provider used when none is named.
const DefaultSearchProvider = "google-news"

// SearchQuery is a news search. Providers support different fields; see
// SearchProviderInfo.Fields.
type SearchQuery struct {
	Keyword  string `json:"keyword,omitempty"`  // words to search for
	Topic    string `json:"topic,omitempty"`    // one of the provider's Topics
	Location string `json:"location,omitempty"` // headlines for a place, e.g. "Berlin"
	Site     string `json:"site,omitempty"`     // only this publisher's domain
	Country  string `json:"country,omitempty"`  // ISO-3166 code
	Language string `json:"language,omitempty"` // ISO-639-1 code
	// Period limits results to the last N hours, days, months or years,
	// e.g. "12h" or "7d". Start and End give a date range instead.
	Period     string    `json:"period,omitempty"`
	Start      time.Time `json:"start,omitempty"`
	End        time.Time `json:"end,omitempty"`
	MaxResults int       `json:"max_results,omitempty"` // 0 for the provider's default
	Exclude    []string  `json:"exclude,omitempty"`     // publisher domains to leave out
	// KeepLinks keeps the provider's own links instead of resolving them to
	// the publishers' URLs, where the provider needs that (faster).
	KeepLinks bool `json:"keep_links,omitempty"`
	// Options are provider-specific settings, such as an API key, usually
	// from the providers section of the client configuration.
	Options map[string]string `json:"-"`
}

// SearchResult is one article a provider found.
type SearchResult struct {
	Title        string    `json:"title"`
	URL          string    `json:"url"` // the publisher's article URL, when known
	Published    time.Time `json:"published,omitzero"`
	Publisher    string    `json:"publisher,omitempty"`
	PublisherURL string    `json:"publisher_url,omitempty"` // the publisher's home page
	Language     string    `json:"language,omitempty"`      // as the provider gives it
	Country      string    `json:"country,omitempty"`       // the publisher's, as the provider gives it
	ProviderURL  string    `json:"provider_url,omitempty"`  // the provider's own link, if different
}

// Domain is the result's publisher domain, without "www.": from
// PublisherURL, else from URL.
func (r SearchResult) Domain() string {
	for _, raw := range []string{r.PublisherURL, r.URL} {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
		}
	}
	return ""
}

// SearchProvider searches for news. Implementations may also implement
// SearchQueryChecker.
type SearchProvider interface {
	Search(ctx context.Context, q SearchQuery) ([]SearchResult, error)
}

// SearchQueryChecker is implemented by providers that check a query beyond
// the fields and topics in their SearchProviderInfo, without the network.
type SearchQueryChecker interface {
	Check(q SearchQuery) error
}

// The SearchQuery fields, as SearchProviderInfo.Fields names them.
const (
	FieldKeyword  = "keyword"
	FieldTopic    = "topic"
	FieldLocation = "location"
	FieldSite     = "site"
	FieldCountry  = "country"
	FieldLanguage = "language"
	FieldPeriod   = "period"
	FieldDates    = "dates" // Start and End
	FieldExclude  = "exclude"
)

// SearchProviderInfo describes a provider for RegisterSearchProvider.
type SearchProviderInfo struct {
	Name        string   `json:"name"`  // lower case, e.g. "google-news"
	Title       string   `json:"title"` // e.g. "Google News"
	Description string   `json:"description"`
	Fields      []string `json:"fields"`           // the SearchQuery fields it supports
	Topics      []string `json:"topics,omitempty"` // for the topic field
	// New returns the provider for cfg's network settings.
	New func(cfg *Config) SearchProvider `json:"-"`
}

// Supports reports whether the provider understands field f.
func (i SearchProviderInfo) Supports(f string) bool { return slices.Contains(i.Fields, f) }

var (
	providersMu sync.RWMutex
	providers   = map[string]SearchProviderInfo{}
)

// RegisterSearchProvider makes a provider available by name. It panics if
// the name is taken or info is incomplete, as database/sql.Register does.
func RegisterSearchProvider(info SearchProviderInfo) {
	providersMu.Lock()
	defer providersMu.Unlock()
	if info.Name == "" || info.New == nil {
		panic("newspaper: RegisterSearchProvider needs a name and New")
	}
	if _, dup := providers[info.Name]; dup {
		panic("newspaper: search provider " + info.Name + " registered twice")
	}
	providers[info.Name] = info
}

// SearchProviders lists the registered providers, by name.
func SearchProviders() []SearchProviderInfo {
	providersMu.RLock()
	defer providersMu.RUnlock()
	out := make([]SearchProviderInfo, 0, len(providers))
	for _, p := range providers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ErrUnknownProvider is returned for a provider name nothing registered.
var ErrUnknownProvider = errors.New("newspaper: unknown search provider")

// LookupSearchProvider returns a provider's description; "" names the
// default.
func LookupSearchProvider(name string) (SearchProviderInfo, error) {
	if name == "" {
		name = DefaultSearchProvider
	}
	providersMu.RLock()
	defer providersMu.RUnlock()
	info, ok := providers[name]
	if !ok {
		names := make([]string, 0, len(providers))
		for n := range providers {
			names = append(names, n)
		}
		sort.Strings(names)
		return info, fmt.Errorf("%w %q (have %s)", ErrUnknownProvider, name, strings.Join(names, ", "))
	}
	return info, nil
}

// CheckSearchQuery checks q against a provider without the network: the
// fields it supports, its topics, the period's form, and the provider's own
// checks.
func CheckSearchQuery(provider string, q SearchQuery) error {
	info, err := LookupSearchProvider(provider)
	if err != nil {
		return err
	}
	set := map[string]bool{
		FieldKeyword: q.Keyword != "", FieldTopic: q.Topic != "", FieldLocation: q.Location != "",
		FieldSite: q.Site != "", FieldCountry: q.Country != "", FieldLanguage: q.Language != "",
		FieldPeriod: q.Period != "", FieldDates: !q.Start.IsZero() || !q.End.IsZero(), FieldExclude: len(q.Exclude) > 0,
	}
	for _, f := range []string{FieldKeyword, FieldTopic, FieldLocation, FieldSite, FieldCountry, FieldLanguage, FieldPeriod, FieldDates, FieldExclude} {
		if set[f] && !info.Supports(f) {
			return fmt.Errorf("newspaper: %s does not support %s (it supports %s)", info.Title, f, strings.Join(info.Fields, ", "))
		}
	}
	if q.Period != "" && !periodRe.MatchString(q.Period) {
		return fmt.Errorf("newspaper: invalid period %q: want a number and h, d, m or y, e.g. 12h or 7d", q.Period)
	}
	if q.Topic != "" && !slices.ContainsFunc(info.Topics, func(t string) bool { return strings.EqualFold(t, q.Topic) }) {
		return fmt.Errorf("newspaper: %s has no topic %q (want one of %s)", info.Title, q.Topic, strings.Join(info.Topics, ", "))
	}
	if q.MaxResults < 0 {
		return errors.New("newspaper: max results must not be negative")
	}
	if c, ok := info.New(nil).(SearchQueryChecker); ok {
		return c.Check(q)
	}
	return nil
}

// SearchNews runs q on the named provider ("" for the default), after
// CheckSearchQuery. A nil cfg uses DefaultConfig.
func SearchNews(ctx context.Context, provider string, cfg *Config, q SearchQuery) ([]SearchResult, error) {
	if err := CheckSearchQuery(provider, q); err != nil {
		return nil, err
	}
	info, _ := LookupSearchProvider(provider)
	if cfg == nil {
		cfg = DefaultConfig()
	}
	return info.New(cfg).Search(ctx, q)
}

// SearchArticles returns an Article, not yet downloaded, for each result.
func SearchArticles(results []SearchResult, cfg *Config) []*Article {
	out := make([]*Article, len(results))
	for i, r := range results {
		out[i] = NewArticleWithConfig(r.URL, cfg)
	}
	return out
}

// excludedDomain reports whether host is one of the domains, or under one.
func excludedDomain(host string, domains []string) bool {
	if u, err := url.Parse(host); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	h := strings.TrimPrefix(strings.ToLower(host), "www.")
	if h == "" {
		return false
	}
	for _, ex := range domains {
		ex = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ex)), "www.")
		if ex != "" && (h == ex || strings.HasSuffix(h, "."+ex)) {
			return true
		}
	}
	return false
}

// Publisher is a news site found in search results.
type Publisher struct {
	Domain  string `json:"domain"`
	Name    string `json:"name"`
	URL     string `json:"url"` // home page
	Country string `json:"country,omitempty"`
	Stories int    `json:"stories"` // results from it
}

// Publishers groups results by publisher domain, most stories first.
func Publishers(results []SearchResult) []Publisher {
	byDomain := map[string]*Publisher{}
	var order []string
	for _, r := range results {
		d := r.Domain()
		if d == "" {
			continue
		}
		p, ok := byDomain[d]
		if !ok {
			home := r.PublisherURL
			if home == "" {
				home = "https://" + d + "/"
			}
			p = &Publisher{Domain: d, Name: r.Publisher, URL: home, Country: r.Country}
			byDomain[d] = p
			order = append(order, d)
		}
		p.Stories++
	}
	out := make([]Publisher, len(order))
	for i, d := range order {
		out[i] = *byDomain[d]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Stories > out[j].Stories })
	return out
}
