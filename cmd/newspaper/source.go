// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper"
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

			s := newspaper.NewSourceWithConfig(site, cfg)
			err = s.BuildWith(newspaper.BuildOptions{
				OnlyHomepage: cmd.Bool("only-homepage"),
				OnlyInPath:   cmd.Bool("only-in-path"),
				Limit:        cmd.Int("limit"),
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
					return writeList(w, format, "Feeds", s.Feeds)
				case cmd.Bool("categories"):
					return writeList(w, format, "Categories", s.Categories)
				}
				return writeSource(w, format, s)
			})
		},
	}
}

func gnewsCommand() *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "keyword", Aliases: []string{"k", "q"}, Usage: "search for `TERMS`"},
		&cli.StringFlag{Name: "topic", Usage: "one of " + strings.Join(newspaper.GoogleNewsTopics, ", ")},
		&cli.StringFlag{Name: "location", Usage: "headlines for a `PLACE`"},
		&cli.StringFlag{Name: "site", Usage: "only articles from `DOMAIN`"},
		&cli.StringFlag{Name: "country", Value: "US", Usage: "country `CODE`"},
		&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Value: "en", Usage: "language `CODE`"},
		&cli.StringFlag{Name: "period", Usage: "only the last `N`h/d/m/y, e.g. 7d"},
		&cli.StringFlag{Name: "start-date", Usage: "only articles after `YYYY-MM-DD`"},
		&cli.StringFlag{Name: "end-date", Usage: "only articles before `YYYY-MM-DD`"},
		&cli.IntFlag{Name: "max-results", Aliases: []string{"n"}, Value: 100, Usage: "maximum results"},
		&cli.StringSliceFlag{Name: "exclude", Usage: "leave out `DOMAIN` (repeatable)"},
		&cli.BoolFlag{Name: "no-decode", Usage: "keep news.google.com links instead of resolving publisher URLs"},
	}
	flags = append(flags, downloadFlags()...)
	return &cli.Command{
		Name:  "gnews",
		Usage: "find articles through Google News (top stories, search, topic, location, site)",
		Flags: append(flags, networkFlags()...),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() > 0 {
				return usagef("gnews takes no arguments; use --keyword, --topic, --location, or --site")
			}
			cfg, err := configFrom(cmd)
			if err != nil {
				return err
			}
			cfg.Language = "" // --language is the Google News edition, not the parse language
			g := newspaper.NewGoogleNewsSource(cfg)
			g.Country, g.Language = cmd.String("country"), cmd.String("language")
			g.Period, g.MaxResults = cmd.String("period"), cmd.Int("max-results")
			g.ExcludeWebsites, g.DecodeURLs = cmd.StringSlice("exclude"), !cmd.Bool("no-decode")
			for _, d := range []struct {
				flag string
				dst  *time.Time
			}{{"start-date", &g.StartDate}, {"end-date", &g.EndDate}} {
				if v := cmd.String(d.flag); v != "" {
					t, err := time.Parse("2006-01-02", v)
					if err != nil {
						return usagef("--%s %q: want YYYY-MM-DD", d.flag, v)
					}
					*d.dst = t
				}
			}
			q := newspaper.GoogleNewsQuery{
				Keyword: cmd.String("keyword"), Topic: cmd.String("topic"),
				Location: cmd.String("location"), Site: cmd.String("site"),
			}
			// FeedURL checks the query without touching the network, so
			// anything it rejects is a mistake in the arguments.
			if _, err := g.FeedURL(q); err != nil {
				return usageError{err}
			}
			if err := g.Build(q); err != nil {
				return cli.Exit(err.Error(), exitRuntime)
			}
			return emit(ctx, cmd, g.Articles, func(w io.Writer, format string) error {
				switch format {
				case "json":
					return writeJSON(w, g.Results)
				case "text":
					for _, r := range g.Results {
						if _, err := fmt.Fprintln(w, r.URL); err != nil {
							return err
						}
					}
					return nil
				}
				for _, r := range g.Results {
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
