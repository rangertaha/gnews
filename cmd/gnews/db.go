// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/paths"
	"github.com/rangertaha/newspaper/store"
)

// dbFlag makes a command save its results in a SQLite database.
func dbFlag() cli.Flag {
	return &cli.StringFlag{
		Name:    "db",
		Usage:   "save results in the SQLite database at `PATH` (created if missing)",
		Sources: cli.EnvVars(paths.EnvDB),
	}
}

// openStore opens the --db database, or returns nil when none was given.
func openStore(cmd *cli.Command) (*store.Store, error) {
	path := cmd.String("db")
	if path == "" {
		return nil, nil
	}
	st, err := store.Open(path)
	if err != nil {
		return nil, cli.Exit(err.Error(), exitRuntime)
	}
	return st, nil
}

// saveArticles stores arts when --db is set.
func saveArticles(cmd *cli.Command, arts []*newspaper.Article) error {
	if len(arts) == 0 {
		return nil
	}
	st, err := openStore(cmd)
	if err != nil || st == nil {
		return err
	}
	defer func() { _ = st.Close() }()
	if err := st.SaveArticles(arts); err != nil {
		return cli.Exit("saving to database: "+err.Error(), exitRuntime)
	}
	return nil
}

func dbCommand() *cli.Command {
	queryFlags := []cli.Flag{
		&cli.StringFlag{Name: "site", Usage: "only articles from `HOST`"},
		&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Usage: "only articles in language `CODE`"},
		&cli.StringFlag{Name: "since", Usage: "published on or after `YYYY-MM-DD`"},
		&cli.StringFlag{Name: "until", Usage: "published before `YYYY-MM-DD`"},
		&cli.StringFlag{Name: "search", Aliases: []string{"q"}, Usage: "only articles whose title or text contains all `WORDS`"},
		&cli.StringFlag{Name: "entity", Aliases: []string{"e"}, Usage: "only articles mentioning the named entity `NAME` (a name, an alias, or TYPE:name, e.g. PERSON:John Thune)"},
		&cli.IntFlag{Name: "limit", Aliases: []string{"n"}, Value: 50, Usage: "maximum articles (0 for all)"},
		&cli.IntFlag{Name: "offset", Usage: "skip the first `N` matches"},
		&cli.StringFlag{Name: "order", Value: "published", Usage: "published, saved, or title"},
	}
	withDB := func(flags ...cli.Flag) []cli.Flag { return append([]cli.Flag{dbFlag()}, flags...) }
	return &cli.Command{
		Name:  "db",
		Usage: "query, export, and manage articles saved with --db",
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list saved articles",
				Flags: withDB(append(queryFlags,
					&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty, json, jsonl, csv, or text"},
					&cli.StringFlag{Name: "output-file", Aliases: []string{"o"}, Usage: "write to `FILE`"})...),
				Action: dbList,
			},
			{
				Name:  "export",
				Usage: "export saved articles (all by default) as JSON, JSONL or CSV",
				Flags: withDB(append(queryFlags[:len(queryFlags)-3],
					&cli.IntFlag{Name: "limit", Aliases: []string{"n"}, Usage: "maximum articles (default all)"},
					&cli.IntFlag{Name: "offset", Usage: "skip the first `N` matches"},
					&cli.StringFlag{Name: "order", Value: "published", Usage: "published, saved, or title"},
					&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "json", Usage: "json, jsonl, csv, or text"},
					&cli.StringFlag{Name: "output-file", Aliases: []string{"o"}, Usage: "write to `FILE`"})...),
				Action: dbList,
			},
			{
				Name:      "show",
				Usage:     "print one saved article",
				ArgsUsage: "URL",
				Flags: withDB(&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty, json, jsonl, csv, or text"},
					&cli.BoolFlag{Name: "html", Usage: "print the article body HTML"}),
				Action: func(_ context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() != 1 {
						return usagef("show takes one URL")
					}
					st, err := requireStore(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = st.Close() }()
					r, err := st.GetArticle(cmd.Args().First())
					if errors.Is(err, store.ErrNotFound) {
						return cli.Exit("no saved article with that URL", exitRuntime)
					} else if err != nil {
						return cli.Exit(err.Error(), exitRuntime)
					}
					if cmd.Bool("html") {
						_, err = fmt.Fprintln(cmd.Root().Writer, r.ArticleHTML)
						return err
					}
					format := cmd.String("output-format")
					if !validFormat(format) {
						return usagef("--output-format %q: want pretty, json, jsonl, csv, or text", format)
					}
					return writeArticles(cmd.Root().Writer, format, []*newspaper.Article{r.Newspaper()})
				},
			},
			{
				Name:  "stats",
				Usage: "count saved articles and sources, per site",
				Flags: withDB(&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty or json"}),
				Action: func(_ context.Context, cmd *cli.Command) error {
					st, err := requireStore(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = st.Close() }()
					stats, err := st.Stats()
					if err != nil {
						return cli.Exit(err.Error(), exitRuntime)
					}
					w := cmd.Root().Writer
					if cmd.String("output-format") == "json" {
						if stats.Sites == nil {
							stats.Sites = []store.SiteCount{}
						}
						return writeJSON(w, stats)
					}
					var b strings.Builder
					fmt.Fprintf(&b, "%d articles, %d sources\n", stats.Articles, stats.Sources)
					for _, s := range stats.Sites {
						fmt.Fprintf(&b, "  %6d  %s\n", s.Articles, s.Site)
					}
					_, err = io.WriteString(w, b.String())
					return err
				},
			},
			{
				Name:  "sources",
				Usage: "list sites saved by build --db",
				Flags: withDB(&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty or json"}),
				Action: func(_ context.Context, cmd *cli.Command) error {
					st, err := requireStore(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = st.Close() }()
					list, err := st.ListSources()
					if err != nil {
						return cli.Exit(err.Error(), exitRuntime)
					}
					w := cmd.Root().Writer
					if cmd.String("output-format") == "json" {
						if list == nil {
							list = []store.Source{}
						}
						return writeJSON(w, list)
					}
					var b strings.Builder
					for _, s := range list {
						fmt.Fprintf(&b, "%s  %s  %d categories, %d feeds, %d articles\n",
							s.UpdatedAt.Format("2006-01-02 15:04"), s.URL, len(s.Categories), len(s.Feeds), s.ArticleCount)
					}
					_, err = io.WriteString(w, b.String())
					return err
				},
			},
			{
				Name:      "entities",
				Usage:     "list the named entities saved articles mention: people, organisations, places",
				ArgsUsage: "[TEXT]",
				Description: "With TEXT, the entities whose name or an alias contains it (TYPE:text narrows the type, e.g.\n" +
					"PERSON:thune); without, the most mentioned. Then list an entity's articles with\n" +
					"gnews db list --entity NAME.",
				Flags: withDB(
					&cli.StringFlag{Name: "type", Aliases: []string{"t"}, Usage: "PERSON, ORG, LOCATION, EVENT or MISC"},
					&cli.StringFlag{Name: "since", Usage: "without TEXT: mentions saved on or after `YYYY-MM-DD` (default: a week ago)"},
					&cli.IntFlag{Name: "limit", Aliases: []string{"n"}, Value: 30, Usage: "maximum entities"},
					&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "pretty", Usage: "pretty or json"}),
				Action: dbEntities,
			},
			{
				Name:      "delete",
				Usage:     "delete saved articles",
				ArgsUsage: "URL...",
				Flags:     withDB(),
				Action: func(_ context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() == 0 {
						return usagef("delete takes one or more URLs")
					}
					st, err := requireStore(cmd)
					if err != nil {
						return err
					}
					defer func() { _ = st.Close() }()
					missing := 0
					for _, u := range cmd.Args().Slice() {
						ok, err := st.DeleteArticle(u)
						if err != nil {
							return cli.Exit(err.Error(), exitRuntime)
						}
						if !ok {
							missing++
							_, _ = fmt.Fprintf(cmd.Root().ErrWriter, "newspaper: %s: not in the database\n", u)
						}
					}
					if missing > 0 {
						return errSomeFailed
					}
					return nil
				},
			},
		},
	}
}

// requireStore opens --db, or the default database (news.db in the data
// directory, see internal/paths) when --db is not given and that file exists.
func requireStore(cmd *cli.Command) (*store.Store, error) {
	if cmd.String("db") != "" {
		return openStore(cmd)
	}
	path, err := paths.DefaultDB()
	if err != nil {
		return nil, usagef("no database: pass --db PATH or set NEWSPAPER_DB")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, usagef("no database at %s: pass --db PATH or set NEWSPAPER_DB", path)
	}
	st, err := store.Open(path)
	if err != nil {
		return nil, cli.Exit(err.Error(), exitRuntime)
	}
	return st, nil
}

func dbList(_ context.Context, cmd *cli.Command) error {
	q := store.Query{
		Site: cmd.String("site"), Language: cmd.String("language"), Search: cmd.String("search"),
		Entity: cmd.String("entity"), Limit: cmd.Int("limit"), Offset: cmd.Int("offset"), Order: cmd.String("order"),
	}
	if q.Limit == 0 {
		q.Limit = -1
	}
	switch q.Order {
	case "published", "saved", "title":
	default:
		return usagef("--order %q: want published, saved, or title", q.Order)
	}
	for _, d := range []struct {
		flag string
		dst  *time.Time
	}{{"since", &q.Since}, {"until", &q.Until}} {
		if v := cmd.String(d.flag); v != "" {
			t, err := time.Parse("2006-01-02", v)
			if err != nil {
				return usagef("--%s %q: want YYYY-MM-DD", d.flag, v)
			}
			*d.dst = t
		}
	}
	format := cmd.String("output-format")
	if !validFormat(format) {
		return usagef("--output-format %q: want pretty, json, jsonl, csv, or text", format)
	}

	st, err := requireStore(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	recs, err := st.ListArticles(q)
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}

	out, closeOut, err := openOutput(cmd.String("output-file"), cmd.Root().Writer)
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	switch format {
	case "pretty":
		var b strings.Builder
		for _, r := range recs {
			date := "          "
			if r.PublishDate != nil {
				date = r.PublishDate.Format("2006-01-02")
			}
			fmt.Fprintf(&b, "%s  %-22s  %s\n            %s\n", date, trimTo(r.Site, 22), r.Title, r.URL)
		}
		_, err = io.WriteString(out, b.String())
	case "json", "jsonl":
		err = writeSaved(out, format, recs)
	default:
		arts := make([]*newspaper.Article, len(recs))
		for i := range recs {
			arts[i] = recs[i].Newspaper()
		}
		err = writeArticles(out, format, arts)
	}
	if cerr := closeOut(); err == nil {
		err = cerr
	}
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	return nil
}

func trimTo(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// writeSaved writes saved articles as JSON, each with saved_at, when it was
// saved.
func writeSaved(w io.Writer, format string, recs []store.Article) error {
	rows := make([]map[string]any, len(recs))
	for i := range recs {
		b, err := json.Marshal(recs[i].Newspaper())
		if err != nil {
			return err
		}
		var row map[string]any
		if err := json.Unmarshal(b, &row); err != nil {
			return err
		}
		row["saved_at"] = recs[i].CreatedAt.UTC().Format(time.RFC3339)
		rows[i] = row
	}
	if format == "json" {
		return writeJSON(w, rows)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, row := range rows {
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	return nil
}

func dbEntities(_ context.Context, cmd *cli.Command) error {
	st, err := requireStore(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	typ := strings.ToUpper(cmd.String("type"))
	switch typ {
	case "", "PERSON", "ORG", "LOCATION", "EVENT", "MISC":
	default:
		return cli.Exit("--type: PERSON, ORG, LOCATION, EVENT or MISC", exitUsage)
	}
	var list []store.Entity
	if text := strings.Join(cmd.Args().Slice(), " "); text != "" {
		if typ != "" && !strings.Contains(text, ":") {
			text = typ + ":" + text
		}
		list, err = st.FindEntities(text, cmd.Int("limit"))
	} else {
		since := time.Now().AddDate(0, 0, -7)
		if v := cmd.String("since"); v != "" {
			if since, err = time.Parse(time.DateOnly, v); err != nil {
				return cli.Exit("--since: want YYYY-MM-DD", exitUsage)
			}
		}
		list, err = st.TopEntities(typ, since, cmd.Int("limit"))
	}
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	w := cmd.Root().Writer
	if cmd.String("output-format") == "json" {
		if list == nil {
			list = []store.Entity{}
		}
		return writeJSON(w, list)
	}
	var b strings.Builder
	for _, e := range list {
		fmt.Fprintf(&b, "%6d  %-8s  %s", e.Articles, e.Type, e.Name)
		if e.Title != "" {
			fmt.Fprintf(&b, " (%s)", e.Title)
		}
		b.WriteByte('\n')
	}
	_, err = io.WriteString(w, b.String())
	return err
}
