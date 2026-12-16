// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/client"
)

// downloadFlags turn a URL-discovery command into an article extractor.
func downloadFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{Name: "download", Aliases: []string{"d"}, Usage: "download and parse the articles found, and print them instead of URLs"},
		&cli.BoolFlag{Name: "skip-nlp", Usage: "with --download: skip keywords, summary and entities"},
		&cli.BoolFlag{Name: "keep-all", Usage: "with --download: keep pages that do not look like full articles"},
		&cli.IntFlag{Name: "threads", Aliases: []string{"t"}, Value: 10, Usage: "parallel downloads"},
		&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty, json, or text (one URL per line); with --download also jsonl and csv"},
		&cli.StringFlag{Name: "output-file", Aliases: []string{"o"}, Usage: "write to `FILE` instead of stdout"},
		dbFlag(),
	}
}

// windowFlags make a build a backfill of a past period.
func windowFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "since", Usage: "backfill: stories published on or after `YYYY-MM-DD`, from the site's archive sitemaps"},
		&cli.StringFlag{Name: "until", Usage: "backfill: stories published before `YYYY-MM-DD` (default: now)"},
	}
}

// buildWindow reads --since and --until.
func buildWindow(cmd *cli.Command) (since, until time.Time, err error) {
	if since, err = parseDay(cmd.String("since")); err != nil {
		return since, until, usagef("--since: %v", err)
	}
	if until, err = parseDay(cmd.String("until")); err != nil {
		return since, until, usagef("--until: %v", err)
	}
	if since.IsZero() && !until.IsZero() {
		return since, until, usagef("--until needs --since")
	}
	if !until.IsZero() && !until.After(since) {
		return since, until, usagef("--until must be after --since")
	}
	return since, until, nil
}

// backfillCommand is build with a window: it downloads, extracts and (with
// --db) saves a site's stories from a past period.
func backfillCommand() *cli.Command {
	b := buildCommand()
	b.Name, b.Aliases = "backfill", nil
	b.Usage = "download a news site's stories from a past period, found in its archive sitemaps"
	b.Description = "Reads the site's sitemaps for the stories published between --since and --until\n" +
		"(default: now), downloads and extracts them, and prints them or, with --db, saves\n" +
		"them. Only stories dated inside the window are kept. Example:\n\n" +
		"   news backfill https://www.theguardian.com --since 2026-11-01 --until 2026-12-01 --db news.db"
	action := b.Action
	b.Action = func(ctx context.Context, cmd *cli.Command) error {
		if cmd.String("since") == "" {
			return usagef("backfill needs --since YYYY-MM-DD")
		}
		if err := cmd.Set("download", "true"); err != nil {
			return err
		}
		return action(ctx, cmd)
	}
	return b
}

func buildCommand() *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Usage: "language `CODE` for parsing articles (default: detect)"},
		&cli.BoolFlag{Name: "feeds", Usage: "list only the RSS/Atom feeds"},
		&cli.BoolFlag{Name: "categories", Usage: "list only the category (section) pages"},
		&cli.IntFlag{Name: "limit", Aliases: []string{"n"}, Usage: "keep at most `N` articles"},
		&cli.BoolFlag{Name: "only-homepage", Usage: "take links from the homepage only"},
		&cli.BoolFlag{Name: "only-in-path", Usage: "keep only articles under the given URL's path"},
		&cli.BoolFlag{Name: "memoize", Usage: "remember returned URLs and skip them on the next run"},
		&cli.StringFlag{Name: "cache-dir", Usage: "where --memoize keeps its state (default: user cache dir)"},
	}
	flags = append(flags, windowFlags()...)
	flags = append(flags, downloadFlags()...)
	return &cli.Command{
		Name:      "build",
		Aliases:   []string{"source"},
		Usage:     "discover a news site's categories, feeds, and article URLs",
		ArgsUsage: "SITE_URL",
		Flags:     append(flags, networkFlags()...),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() != 1 || strings.TrimSpace(cmd.Args().First()) == "" {
				return usagef("build takes exactly one site URL")
			}
			site := withScheme(cmd.Args().First())
			if u, err := url.Parse(site); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return usagef("%q is not a site URL: want e.g. https://www.bbc.com", cmd.Args().First())
			}
			if cmd.Bool("feeds") && cmd.Bool("categories") {
				return usagef("use only one of --feeds, --categories")
			}
			cfg, err := configFrom(cmd)
			if err != nil {
				return err
			}
			cfg.MemoizeArticles = cmd.Bool("memoize")
			cfg.CacheDir = cmd.String("cache-dir")

			since, until, err := buildWindow(cmd)
			if err != nil {
				return err
			}
			s := newspaper.NewSourceWithConfig(site, cfg)
			err = s.BuildWith(newspaper.BuildOptions{
				OnlyHomepage: cmd.Bool("only-homepage"),
				OnlyInPath:   cmd.Bool("only-in-path"),
				Limit:        cmd.Int("limit"),
				Since:        since,
				Until:        until,
			})
			if err != nil {
				return cli.Exit(err.Error(), exitRuntime)
			}
			if st, err := openStore(cmd); err != nil {
				return err
			} else if st != nil {
				_, err := st.SaveSource(s)
				_ = st.Close()
				if err != nil {
					return cli.Exit("saving to database: "+err.Error(), exitRuntime)
				}
			}
			return emit(ctx, cmd, s.Articles, func(w io.Writer, format string) error {
				switch {
				case cmd.Bool("feeds"):
					return writeList(w, format, "Feeds", append(slices.Clone(s.Feeds), s.NewsSitemaps...))
				case cmd.Bool("categories"):
					return writeList(w, format, "Categories", s.Categories)
				}
				return writeSource(w, format, s)
			})
		},
	}
}

// searchCommand is "news search"; with hidden set it is the old
// "news gnews", which always uses Google News.
func searchCommand(name string, hidden bool) *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "provider", Aliases: []string{"p"}, Sources: cli.EnvVars("NEWSPAPER_PROVIDER"),
			Usage: "search `PROVIDER` (see news providers; default: client.yaml's, else google-news)"},
		&cli.StringFlag{Name: "keyword", Aliases: []string{"k", "q"}, Usage: "search for `TERMS` (or give them as arguments)"},
		&cli.StringFlag{Name: "topic", Usage: "a provider `TOPIC`, e.g. SCIENCE (see news providers)"},
		&cli.StringFlag{Name: "location", Usage: "headlines for a `PLACE`"},
		&cli.StringFlag{Name: "site", Usage: "only articles from `DOMAIN`"},
		&cli.StringFlag{Name: "country", Usage: "country `CODE` (provider default when empty)"},
		&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Usage: "language `CODE` (provider default when empty)"},
		&cli.StringFlag{Name: "period", Usage: "only the last `N`h/d/m/y, e.g. 7d"},
		&cli.StringFlag{Name: "start-date", Usage: "only articles after `YYYY-MM-DD`"},
		&cli.StringFlag{Name: "end-date", Usage: "only articles before `YYYY-MM-DD`"},
		&cli.IntFlag{Name: "max-results", Aliases: []string{"n"}, Usage: "maximum results (provider default when 0)"},
		&cli.StringSliceFlag{Name: "exclude", Usage: "leave out `DOMAIN` (repeatable)"},
		&cli.BoolFlag{Name: "keep-links", Aliases: []string{"no-decode"}, Usage: "keep the provider's links instead of resolving publisher URLs (faster)"},
		&cli.BoolFlag{Name: "publishers", Usage: "list the publishers found, with how many stories each had, instead of the stories"},
		&cli.BoolFlag{Name: "save", Usage: "send the results to a server (--server), which saves the articles and crawls their sites from then on"},
	}
	flags = append(flags, serverFlags()...)
	flags = append(flags, downloadFlags()...)
	return &cli.Command{
		Name:      name,
		Hidden:    hidden,
		Usage:     "find news articles by subject, topic, place or publisher, through a search provider",
		ArgsUsage: "[WORDS...]",
		Description: "Searches a news search provider here, on this machine (Google News by default;\n" +
			"see news providers and the search section of client.yaml), and lists the\n" +
			"stories found, or downloads them with --download. --publishers lists the publishers\n" +
			"instead. --save sends the results to a newspaper server, which saves the articles\n" +
			"and from then on crawls their sites as news sources (see news sources).",
		Flags: append(flags, networkFlags()...),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			provider := cmd.String("provider")
			if hidden {
				provider = "google-news"
			}
			if cmd.Bool("save") && (cmd.Bool("publishers") || cmd.Bool("download")) {
				return usagef("--save goes without --publishers and --download")
			}
			ccfg, err := client.LoadConfig(cmd.String("client-config"))
			if err != nil {
				return cli.Exit(err.Error(), exitUsage)
			}
			cfg, err := configFrom(cmd)
			if err != nil {
				return err
			}
			cfg.Language = "" // --language is the search's, not the parse language
			keyword := cmd.String("keyword")
			if args := strings.Join(cmd.Args().Slice(), " "); args != "" {
				if keyword != "" {
					return usagef("give the search words as arguments or with --keyword, not both")
				}
				keyword = args
			}
			q := newspaper.SearchQuery{
				Keyword: keyword, Topic: cmd.String("topic"), Location: cmd.String("location"),
				Site: cmd.String("site"), Country: cmd.String("country"), Language: cmd.String("language"),
				Period: cmd.String("period"), MaxResults: cmd.Int("max-results"),
				Exclude: cmd.StringSlice("exclude"), KeepLinks: cmd.Bool("keep-links") || cmd.Bool("publishers"),
			}
			for _, d := range []struct {
				flag string
				dst  *time.Time
			}{{"start-date", &q.Start}, {"end-date", &q.End}} {
				if v := cmd.String(d.flag); v != "" {
					t, err := time.Parse("2006-01-02", v)
					if err != nil {
						return usagef("--%s %q: want YYYY-MM-DD", d.flag, v)
					}
					*d.dst = t
				}
			}
			provider, q = ccfg.SearchQuery(provider, q)
			// The check needs no network, so what it rejects is a mistake in
			// the arguments.
			if err := newspaper.CheckSearchQuery(provider, q); err != nil {
				return usageError{err}
			}
			results, err := newspaper.SearchNews(ctx, provider, cfg, q)
			if err != nil {
				return cli.Exit(err.Error(), exitRuntime)
			}
			if cmd.Bool("publishers") {
				return writePublishers(cmd, newspaper.Publishers(results))
			}
			err = emit(ctx, cmd, newspaper.SearchArticles(results, cfg), func(w io.Writer, format string) error {
				switch format {
				case "json":
					return writeJSON(w, results)
				case "text":
					for _, r := range results {
						if _, err := fmt.Fprintln(w, r.URL); err != nil {
							return err
						}
					}
					return nil
				}
				for _, r := range results {
					date := ""
					if !r.Published.IsZero() {
						date = r.Published.Format("2006-01-02") + "  "
					}
					if _, err := fmt.Fprintf(w, "%s%s\n  %s — %s\n", date, r.Title, r.Publisher, r.URL); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil || !cmd.Bool("save") || len(results) == 0 {
				return err
			}
			return saveResults(ctx, cmd, client.QueryLabel(provider, q), client.Links(results), false)
		},
	}
}

func writePublishers(cmd *cli.Command, pubs []newspaper.Publisher) error {
	w := cmd.Root().Writer
	switch cmd.String("output-format") {
	case "json":
		return writeJSON(w, pubs)
	case "text":
		for _, p := range pubs {
			if _, err := fmt.Fprintln(w, p.URL); err != nil {
				return err
			}
		}
		return nil
	}
	for _, p := range pubs {
		if _, err := fmt.Fprintf(w, "%4d  %-32s %s\n", p.Stories, truncateCell(p.Domain, 32), p.Name); err != nil {
			return err
		}
	}
	return nil
}

func truncateCell(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func providersCommand() *cli.Command {
	return &cli.Command{
		Name:  "providers",
		Usage: "list the news search providers",
		Flags: []cli.Flag{&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty or json"}},
		Action: func(_ context.Context, cmd *cli.Command) error {
			ps := newspaper.SearchProviders()
			w := cmd.Root().Writer
			if cmd.String("output-format") == "json" {
				return writeJSON(w, ps)
			}
			for _, p := range ps {
				def := ""
				if p.Name == newspaper.DefaultSearchProvider {
					def = " (default)"
				}
				_, _ = fmt.Fprintf(w, "%s%s — %s\n  %s\n  supports: %s\n", p.Name, def, p.Title, p.Description, strings.Join(p.Fields, ", "))
				if len(p.Topics) > 0 {
					_, _ = fmt.Fprintf(w, "  topics: %s\n", strings.Join(p.Topics, ", "))
				}
			}
			return nil
		},
	}
}

// emit writes either the discovered listing or, with --download, the
// downloaded and parsed articles.
func emit(ctx context.Context, cmd *cli.Command, arts []*newspaper.Article, listing func(io.Writer, string) error) error {
	root := cmd.Root()
	format := cmd.String("output-format")
	download := cmd.Bool("download")
	if download && !validFormat(format) || !download && format != "pretty" && format != "json" && format != "text" {
		return usagef("--output-format %q is not available here", format)
	}

	failed := 0
	if download {
		var kept []*newspaper.Article
		parallel(cmd.Int("threads"), arts, func(a *newspaper.Article) {
			if ctx.Err() != nil {
				return
			}
			if err := a.Download(); err != nil {
				return
			}
			if err := a.Parse(); err != nil || !a.HasContent() {
				return
			}
			if !cmd.Bool("skip-nlp") {
				_ = a.NLP()
			}
		})
		for _, a := range arts {
			switch {
			case a.DownloadState != newspaper.Success || !a.IsParsed() || !a.HasContent():
				failed++
				msg := a.DownloadError
				if msg == "" {
					msg = newspaper.ErrNoContent.Error()
				}
				_, _ = fmt.Fprintf(root.ErrWriter, "newspaper: %s: %s\n", a.URL, clean(msg))
			case cmd.Bool("keep-all") || a.IsValidBody():
				kept = append(kept, a)
			}
		}
		arts = kept
		if err := saveArticles(cmd, arts); err != nil {
			return err
		}
	}

	out, closeOut, err := openOutput(cmd.String("output-file"), root.Writer)
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	if download {
		err = writeArticles(out, format, arts)
	} else {
		err = listing(out, format)
	}
	if cerr := closeOut(); err == nil {
		err = cerr
	}
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	if failed > 0 && len(arts) == 0 {
		return errSomeFailed
	}
	return nil
}

func writeSource(w io.Writer, format string, s *newspaper.Source) error {
	switch format {
	case "json":
		return writeJSON(w, s)
	case "text":
		return writeList(w, format, "", s.ArticleURLs())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  (%s)\n", s.URL, s.Brand)
	if s.Description != "" {
		fmt.Fprintf(&b, "%s\n", s.Description)
	}
	section := func(title string, items []string) {
		fmt.Fprintf(&b, "\n%s (%d)\n", title, len(items))
		for _, it := range items {
			fmt.Fprintf(&b, "  %s\n", it)
		}
	}
	section("Categories", s.Categories)
	section("Feeds", s.Feeds)
	section("News sitemaps", s.NewsSitemaps)
	section("Articles", s.ArticleURLs())
	_, err := io.WriteString(w, b.String())
	return err
}

func writeList(w io.Writer, format, title string, items []string) error {
	if items == nil {
		items = []string{}
	}
	if format == "json" {
		return writeJSON(w, items)
	}
	var b strings.Builder
	if format == "pretty" && title != "" {
		fmt.Fprintf(&b, "%s (%d)\n", title, len(items))
	}
	for _, it := range items {
		if format == "pretty" {
			b.WriteString("  ")
		}
		b.WriteString(it + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	return enc.Encode(v)
}
