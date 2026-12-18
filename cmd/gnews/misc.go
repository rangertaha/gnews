// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/urfave/cli/v3"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/internal/ollama"
)

func fulltextCommand() *cli.Command {
	return &cli.Command{
		Name:      "fulltext",
		Usage:     "print the article body of an HTML file (no network)",
		ArgsUsage: "[FILE|-]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Usage: "language `CODE` (default: detect, else en)"},
		},
		Action: func(_ context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() > 1 {
				return usagef("fulltext takes one file (or - for stdin)")
			}
			name := cmd.Args().First()
			if name == "" {
				name = "-"
			}
			html, err := readInput(name, cmd.Root().Reader)
			if err != nil {
				return cli.Exit(err.Error(), exitRuntime)
			}
			_, err = fmt.Fprintln(cmd.Root().Writer, newspaper.Fulltext(html, cmd.String("language")))
			return err
		},
	}
}

func topicsCommand() *cli.Command {
	flags := []cli.Flag{
		&cli.IntFlag{Name: "topics", Aliases: []string{"k"}, Value: 5, Usage: "number of topics"},
		&cli.IntFlag{Name: "words", Aliases: []string{"w"}, Value: 8, Usage: "words shown per topic"},
		&cli.StringFlag{Name: "urls-from-file", Aliases: []string{"uf"}, Usage: "read URLs from `FILE`, one per line"},
		&cli.BoolFlag{Name: "urls-from-stdin", Aliases: []string{"us"}, Usage: "read URLs from stdin"},
		&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Usage: "language `CODE` (default: detect)"},
		&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty or json"},
		&cli.IntFlag{Name: "threads", Aliases: []string{"t"}, Value: 8, Usage: "parallel downloads"},
		&cli.StringFlag{Name: "ollama-url", Value: ollama.DefaultURL, Usage: "with --url: the Ollama API that embeds the articles"},
		&cli.StringFlag{Name: "model", Value: "nomic-embed-text", Usage: "with --url: the Ollama embedding `MODEL`"},
	}
	flags = append(flags, targetFlags()...)
	return &cli.Command{
		Name:  "topics",
		Usage: "the IPTC topics of an article or a site (--url), or the latent topics (LDA) across several articles",
		UsageText: "gnews topics -u URL         the IPTC Media Topics closest to one article\n" +
			"gnews topics -u DOMAIN      crawl the site; its topics across its articles\n" +
			"gnews topics URL URL...     latent topics (LDA) across the articles",
		ArgsUsage: "URL...",
		Flags:     append(flags, networkFlags()...),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.String("url") != "" {
				return topicsForTarget(ctx, cmd)
			}
			root := cmd.Root()
			list, err := collectURLs(cmd, root.Reader)
			if err != nil {
				return err
			}
			if len(list) < 2 {
				return usagef("topics needs at least two article URLs")
			}
			format := cmd.String("output-format")
			if format != "pretty" && format != "json" {
				return usagef("--output-format %q: want pretty or json", format)
			}
			cfg, err := configFrom(cmd)
			if err != nil {
				return err
			}
			arts := newspaper.FetchArticles(list, cfg, cfg.MaxConcurrency)
			var docs []string
			lang := cfg.Language
			for i, a := range arts {
				if a == nil || !a.IsParsed() || a.Text == "" {
					msg := "no article text"
					if a != nil && a.DownloadError != "" {
						msg = a.DownloadError
					}
					_, _ = fmt.Fprintf(root.ErrWriter, "newspaper: %s: %s\n", list[i], clean(msg))
					continue
				}
				docs = append(docs, a.Title+"\n\n"+a.Text)
				if lang == "" {
					lang = a.Language
				}
			}
			if len(docs) < 2 {
				return cli.Exit("fewer than two articles could be read", exitRuntime)
			}
			topics := cfg.Topics(docs, lang, cmd.Int("topics"))
			n := cmd.Int("words")
			for i := range topics {
				if len(topics[i].Words) > n {
					topics[i].Words, topics[i].Weights = topics[i].Words[:n], topics[i].Weights[:n]
				}
			}
			if format == "json" {
				return writeJSON(root.Writer, topics)
			}
			var b strings.Builder
			fmt.Fprintf(&b, "%d topics across %d articles\n\n", len(topics), len(docs))
			for i, t := range topics {
				fmt.Fprintf(&b, "Topic %d: %s\n", i+1, strings.Join(t.Words, ", "))
			}
			_, err = io.WriteString(root.Writer, b.String())
			return err
		},
	}
}

func languagesCommand() *cli.Command {
	return &cli.Command{
		Name:  "languages",
		Usage: "list the supported language codes",
		Action: func(_ context.Context, cmd *cli.Command) error {
			_, err := fmt.Fprintln(cmd.Root().Writer, strings.Join(newspaper.Languages(), "\n"))
			return err
		},
	}
}

func popularCommand() *cli.Command {
	return &cli.Command{
		Name:  "popular",
		Usage: "list well-known news site URLs",
		Action: func(_ context.Context, cmd *cli.Command) error {
			_, err := fmt.Fprintln(cmd.Root().Writer, strings.Join(newspaper.PopularURLs(), "\n"))
			return err
		},
	}
}

func hotCommand() *cli.Command {
	return &cli.Command{
		Name:  "hot",
		Usage: "list trending Google searches",
		Flags: networkFlags(),
		Action: func(_ context.Context, cmd *cli.Command) error {
			cfg, err := configFrom(cmd)
			if err != nil {
				return err
			}
			terms, err := newspaper.Hot(cfg)
			if err != nil {
				return cli.Exit(err.Error(), exitRuntime)
			}
			_, err = fmt.Fprintln(cmd.Root().Writer, strings.Join(terms, "\n"))
			return err
		},
	}
}

func cacheCommand() *cli.Command {
	return &cli.Command{
		Name:  "cache",
		Usage: "manage the memoized article URLs kept by build --memoize",
		Commands: []*cli.Command{{
			Name:      "clean",
			Usage:     "forget memoized URLs (for one site, or all)",
			ArgsUsage: "[SITE_URL]",
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "cache-dir", Usage: "cache directory (default: user cache dir)"},
			},
			Action: func(_ context.Context, cmd *cli.Command) error {
				cfg := newspaper.DefaultConfig()
				cfg.CacheDir = cmd.String("cache-dir")
				var err error
				if site := cmd.Args().First(); site != "" {
					err = newspaper.NewSourceWithConfig(site, cfg).CleanMemoCache()
				} else {
					err = newspaper.ClearCache(cfg)
				}
				if err != nil {
					return cli.Exit(err.Error(), exitRuntime)
				}
				return nil
			},
		}},
	}
}
