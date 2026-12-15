// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper/internal/paths"
	"github.com/rangertaha/newspaper/internal/tui"
	"github.com/rangertaha/newspaper/store"
)

func tuiCommand() *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "db", Sources: cli.EnvVars(paths.EnvDB),
			Usage: "SQLite database `PATH` (default: news.db in the data directory, created if missing)"},
		&cli.StringFlag{Name: "api", Sources: cli.EnvVars("NEWSPAPER_API"),
			Usage: "read from a running newspaper serve at `URL` instead of a database"},
		&cli.StringFlag{Name: "token", Sources: cli.EnvVars("NEWSPAPER_API_TOKEN"),
			Usage: "bearer `TOKEN` for --api"},
	}
	return &cli.Command{
		Name:  "tui",
		Usage: "read saved articles in the terminal",
		Description: "Browse, search and read the articles in a database, or in a running\n" +
			"newspaper serve (--api). Add articles by URL, refresh sites and search\n" +
			"Google News from inside the reader. Press ? for the keys.",
		Flags:  append(flags, networkFlags()...),
		Action: tuiAction,
	}
}

func tuiAction(ctx context.Context, cmd *cli.Command) error {
	var b tui.Backend
	if api := cmd.String("api"); api != "" {
		r, err := tui.NewRemote(api, cmd.String("token"))
		if err != nil {
			return usagef("%s", err.Error())
		}
		b = r
	} else {
		netCfg, err := configFrom(cmd)
		if err != nil {
			return err
		}
		path := cmd.String("db")
		if path == "" {
			if path, err = paths.DefaultDB(); err != nil {
				return usagef("cannot find a data directory: pass --db PATH")
			}
		}
		st, err := store.Open(path)
		if err != nil {
			return cli.Exit(err.Error(), exitRuntime)
		}
		defer func() { _ = st.Close() }()
		b = tui.NewLocal(st, path, netCfg)
	}
	defer func() { _ = b.Close() }()
	in, out := cmd.Root().Reader, cmd.Root().Writer
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	if err := tui.Run(ctx, b, in, out); err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	return nil
}
