// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rangertaha/newspaper"
)

// Search is the search section of the client configuration: the news
// search providers clients use, here on this machine; servers only crawl.
type Search struct {
	// Provider is the default provider (default: newspaper's default,
	// google-news). NEWSPAPER_PROVIDER overrides it.
	Provider string `yaml:"provider"`
	// Providers holds each provider's settings, by name.
	Providers map[string]ProviderSettings `yaml:"providers"`
}

// ProviderSettings are one provider's defaults for every search, and its
// own options.
type ProviderSettings struct {
	Country    string   `yaml:"country"`
	Language   string   `yaml:"language"`
	Period     string   `yaml:"period"`
	MaxResults int      `yaml:"max_results"`
	Exclude    []string `yaml:"exclude"`
	// Options are provider-specific settings such as api_key; ${VAR} is
	// replaced from the environment.
	Options map[string]string `yaml:"options"`
}

// check reports an unknown provider in the configuration.
func (s *Search) check() error {
	if s.Provider != "" {
		if _, err := newspaper.LookupSearchProvider(s.Provider); err != nil {
			return fmt.Errorf("search: provider: %w (have %s)", err, providerNames())
		}
	}
	for name := range s.Providers {
		if _, err := newspaper.LookupSearchProvider(name); err != nil {
			return fmt.Errorf("search: providers: %w (have %s)", err, providerNames())
		}
	}
	return nil
}

func providerNames() string {
	var names []string
	for _, p := range newspaper.SearchProviders() {
		names = append(names, p.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// SearchQuery fills q from the provider's settings: the fields q leaves
// empty, and its options. An empty provider means the configured default.
// It returns the provider to use.
func (c *Config) SearchQuery(provider string, q newspaper.SearchQuery) (string, newspaper.SearchQuery) {
	if provider == "" {
		provider = c.Search.Provider
	}
	if provider == "" {
		provider = newspaper.DefaultSearchProvider
	}
	st, ok := c.Search.Providers[provider]
	if !ok {
		return provider, q
	}
	if q.Country == "" {
		q.Country = st.Country
	}
	if q.Language == "" {
		q.Language = st.Language
	}
	if q.Period == "" && q.Start.IsZero() && q.End.IsZero() {
		q.Period = st.Period
	}
	if q.MaxResults == 0 {
		q.MaxResults = st.MaxResults
	}
	q.Exclude = append(append([]string(nil), st.Exclude...), q.Exclude...)
	if len(st.Options) > 0 {
		opts := make(map[string]string, len(st.Options)+len(q.Options))
		for k, v := range st.Options {
			opts[k] = expandEnv(v)
		}
		for k, v := range q.Options {
			opts[k] = v
		}
		q.Options = opts
	}
	return provider, q
}

// SearchNews searches with a provider on this machine, with the
// configuration's settings for it; cfg is the download configuration, nil
// for the default.
func (c *Config) SearchNews(ctx context.Context, provider string, cfg *newspaper.Config, q newspaper.SearchQuery) ([]newspaper.SearchResult, error) {
	provider, q = c.SearchQuery(provider, q)
	return newspaper.SearchNews(ctx, provider, cfg, q)
}

// Links turns search results into articles to send with AddArticles.
func Links(results []newspaper.SearchResult) []ArticleLink {
	out := make([]ArticleLink, len(results))
	for i, r := range results {
		out[i] = ArticleLink{Title: r.Title, URL: r.URL, Published: r.Published, Publisher: r.Publisher,
			PublisherURL: r.PublisherURL, Country: r.Country, Language: r.Language}
	}
	return out
}

// QueryLabel describes a search for the sources it finds, e.g.
// "google-news: heat pumps".
func QueryLabel(provider string, q newspaper.SearchQuery) string {
	var parts []string
	for _, p := range []struct{ k, v string }{{"", q.Keyword}, {"topic", q.Topic}, {"location", q.Location}, {"site", q.Site}} {
		switch {
		case p.v == "":
		case p.k == "":
			parts = append(parts, p.v)
		default:
			parts = append(parts, p.k+":"+p.v)
		}
	}
	return provider + ": " + strings.Join(parts, " ")
}
