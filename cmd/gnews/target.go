// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/iptc"
	"github.com/rangertaha/newspaper/internal/ollama"
	"github.com/rangertaha/newspaper/internal/urls"
	"github.com/rangertaha/newspaper/service"
)

// news topics -u and news entities -u: what one page, or a whole site, is
// about. An article URL is read alone; a domain, or a site or section URL,
// is crawled like `gnews build` (homepage, sections, feeds, sitemaps), with
// these flags bounding the crawl, and the results are summed over the
// articles it finds.

// targetFlags are the flags both commands share for -u.
func targetFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "url", Aliases: []string{"u"}, Usage: "an article `URL`, or a domain, IP address or site URL to crawl"},
		&cli.IntFlag{Name: "limit", Aliases: []string{"n"}, Value: 30, Usage: "site: analyse at most `N` articles"},
		&cli.IntFlag{Name: "max-categories", Value: 10, Usage: "site: visit at most `N` section pages, most prominent first (0: all)"},
		&cli.BoolFlag{Name: "only-homepage", Usage: "site: take links from the homepage only"},
		&cli.BoolFlag{Name: "only-in-path", Usage: "site: keep only articles under the URL's path"},
		&cli.DurationFlag{Name: "max-age", Usage: "site: skip links dated longer ago than `DURATION` (e.g. 72h)"},
		&cli.StringFlag{Name: "since", Usage: "site: backfill stories published on or after `YYYY-MM-DD` from its archive sitemaps"},
		&cli.StringFlag{Name: "until", Usage: "site: with --since, stories published before `YYYY-MM-DD`"},
	}
}

// targetURL turns what -u was given into a URL: a URL as it is; an IP
// address (v4 or v6, with or without a port, and an optional path) as
// http://; anything else, a domain, as https://.
func targetURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "://") {
		return raw
	}
	host, rest := raw, ""
	if i := strings.IndexByte(raw, '/'); i >= 0 && !strings.HasPrefix(raw, "[") {
		host, rest = raw[:i], raw[i:]
	} else if strings.HasPrefix(raw, "[") {
		if i := strings.Index(raw, "]"); i >= 0 {
			if j := strings.IndexByte(raw[i:], '/'); j >= 0 {
				host, rest = raw[:i+j], raw[i+j:]
			}
		}
	}
	if ip := net.ParseIP(host); ip != nil { // a bare IP; v6 needs brackets
		if ip.To4() == nil {
			return "http://[" + host + "]" + rest
		}
		return "http://" + host + rest
	}
	if h, _, err := net.SplitHostPort(host); err == nil && net.ParseIP(strings.Trim(h, "[]")) != nil {
		return "http://" + host + rest
	}
	return withScheme(raw)
}

// isSiteTarget reports whether u names a whole site (no article path).
func isSiteTarget(raw string) (string, bool, error) {
	u, err := url.Parse(targetURL(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false, usagef("--url %q: want an article URL, a domain such as bbc.com, or an IP address", raw)
	}
	// A section page (example.com/sport/) is crawled like the site; only
	// a URL that looks like an article is read alone.
	return u.String(), u.Path == "" || u.Path == "/" || !urls.IsArticle(u.String()), nil
}

// targetArticles downloads and parses (with NLP) the article at the target,
// or the articles a crawl of the target site finds.
func targetArticles(cmd *cli.Command, target string) ([]*newspaper.Article, bool, error) {
	u, site, err := isSiteTarget(target)
	if err != nil {
		return nil, false, err
	}
	cfg, err := configFrom(cmd)
	if err != nil {
		return nil, false, err
	}
	links := []string{u}
	if site {
		since, until, err := buildWindow(cmd)
		if err != nil {
			return nil, false, err
		}
		s := newspaper.NewSourceWithConfig(u, cfg)
		err = s.BuildWith(newspaper.BuildOptions{
			OnlyHomepage:  cmd.Bool("only-homepage"),
			OnlyInPath:    cmd.Bool("only-in-path"),
			Limit:         cmd.Int("limit"),
			MaxCategories: cmd.Int("max-categories"),
			MaxAge:        cmd.Duration("max-age"),
			Since:         since,
			Until:         until,
		})
		if err != nil {
			return nil, true, cli.Exit(err.Error(), exitRuntime)
		}
		links = links[:0]
		for _, a := range s.Articles {
			links = append(links, a.URL)
		}
		if len(links) == 0 {
			return nil, true, cli.Exit(fmt.Sprintf("%s: the crawl found no articles", u), exitRuntime)
		}
		site = true
	}
	var out []*newspaper.Article
	for i, a := range newspaper.FetchArticles(links, cfg, cmd.Int("threads")) {
		if a == nil || !a.IsParsed() || a.Text == "" {
			if !site {
				msg := "no article text"
				if a != nil && a.DownloadError != "" {
					msg = a.DownloadError
				}
				return nil, false, cli.Exit(fmt.Sprintf("%s: %s", links[i], clean(msg)), exitRuntime)
			}
			continue
		}
		_ = a.NLP()
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, site, cli.Exit(fmt.Sprintf("%s: none of the %d links had article text", u, len(links)), exitRuntime)
	}
	return out, site, nil
}

// ---- entities ----

type entityCount struct {
	Text     string `json:"text"`
	Type     string `json:"type"`
	Articles int    `json:"articles"` // articles mentioning it
	Mentions int    `json:"mentions"`
}

func entitiesCommand() *cli.Command {
	flags := append(targetFlags(),
		&cli.StringFlag{Name: "type", Usage: "only `TYPE`: PERSON, ORG, LOCATION, EVENT or MISC"},
		&cli.IntFlag{Name: "top", Aliases: []string{"k"}, Value: 25, Usage: "show the `N` entities found in the most articles (0: all)"},
		&cli.IntFlag{Name: "threads", Aliases: []string{"t"}, Value: 8, Usage: "parallel downloads"},
		&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Usage: "language `CODE` (default: detect)"},
		&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty or json"},
	)
	return &cli.Command{
		Name:    "entities",
		Aliases: []string{"entity", "e"},
		Usage:   "the named entities (people, organizations, places) in an article, or across a site's articles",
		UsageText: "gnews entities -u URL      the entities in one article\n" +
			"gnews entities -u DOMAIN   crawl the site and count entities across its articles",
		Flags: append(flags, networkFlags()...),
		Action: func(_ context.Context, cmd *cli.Command) error {
			target := cmd.String("url")
			if target == "" {
				return usagef("entities needs --url (-u) URL or DOMAIN")
			}
			format := cmd.String("output-format")
			if format != "pretty" && format != "json" {
				return usagef("--output-format %q: want pretty or json", format)
			}
			typ := strings.ToUpper(cmd.String("type"))
			switch typ {
			case "", "PERSON", "ORG", "LOCATION", "EVENT", "MISC":
			default:
				return usagef("--type %q: want PERSON, ORG, LOCATION, EVENT or MISC", cmd.String("type"))
			}
			arts, _, err := targetArticles(cmd, target)
			if err != nil {
				return err
			}
			list := countEntities(arts, typ)
			if k := cmd.Int("top"); k > 0 && len(list) > k {
				list = list[:k]
			}
			w := cmd.Root().Writer
			if format == "json" {
				return json.NewEncoder(w).Encode(map[string]any{"target": target, "articles": len(arts), "entities": list})
			}
			return writeEntities(w, target, len(arts), list)
		},
	}
}

// countEntities sums entities over articles: one entry per type and name
// (case folded), by the articles mentioning it, then mentions.
func countEntities(arts []*newspaper.Article, typ string) []entityCount {
	byKey := map[string]*entityCount{}
	for _, a := range arts {
		seen := map[string]bool{}
		for _, e := range a.Entities {
			if typ != "" && e.Type != typ {
				continue
			}
			key := e.Type + "\x00" + strings.ToLower(e.Text)
			c := byKey[key]
			if c == nil {
				c = &entityCount{Text: e.Text, Type: e.Type}
				byKey[key] = c
			}
			c.Mentions += max(e.Count, 1)
			if !seen[key] {
				seen[key] = true
				c.Articles++
			}
		}
	}
	out := make([]entityCount, 0, len(byKey))
	for _, c := range byKey {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Articles != out[j].Articles {
			return out[i].Articles > out[j].Articles
		}
		if out[i].Mentions != out[j].Mentions {
			return out[i].Mentions > out[j].Mentions
		}
		return out[i].Text < out[j].Text
	})
	return out
}

func writeEntities(w io.Writer, target string, n int, list []entityCount) error {
	_, _ = fmt.Fprintf(w, "%s: %d article%s\n\n", target, n, plural(n))
	if len(list) == 0 {
		_, err := fmt.Fprintln(w, "no named entities found")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TYPE\tNAME\tARTICLES\tMENTIONS")
	for _, e := range list {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%d\t%d\n", e.Type, e.Text, e.Articles, e.Mentions)
	}
	return tw.Flush()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ---- topics ----

type topicScore struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Path     string  `json:"path"`  // broader topics first, e.g. "economy > economic sector > energy"
	Score    float32 `json:"score"` // cosine similarity to the article (or the site's mean)
	Articles int     `json:"articles,omitempty"`
}

// topicsForTarget is `gnews topics -u`: the IPTC Media Topics closest to the
// article, or to the mean of a site's articles (with how many of them carry
// each as a tag), by embeddings from a local Ollama.
func topicsForTarget(ctx context.Context, cmd *cli.Command) error {
	format := cmd.String("output-format")
	if format != "pretty" && format != "json" {
		return usagef("--output-format %q: want pretty or json", format)
	}
	arts, site, err := targetArticles(cmd, cmd.String("url"))
	if err != nil {
		return err
	}
	c := ollama.New(cmd.String("ollama-url"))
	model := cmd.String("model")
	topics, err := iptcVectors(ctx, c, model)
	if err != nil {
		return cli.Exit("ollama: "+err.Error()+" (is it running? --ollama-url)", exitRuntime)
	}
	texts := make([]string, len(arts))
	for i, a := range arts {
		text := a.Text
		if len(text) > 1200 {
			text = text[:1200]
		}
		texts[i] = "classification: " + strings.Join([]string{a.Title, a.Description, text}, "\n")
	}
	var vecs [][]float32
	for i := 0; i < len(texts); i += 32 {
		v, err := c.Embed(ctx, model, texts[i:min(i+32, len(texts))])
		if err != nil {
			return cli.Exit("ollama: "+err.Error(), exitRuntime)
		}
		vecs = append(vecs, v...)
	}
	tagged := map[string]int{}
	if site {
		for _, v := range vecs {
			for _, t := range service.Classify(v, topics, 0.5) {
				tagged[t.Code]++
			}
		}
	}
	k := cmd.Int("topics")
	var list []topicScore
	for _, t := range service.TopTopics(service.Mean(vecs), topics, max(k, 1)) {
		list = append(list, topicInfo(t.Code, t.Score, tagged[t.Code]))
	}
	w := cmd.Root().Writer
	target := cmd.String("url")
	if format == "json" {
		return json.NewEncoder(w).Encode(map[string]any{"target": target, "articles": len(arts), "model": model,
			"taxonomy": "IPTC Media Topics " + iptc.Released(), "topics": list})
	}
	_, _ = fmt.Fprintf(w, "%s: %d article%s, IPTC Media Topics\n\n", target, len(arts), plural(len(arts)))
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	head := "SCORE\tCODE\tTOPIC"
	if site {
		head += "\tARTICLES"
	}
	_, _ = fmt.Fprintln(tw, head)
	for _, t := range list {
		line := fmt.Sprintf("%.3f\t%s\t%s", t.Score, t.Code, t.Path)
		if site {
			line += fmt.Sprintf("\t%d", t.Articles)
		}
		_, _ = fmt.Fprintln(tw, line)
	}
	return tw.Flush()
}

func topicInfo(code string, score float32, articles int) topicScore {
	ts := topicScore{Code: code, Score: score, Articles: articles}
	var names []string
	for _, p := range iptc.Path(code) {
		names = append(names, p.Name("en"))
	}
	if len(names) > 0 {
		ts.Name = names[len(names)-1]
	}
	ts.Path = strings.Join(names, " > ")
	return ts
}

// iptcVectors returns every IPTC topic's embedding under model, from a
// file in the user cache dir; the first run embeds them (about a thousand
// short texts) and writes it.
func iptcVectors(ctx context.Context, c *ollama.Client, model string) (map[string][]float32, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	file := filepath.Join(dir, "newspaper", "iptc-"+iptc.Released()+"-"+strings.NewReplacer("/", "_", ":", "_").Replace(model)+".json")
	if b, err := os.ReadFile(file); err == nil {
		var have map[string][]float32
		if json.Unmarshal(b, &have) == nil && len(have) == len(iptc.Topics()) {
			return have, nil
		}
	}
	all := iptc.Topics()
	have := make(map[string][]float32, len(all))
	for i := 0; i < len(all); i += 64 {
		batch := all[i:min(i+64, len(all))]
		texts := make([]string, len(batch))
		for j := range batch {
			texts[j] = "classification: " + batch[j].Text()
		}
		vecs, err := c.Embed(ctx, model, texts)
		if err != nil {
			return nil, err
		}
		if len(vecs) != len(batch) {
			return nil, errors.New("ollama returned the wrong number of embeddings")
		}
		for j, v := range vecs {
			have[batch[j].Code] = v
		}
	}
	if b, err := json.Marshal(have); err == nil {
		_ = os.MkdirAll(filepath.Dir(file), 0o755)
		_ = os.WriteFile(file, b, 0o644)
	}
	return have, nil
}
