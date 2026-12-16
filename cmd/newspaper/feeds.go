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

func feedsCommand() *cli.Command {
	setStatus := func(name, status, usage string) *cli.Command {
		return &cli.Command{
			Name:      name,
			Usage:     usage,
			ArgsUsage: "FEED...",
			Flags:     serverFlags(),
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() == 0 {
					return usagef("give the feeds' URLs or ids (see newspaper feeds list)")
				}
				c, server, err := connect(cmd)
				if err != nil {
					return err
				}
				defer func() { _ = c.Close() }()
				for _, f := range cmd.Args().Slice() {
					fd, err := c.SetFeedStatus(ctx, f, status)
					if err != nil {
						return cli.Exit(fmt.Sprintf("%s on %s: %v", f, server, err), exitRuntime)
					}
					if _, err := fmt.Fprintf(cmd.Root().Writer, "%s: %s\n", fd.URL, fd.Status); err != nil {
						return err
					}
				}
				return nil
			},
		}
	}
	return &cli.Command{
		Name:  "feeds",
		Usage: "list and manage a server's feeds: RSS, Atom, JSON Feed and news sitemaps it checks for new articles",
		Description: "A server saves the feeds and news sitemaps its crawls find, and those added here, and\n" +
			"checks each on its own schedule: by default about twice as often as the feed publishes\n" +
			"(feeds.min_interval to feeds.max_interval in service.yaml), or a cron schedule set here.\n" +
			"New items are saved as articles.",
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list the feeds",
				Flags: append([]cli.Flag{
					&cli.StringFlag{Name: "site", Usage: "only the feeds of `DOMAIN`"},
					&cli.StringFlag{Name: "status", Usage: "only `STATUS` feeds: active, paused or failed"},
					&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "table", Usage: "table, json or text (URLs)"},
				}, serverFlags()...),
				Action: listFeeds,
			},
			{
				Name:      "add",
				Usage:     "have the server check feeds for new articles",
				ArgsUsage: "URL...",
				Flags: append([]cli.Flag{
					&cli.StringFlag{Name: "schedule", Usage: "check it on its own cron `SCHEDULE`, e.g. \"@every 15m\" (default: adaptive)"},
				}, serverFlags()...),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() == 0 {
						return usagef("give the feeds' URLs")
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					for _, u := range cmd.Args().Slice() {
						f, err := c.AddFeed(ctx, u, cmd.String("schedule"))
						if err != nil {
							return cli.Exit(fmt.Sprintf("%s on %s: %v", u, server, err), exitRuntime)
						}
						if _, err := fmt.Fprintf(cmd.Root().Writer, "%d %s: %s, %s\n", f.ID, f.URL, f.Status, feedScheduleText(f)); err != nil {
							return err
						}
					}
					return nil
				},
			},
			{
				Name:      "schedule",
				Usage:     "check a feed on its own cron schedule, or (with \"\") on the adaptive one",
				ArgsUsage: "FEED SCHEDULE",
				Flags:     serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() != 2 {
						return usagef("give the feed's URL or id and a schedule, e.g. \"@every 15m\", or \"\" for the adaptive one")
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					f, err := c.SetFeedSchedule(ctx, cmd.Args().Get(0), cmd.Args().Get(1))
					if err != nil {
						return cli.Exit(fmt.Sprintf("%s on %s: %v", cmd.Args().Get(0), server, err), exitRuntime)
					}
					_, err = fmt.Fprintf(cmd.Root().Writer, "%s: %s, %s\n", f.URL, f.Status, feedScheduleText(f))
					return err
				},
			},
			setStatus("pause", client.FeedPaused, "stop checking feeds for now"),
			setStatus("resume", client.FeedActive, "check paused or failed feeds again"),
			{
				Name:  "check",
				Usage: "check the feeds that are due now and save their new articles",
				Flags: serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					r, err := c.CheckFeeds(ctx)
					if err != nil {
						return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
					}
					_, err = fmt.Fprintf(cmd.Root().Writer, "%s: checked %d feeds, %d new items, saved %d articles\n", server, r.Checked, r.New, r.Saved)
					return err
				},
			},
			{
				Name:      "remove",
				Usage:     "forget feeds; their saved articles stay",
				ArgsUsage: "FEED...",
				Flags:     serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() == 0 {
						return usagef("give the feeds' URLs or ids")
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					for _, f := range cmd.Args().Slice() {
						if err := c.RemoveFeed(ctx, f); err != nil {
							return cli.Exit(fmt.Sprintf("%s on %s: %v", f, server, err), exitRuntime)
						}
					}
					return nil
				},
			},
		},
		DefaultCommand: "list",
	}
}

func listFeeds(ctx context.Context, cmd *cli.Command) error {
	format := cmd.String("output-format")
	if format != "table" && format != "json" && format != "text" {
		return usagef("--output-format %q: want table, json or text", format)
	}
	c, server, err := connect(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	feeds, err := c.Feeds(ctx, cmd.String("site"), cmd.String("status"))
	if err != nil {
		return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
	}
	w := cmd.Root().Writer
	switch format {
	case "json":
		if feeds == nil {
			feeds = []client.Feed{}
		}
		return writeJSON(w, feeds)
	case "text":
		for _, f := range feeds {
			if _, err := fmt.Fprintln(w, f.URL); err != nil {
				return err
			}
		}
		return nil
	}
	if len(feeds) == 0 {
		_, err := fmt.Fprintf(w, "No feeds on %s yet: its crawls save the feeds they find, or add them with newspaper feeds add.\n", server)
		return err
	}
	if _, err := fmt.Fprintf(w, "%4s %-7s %-7s %-6s %6s %6s  %-14s %-11s %s\n", "ID", "KIND", "STATUS", "ORIGIN", "CHECKS", "ITEMS", "SCHEDULE", "NEXT", "URL"); err != nil {
		return err
	}
	for _, f := range feeds {
		next := "–"
		if f.Status == client.FeedActive && !f.NextCheck.IsZero() {
			next = f.NextCheck.Local().Format("01-02 15:04")
		}
		if f.LastError != "" {
			next += "!"
		}
		if _, err := fmt.Fprintf(w, "%4d %-7s %-7s %-6s %6d %6d  %-14s %-11s %s\n", f.ID, f.Kind, f.Status, f.Origin, f.Checks, f.Items,
			truncateCell(feedSchedule(f), 14), next, f.URL); err != nil {
			return err
		}
	}
	return nil
}

// feedSchedule is a feed's schedule for the table: its cron schedule, or
// the adaptive interval.
func feedSchedule(f client.Feed) string {
	if f.Schedule != "" {
		return f.Schedule
	}
	if f.Interval > 0 {
		d := strings.TrimSuffix(f.Interval.Round(time.Minute).String(), "0s") // 1h30m0s → 1h30m
		if strings.HasSuffix(d, "h0m") {
			d = strings.TrimSuffix(d, "0m")
		}
		return "every " + d
	}
	return "adaptive"
}

func feedScheduleText(f *client.Feed) string {
	if f.Schedule == "" {
		return "checked on the adaptive schedule"
	}
	return "checked " + f.Schedule
}
