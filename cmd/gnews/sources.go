// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rangertaha/gnews/internal/paths"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/gnews/client"
	"github.com/rangertaha/gnews/internal/iptc"
)

// serverFlags choose the server a command talks to.
func serverFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "server", Aliases: []string{"s"}, Sources: cli.EnvVars(paths.EnvServer),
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

func sourcesCommand() *cli.Command {
	setStatus := func(name, status, usage string) *cli.Command {
		return &cli.Command{
			Name:      name,
			Usage:     usage,
			ArgsUsage: "DOMAIN...",
			Flags:     serverFlags(),
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() == 0 {
					return usagef("give the sources' domains (see gnews sources list)")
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
		Description: "A server's news sources are the sites added here, those of the\n" +
			"articles sent to it (the reader's :e URL), and those its jobs crawl.\n" +
			"Active sources are crawled on the server's sources schedule; new ones\n" +
			"become active after sources.activate_after articles (see service.yaml).",
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list the sources",
				Flags: append([]cli.Flag{
					&cli.StringFlag{Name: "status", Usage: "only `STATUS` sources: candidate, active, paused or rejected"},
					&cli.BoolFlag{Name: "all", Usage: "also list rejected sources"},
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
				Name:      "import",
				Usage:     "add a list of news sites to a server (candidates, or crawled with --approve)",
				ArgsUsage: "FILE|-",
				Description: "FILE is a CSV with a header naming a domain or url column, and optionally\n" +
					"title (or name), country and enabled columns, or a plain list of domains or URLs,\n" +
					"one per line (# starts a comment). Rows with enabled=false are skipped unless --all.\n" +
					"Sites come in as candidates, listed but not crawled until approved; with\n" +
					"--approve they are active at once and candidates already known are approved.\n" +
					"Paused and rejected sites keep their status. The repository ships 17,467\n" +
					"sites, from the gns spider catalogue:\n\n" +
					"   gnews sources import --approve deploy/news-sources.csv\n" +
					"   gnews sources import deploy/news-sources.csv\n" +
					"   gnews sources list --status candidate -of text | head\n" +
					"   gnews sources approve lemonde.fr dw.com",
				Flags: append([]cli.Flag{
					&cli.BoolFlag{Name: "approve", Usage: "add the sites as active: crawled on the sites schedule"},
					&cli.BoolFlag{Name: "all", Usage: "also import rows marked enabled=false"},
					&cli.StringFlag{Name: "country", Usage: "only rows for `CC` (ISO 3166-1 alpha-2, e.g. FR)"},
				}, serverFlags()...),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() != 1 {
						return usagef("give one FILE (or - for stdin)")
					}
					seeds, err := readSourceSeeds(cmd.Args().First(), cmd.Bool("all"), cmd.String("country"))
					if err != nil {
						return cli.Exit(err.Error(), exitRuntime)
					}
					if len(seeds) == 0 {
						return cli.Exit("no sites to import", exitRuntime)
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					res, err := c.ImportSources(ctx, seeds, cmd.Bool("approve"))
					if err != nil {
						return cli.Exit(fmt.Sprintf("import on %s: %v", server, err), exitRuntime)
					}
					as := "as candidates"
					if cmd.Bool("approve") {
						as = "as active"
					}
					_, err = fmt.Fprintf(cmd.Root().Writer, "%d added %s, %d already known, %d invalid\n", res.Added, as, res.Existing, res.Invalid)
					return err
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
			{
				Name:      "reject",
				Usage:     "mark sites not valid: kept, never crawled or added again until approved",
				ArgsUsage: "DOMAIN...",
				Flags: append([]cli.Flag{
					&cli.StringFlag{Name: "reason", Usage: "why, e.g. \"not news\" or \"gone\""},
					&cli.BoolFlag{Name: "purge", Usage: "also delete the articles saved from them"},
				}, serverFlags()...),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.NArg() == 0 {
						return usagef("give the sites' domains or URLs")
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					for _, d := range cmd.Args().Slice() {
						s, n, err := c.RejectSource(ctx, d, cmd.String("reason"), cmd.Bool("purge"))
						if err != nil {
							return cli.Exit(fmt.Sprintf("%s on %s: %v", d, server, err), exitRuntime)
						}
						line := s.Domain + ": rejected"
						if cmd.Bool("purge") {
							line += fmt.Sprintf(", %d articles deleted", n)
						}
						if _, err := fmt.Fprintln(cmd.Root().Writer, line); err != nil {
							return err
						}
					}
					return nil
				},
			},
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
	if cmd.String("status") == "" && !cmd.Bool("all") { // rejected sites only when asked for
		src = slices.DeleteFunc(src, func(s client.Source) bool { return s.Status == client.SourceRejected })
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
		_, err := fmt.Fprintf(w, "No sources on %s yet: add sites with gnews sources add.\n", server)
		return err
	}
	if _, err := fmt.Fprintf(w, "%5s %-28s %-9s %-6s %5s %6s %7s  %-10s %-14s %s\n", "SCORE", "SOURCE", "STATUS", "ORIGIN", "SENT", "SAVED", "MATCHES", "CRAWLED", "SCHEDULE", "NAME"); err != nil {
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
		if _, err := fmt.Fprintf(w, "%5.2f %-28s %-9s %-6s %5d %6d %7d  %-10s %-14s %s\n", s.Score, truncateCell(s.Domain, 28), s.Status, s.Origin,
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
	list := func(ctx context.Context, cmd *cli.Command) error {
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
			_, err := fmt.Fprintf(w, "No watches on %s: add one with gnews watches add NAME --keyword WORDS.\n", server)
			return err
		}
		if _, err := fmt.Fprintf(w, "%-20s %-6s %7s  %-16s %s\n", "WATCH", "FROM", "MATCHES", "LAST MATCH", "FOLLOWS"); err != nil {
			return err
		}
		for _, x := range ws {
			last := "never"
			if !x.LastMatch.IsZero() {
				last = x.LastMatch.Local().Format("2006-01-02 15:04")
			}
			if _, err := fmt.Fprintf(w, "%-20s %-6s %7d  %-16s %s\n", truncateCell(x.Name, 20), x.Origin, x.Matches, last,
				watchTerms(x)); err != nil {
				return err
			}
		}
		return nil
	}
	listFlags := append([]cli.Flag{
		&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "table", Usage: "table or json"},
	}, serverFlags()...)
	termFlags := func() []cli.Flag {
		return append([]cli.Flag{
			&cli.StringSliceFlag{Name: "keyword", Aliases: []string{"k"}, Usage: "a word or phrase to follow (repeat for more)"},
			&cli.StringFlag{Name: "regex", Usage: "a Go (RE2) regular expression, e.g. '(?i)heat[- ]pumps?'"},
			&cli.StringSliceFlag{Name: "topic", Aliases: []string{"t"}, Usage: "an IPTC Media Topic, by label (\"election\") or code; narrower topics included"},
			&cli.StringSliceFlag{Name: "entity", Aliases: []string{"e"}, Usage: "a named entity: \"Name\" or \"TYPE:Name\" (PERSON, ORG, LOCATION, EVENT, MISC)"},
			&cli.StringSliceFlag{Name: "in", Usage: "the parts searched: title, summary, keywords, text (default all)"},
			&cli.StringSliceFlag{Name: "site", Usage: "only articles from this site (repeat for more)"},
			&cli.BoolFlag{Name: "notify", Value: true, Usage: "notify its matches"},
		}, serverFlags()...)
	}
	fromFlags := func(cmd *cli.Command, w client.Watch) client.Watch {
		if cmd.IsSet("keyword") {
			w.Keywords = cmd.StringSlice("keyword")
		}
		if cmd.IsSet("regex") {
			w.Regex = cmd.String("regex")
		}
		if cmd.IsSet("topic") {
			w.Topics = cmd.StringSlice("topic")
		}
		if cmd.IsSet("entity") {
			w.Entities = cmd.StringSlice("entity")
		}
		if cmd.IsSet("in") {
			w.In = cmd.StringSlice("in")
		}
		if cmd.IsSet("site") {
			w.Sites = cmd.StringSlice("site")
		}
		if cmd.IsSet("notify") || w.Name == "" {
			w.Notify = cmd.Bool("notify")
		}
		return w
	}
	save := func(update bool) cli.ActionFunc {
		return func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() != 1 {
				return cli.Exit("give the watch's NAME", exitUsage)
			}
			name := cmd.Args().First()
			c, server, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			var w client.Watch
			if update {
				var ws []client.Watch
				if ws, err = c.Watches(ctx); err != nil {
					return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
				}
				for _, x := range ws {
					if x.Name == name {
						w = x
					}
				}
				if w.Name == "" {
					return cli.Exit(fmt.Sprintf("server %s: no watch %q", server, name), exitRuntime)
				}
				w = fromFlags(cmd, w)
				w, err = c.UpdateWatch(ctx, w)
			} else {
				w = fromFlags(cmd, client.Watch{})
				w.Name = name
				w, err = c.AddWatch(ctx, w)
			}
			if err != nil {
				return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
			}
			_, err = fmt.Fprintf(cmd.Root().Writer, "%s on %s follows %s\n", w.Name, server, watchTerms(w))
			return err
		}
	}
	return &cli.Command{
		Name:  "watches",
		Usage: "what a server follows: keywords, regexes, IPTC topics and named entities",
		Description: "A watch is what you want a server to follow: keywords, a regular expression, IPTC Media\n" +
			"Topics (by label or code, narrower topics included) and named entities. The server\n" +
			"matches its saved articles against it, notifies the matches, and crawls toward it:\n" +
			"matching links first, and the sites with matches more often. Changes take effect at\n" +
			"once. Watches in the server's service.yaml are listed too, but are changed there.\n" +
			"gnews tui's :watch NAME lists a watch's articles.",
		Flags:  listFlags,
		Action: list,
		Commands: []*cli.Command{
			{Name: "list", Usage: "list the watches and how many saved articles each matched", Flags: listFlags, Action: list},
			{Name: "add", Usage: "add a watch", ArgsUsage: "NAME", Flags: termFlags(), Action: save(false),
				Description: "gnews watches add energy --topic \"renewable energy\" --keyword \"heat pump\" --entity ORG:Ørsted"},
			{Name: "update", Usage: "change a watch: the options given replace its own", ArgsUsage: "NAME", Flags: termFlags(), Action: save(true)},
			{Name: "remove", Usage: "remove a watch; its matches stay", ArgsUsage: "NAME", Flags: serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() != 1 {
						return cli.Exit("give the watch's NAME", exitUsage)
					}
					c, server, err := connect(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = c.Close() }()
					if err := c.RemoveWatch(ctx, cmd.Args().First()); err != nil {
						return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
					}
					return nil
				}},
		},
	}
}

// watchTerms describes what a watch follows, for a table.
func watchTerms(w client.Watch) string {
	var parts []string
	if len(w.Keywords) > 0 {
		parts = append(parts, strings.Join(w.Keywords, ", "))
	}
	if w.Regex != "" {
		parts = append(parts, "/"+w.Regex+"/")
	}
	for _, t := range w.Topics {
		if tp, ok := iptc.Get(t); ok {
			t = tp.Label["en"]
		}
		parts = append(parts, "topic "+t)
	}
	for _, e := range w.Entities {
		parts = append(parts, "entity "+e)
	}
	return strings.Join(parts, "; ")
}

// readSourceSeeds reads a CSV of sites (a header naming domain or url, and
// optionally title or name, country and enabled), or a plain list of
// domains or URLs, one per line.
func readSourceSeeds(path string, all bool, country string) ([]client.SourceSeed, error) {
	var r io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	country = strings.ToUpper(strings.TrimSpace(country))
	// A plain list (one site per line, # comments) or a CSV with a header:
	// the first line that is not blank or a comment tells which.
	first := ""
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			first = line
			break
		}
	}
	if !strings.Contains(first, ",") {
		var out []client.SourceSeed
		for line := range strings.Lines(string(data)) {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			out = append(out, client.SourceSeed{URL: line})
		}
		return out, nil
	}
	cr := csv.NewReader(strings.NewReader(string(data)))
	cr.FieldsPerRecord = -1
	cr.Comment = '#'
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	get := func(row []string, names ...string) string {
		for _, n := range names {
			if i, ok := col[n]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
		}
		return ""
	}
	if _, ok := col["url"]; !ok {
		if _, ok := col["domain"]; !ok {
			return nil, fmt.Errorf("%s: the header names no domain or url column", path)
		}
	}
	var out []client.SourceSeed
	for _, row := range rows[1:] {
		if !all && strings.EqualFold(get(row, "enabled"), "false") {
			continue
		}
		cc := get(row, "country")
		if country != "" && !strings.EqualFold(cc, country) {
			continue
		}
		u := get(row, "url")
		if u == "" {
			u = get(row, "domain")
		}
		if u == "" {
			continue
		}
		out = append(out, client.SourceSeed{URL: u, Name: get(row, "title", "name"), Country: cc})
	}
	return out, nil
}
