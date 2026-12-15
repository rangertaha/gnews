// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper/client"
)

// serverFlags choose the server a command talks to.
func serverFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "server", Aliases: []string{"s"}, Sources: cli.EnvVars("NEWSPAPER_SERVER"),
			Usage: "the server's `NAME` in client.yaml, or its URL (default: the first)"},
		&cli.StringFlag{Name: "client-config", Sources: cli.EnvVars(client.EnvConfig),
			Usage: "client configuration `FILE` (default: client.yaml in the user config directory)"},
	}
}

// connect returns a client for the --server server.
func connect(cmd *cli.Command) (*client.Client, string, error) {
	cfg, err := client.LoadConfig(cmd.String("client-config"))
	if err != nil {
		return nil, "", cli.Exit(err.Error(), exitUsage)
	}
	s, err := cfg.Server(cmd.String("server"))
	if err != nil {
		return nil, "", usagef("%s", err.Error())
	}
	c, err := client.New(s.URL)
	if err != nil {
		return nil, "", usagef("server %s: %s", s.Name, err.Error())
	}
	return c, s.Name, nil
}

// saveResults sends a search's results to the --server server, waits until
// they are saved, and reports what happened on stderr.
func saveResults(ctx context.Context, cmd *cli.Command, label string, links []client.ArticleLink, noNLP bool) error {
	c, name, err := connect(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	added, err := c.AddArticles(ctx, label, links, noNLP)
	if err != nil {
		return cli.Exit(fmt.Sprintf("server %s: %v", name, err), exitRuntime)
	}
	run, err := c.Wait(ctx, added.Run.ID)
	if err != nil {
		return cli.Exit(fmt.Sprintf("server %s: %v", name, err), exitRuntime)
	}
	active := 0
	for _, s := range added.Sources {
		if s.Status == client.SourceActive {
			active++
		}
	}
	if _, err := fmt.Fprintf(cmd.Root().ErrWriter, "%s: saved %d of %d articles (%d already saved, %d failed); %d sources, %d new, %d crawled\n",
		name, run.Saved, len(links), run.Skipped, run.Failed, len(added.Sources), added.NewSources, active); err != nil {
		return err
	}
	if run.Error != "" {
		return cli.Exit(fmt.Sprintf("server %s: %s", name, run.Error), exitRuntime)
	}
	return nil
}

func sourcesCommand() *cli.Command {
	setStatus := func(name, status, usage string) *cli.Command {
		return &cli.Command{
			Name:      name,
			Usage:     usage,
			ArgsUsage: "DOMAIN...",
			Flags:     serverFlags(),
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() == 0 {
					return usagef("give the sources' domains (see newspaper sources list)")
				}
				c, server, err := connect(cmd)
				if err != nil {
					return err
				}
				defer func() { _ = c.Close() }()
				for _, d := range cmd.Args().Slice() {
					s, err := c.SetSourceStatus(ctx, d, status)
					if err != nil {
						return cli.Exit(fmt.Sprintf("%s on %s: %v", d, server, err), exitRuntime)
					}
					if _, err := fmt.Fprintf(cmd.Root().Writer, "%s: %s\n", s.Domain, s.Status); err != nil {
						return err
					}
				}
				return nil
			},
		}
	}
	return &cli.Command{
		Name:  "sources",
		Usage: "list and manage a server's news sources: the sites it crawls on its schedule",
		Description: "A server's news sources are the sites of the articles sent to it (newspaper search\n" +
			"--save, the reader's :find and :e URL, MCP search_news with save), those added here,\n" +
			"and those its jobs crawl. Active sources are crawled on the server's sources schedule;\n" +
			"new ones become active after sources.activate_after articles (see service.yaml).",
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list the sources",
				Flags: append([]cli.Flag{
					&cli.StringFlag{Name: "status", Usage: "only `STATUS` sources: candidate, active, paused or rejected"},
					&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "table", Usage: "table, json or text (domains)"},
				}, serverFlags()...),
				Action: listSources,
			},
			{
				Name:      "add",
				Usage:     "have the server crawl a news site on its schedule",
				ArgsUsage: "URL|DOMAIN...",
				Flags: append([]cli.Flag{
					&cli.StringFlag{Name: "name", Usage: "the site's `NAME`, with one site"},
					&cli.StringFlag{Name: "schedule", Usage: "crawl it on its own cron `SCHEDULE`, e.g. @hourly or \"*/30 * * * *\" (default: the server's sources schedule)"},
				}, serverFlags()...),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() == 0 {
						return usagef("give the sites' URLs or domains")
					}
					if cmd.NArg() > 1 && cmd.String("name") != "" {
						return usagef("--name goes with one site")
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					for _, u := range cmd.Args().Slice() {
						s, err := c.AddSource(ctx, u, client.SourceOptions{Name: cmd.String("name"), Schedule: cmd.String("schedule")})
						if err != nil {
							return cli.Exit(fmt.Sprintf("%s on %s: %v", u, server, err), exitRuntime)
						}
						if _, err := fmt.Fprintf(cmd.Root().Writer, "%s: %s, %s (%s)\n", s.Domain, s.Status, scheduleText(s.Schedule), s.URL); err != nil {
							return err
						}
					}
					return nil
				},
			},
			{
				Name:      "schedule",
				Usage:     "crawl a source on its own cron schedule, or (with \"\") on the server's sources schedule",
				ArgsUsage: "DOMAIN SCHEDULE",
				Flags:     serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() != 2 {
						return usagef("give the source's domain and a schedule, e.g. @hourly, or \"\" for the server's")
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					s, err := c.SetSourceSchedule(ctx, cmd.Args().Get(0), cmd.Args().Get(1))
					if err != nil {
						return cli.Exit(fmt.Sprintf("%s on %s: %v", cmd.Args().Get(0), server, err), exitRuntime)
					}
					_, err = fmt.Fprintf(cmd.Root().Writer, "%s: %s, %s\n", s.Domain, s.Status, scheduleText(s.Schedule))
					return err
				},
			},
			setStatus("approve", client.SourceActive, "make sources active, so crawled"),
			setStatus("pause", client.SourcePaused, "stop crawling sources for now"),
			setStatus("reject", client.SourceRejected, "never make sources active from the articles sent"),
			{
				Name:      "remove",
				Usage:     "forget sources; their saved articles stay",
				ArgsUsage: "DOMAIN...",
				Flags:     serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() == 0 {
						return usagef("give the sources' domains")
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					for _, d := range cmd.Args().Slice() {
						if err := c.RemoveSource(ctx, d); err != nil {
							return cli.Exit(fmt.Sprintf("%s on %s: %v", d, server, err), exitRuntime)
						}
					}
					return nil
				},
			},
		},
		DefaultCommand: "list",
	}
}

func listSources(ctx context.Context, cmd *cli.Command) error {
	format := cmd.String("output-format")
	if format != "table" && format != "json" && format != "text" {
		return usagef("--output-format %q: want table, json or text", format)
	}
	c, server, err := connect(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	src, err := c.Sources(ctx, cmd.String("status"))
	if err != nil {
		return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
	}
	w := cmd.Root().Writer
	switch format {
	case "json":
		if src == nil {
			src = []client.Source{}
		}
		return writeJSON(w, src)
	case "text":
		for _, s := range src {
			if _, err := fmt.Fprintln(w, s.Domain); err != nil {
				return err
			}
		}
		return nil
	}
	if len(src) == 0 {
		_, err := fmt.Fprintf(w, "No sources on %s yet: send it articles with newspaper search --save, or add sites with newspaper sources add.\n", server)
		return err
	}
	if _, err := fmt.Fprintf(w, "%-28s %-9s %-6s %5s %6s %7s  %-10s %-14s %s\n", "SOURCE", "STATUS", "ORIGIN", "SENT", "SAVED", "MATCHES", "CRAWLED", "SCHEDULE", "NAME"); err != nil {
		return err
	}
	for _, s := range src {
		crawled := "never"
		if !s.LastCrawl.IsZero() {
			crawled = s.LastCrawl.Local().Format(time.DateOnly)
		}
		if s.LastError != "" {
			crawled += "!"
		}
		name := s.Name
		if name == "" {
			name = s.Brand
		}
		sched := s.Schedule
		if sched == "" {
			sched = "shared"
		}
		if _, err := fmt.Fprintf(w, "%-28s %-9s %-6s %5d %6d %7d  %-10s %-14s %s\n", truncateCell(s.Domain, 28), s.Status, s.Origin,
			s.Sent, s.Saved, s.Matches, crawled, truncateCell(sched, 14), strings.TrimSpace(name)); err != nil {
			return err
		}
	}
	return nil
}

func scheduleText(schedule string) string {
	if schedule == "" {
		return "on the shared sources schedule"
	}
	return "crawled " + schedule
}

func watchesCommand() *cli.Command {
	return &cli.Command{
		Name:  "watches",
		Usage: "list a server's watches and how many saved articles each matched",
		Description: "Watches are set in the server's service.yaml: keywords or a regular expression that\n" +
			"saved articles are matched against. Matches are notified, and the server crawls the\n" +
			"links and sources with matches first. newspaper tui's :watch NAME lists a watch's articles.",
		Flags: append([]cli.Flag{
			&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "table", Usage: "table or json"},
		}, serverFlags()...),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			c, server, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			ws, err := c.Watches(ctx)
			if err != nil {
				return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
			}
			w := cmd.Root().Writer
			if cmd.String("output-format") == "json" {
				if ws == nil {
					ws = []client.Watch{}
				}
				return writeJSON(w, ws)
			}
			if len(ws) == 0 {
				_, err := fmt.Fprintf(w, "No watches on %s: add them under watches: in its service.yaml.\n", server)
				return err
			}
			if _, err := fmt.Fprintf(w, "%-20s %7s  %-16s %s\n", "WATCH", "MATCHES", "LAST MATCH", "TERMS"); err != nil {
				return err
			}
			for _, x := range ws {
				last := "never"
				if !x.LastMatch.IsZero() {
					last = x.LastMatch.Local().Format("2006-01-02 15:04")
				}
				terms := strings.Join(x.Keywords, ", ")
				if x.Regex != "" {
					terms = strings.TrimPrefix(terms+", /"+x.Regex+"/", ", ")
				}
				if _, err := fmt.Fprintf(w, "%-20s %7d  %-16s %s\n", truncateCell(x.Name, 20), x.Matches, last, terms); err != nil {
					return err
				}
			}
			return nil
		},
	}
}
