// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper"
)

func newApp() *cli.Command {
	app := &cli.Command{
		Name:  "news",
		Usage: "download news articles and extract their text, metadata and keywords",
		UsageText: "news [options] --url URL | --urls-from-file FILE | --urls-from-stdin\n" +
			"news <command> [options] [arguments...]",
		Description: "Run with --url, --urls-from-file or --urls-from-stdin to extract articles\n" +
			"(the same interface as newspaper4k's `python -m newspaper`), or use one of\n" +
			"the commands below.",
		Version:        newspaper.Version(),
		Flags:          articleFlags(),
		Action:         articleAction,
		OnUsageError:   onUsageError,
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Commands: []*cli.Command{
			articleCommand(),
			buildCommand(),
			backfillCommand(),
			searchCommand("search", false),
			searchCommand("gnews", true),
			providersCommand(),
			sourcesCommand(),
			feedsCommand(),
			watchesCommand(),
			configCommand(),
			fulltextCommand(),
			topicsCommand(),
			entitiesCommand(),
			languagesCommand(),
			popularCommand(),
			hotCommand(),
			cacheCommand(),
			dbCommand(),
			mcpCommand(),
			serveCommand(),
			tuiCommand(),
			versionCommand(),
		},
	}
	setUsageHandler(app)
	return app
}

func setUsageHandler(c *cli.Command) {
	c.OnUsageError = onUsageError
	for _, sub := range c.Commands {
		setUsageHandler(sub)
	}
}

// networkFlags are shared by every command that downloads something. Names
// follow newspaper4k's CLI.
func networkFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "browser-user-agent", Aliases: []string{"ua"}, Usage: "User-Agent: random (a current browser's, per site; default), legacy (an older browser's, from uagent), named (newspaper-go/<version>), or a string"},
		&cli.StringFlag{Name: "proxy", Usage: "proxy URL, e.g. http://10.10.1.1:8080 or socks5://host:1080"},
		&cli.IntFlag{Name: "request-timeout", Value: 20, Usage: "per-request timeout in `SECONDS`"},
		&cli.StringFlag{Name: "cookies", Usage: "cookies to send: \"name=value; name2=value2\""},
		&cli.StringSliceFlag{Name: "header", Aliases: []string{"H"}, Usage: "extra request header \"Name: value\" (repeatable)"},
		&cli.BoolFlag{Name: "skip-ssl-verify", Usage: "do not verify TLS certificates"},
		&cli.BoolFlag{Name: "follow-meta-refresh", Usage: "follow <meta http-equiv=\"refresh\"> redirects"},
		&cli.BoolFlag{Name: "obey-robots", Usage: "obey robots.txt rules while crawling (default: read it only for sitemaps)"},
		&cli.BoolFlag{Name: "ignore-robots", Usage: "ignore robots.txt rules (the default)", Hidden: true},
	}
}

// configFrom builds a Config from whichever of the shared flags cmd defines.
func configFrom(cmd *cli.Command) (*newspaper.Config, error) {
	cfg := newspaper.DefaultConfig()
	has := func(name string) bool {
		for _, f := range cmd.Flags {
			for _, n := range f.Names() {
				if n == name {
					return true
				}
			}
		}
		return false
	}
	if has("browser-user-agent") && cmd.String("browser-user-agent") != "" {
		cfg.UserAgent = cmd.String("browser-user-agent")
	}
	if has("proxy") {
		cfg.Proxy = cmd.String("proxy")
	}
	if has("request-timeout") {
		if t := cmd.Int("request-timeout"); t > 0 {
			cfg.RequestTimeout = time.Duration(t) * time.Second
		} else {
			return nil, usagef("--request-timeout must be positive")
		}
	}
	if has("cookies") && cmd.String("cookies") != "" {
		cfg.Cookies = newspaper.ParseCookies(cmd.String("cookies"))
	}
	if has("header") {
		for _, h := range cmd.StringSlice("header") {
			k, v, ok := strings.Cut(h, ":")
			if !ok || strings.TrimSpace(k) == "" {
				return nil, usagef("--header %q: want \"Name: value\"", h)
			}
			cfg.Headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if has("skip-ssl-verify") {
		cfg.InsecureSkipVerify = cmd.Bool("skip-ssl-verify")
	}
	if has("follow-meta-refresh") {
		cfg.FollowMetaRefresh = cmd.Bool("follow-meta-refresh")
	}
	if has("obey-robots") && cmd.Bool("obey-robots") {
		cfg.IgnoreRobotsTxt = false
	}
	if has("ignore-robots") && cmd.Bool("ignore-robots") {
		cfg.IgnoreRobotsTxt = true
	}
	if has("language") {
		cfg.Language = cmd.String("language")
	}
	if has("skip-fetch-images") {
		cfg.FetchImages = !cmd.Bool("skip-fetch-images")
	}
	if has("max-nr-keywords") {
		cfg.MaxKeywords = cmd.Int("max-nr-keywords")
	}
	if has("max-summary-sent") {
		cfg.SummarySentences = cmd.Int("max-summary-sent")
	}
	if has("extractor") {
		switch e := newspaper.ExtractorKind(cmd.String("extractor")); e {
		case newspaper.ExtractorLearned, newspaper.ExtractorDensity, newspaper.ExtractorHMM:
			cfg.Extractor = e
		default:
			return nil, usagef("--extractor %q: want learned, density or hmm", e)
		}
	}
	if has("threads") {
		if n := cmd.Int("threads"); n > 0 {
			cfg.MaxConcurrency = n
		}
	}
	return cfg, nil
}

func versionCommand() *cli.Command {
	return &cli.Command{
		Name:  "version",
		Usage: "print the version",
		Action: func(_ context.Context, cmd *cli.Command) error {
			_, err := fmt.Fprintln(cmd.Root().Writer, newspaper.Version())
			return err
		},
	}
}
