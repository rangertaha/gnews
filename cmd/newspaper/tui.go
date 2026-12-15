// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/paths"
	"github.com/rangertaha/newspaper/internal/tui"
	"github.com/rangertaha/newspaper/store"
)

func tuiCommand() *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "server", Sources: cli.EnvVars(paths.EnvServer),
			Usage: "read from the newspaper serve at gRPC `ADDR` (unix:PATH or host:port; default: its socket, if it is running)"},
		&cli.StringFlag{Name: "db", Sources: cli.EnvVars(paths.EnvDB),
			Usage: "read the SQLite database at `PATH` directly, without a server (default: news.db in the data directory)"},
	}
	return &cli.Command{
		Name:  "tui",
		Usage: "read saved articles in the terminal",
		Description: "Browse, search and read saved articles. The reader connects to a running\n" +
			"newspaper serve over gRPC (its default socket, or --server); when none is\n" +
			"running, or with --db, it opens the database itself. Add articles by URL,\n" +
			"refresh sites and search Google News from inside the reader. Press ? for\n" +
			"the keys.",
		Flags:  append(flags, networkFlags()...),
		Action: tuiAction,
	}
}

// pingTimeout bounds how long the reader waits to find a server.
const pingTimeout = 3 * time.Second

// dialServer connects to the server at addr ("" for the default socket) and
// checks it answers.
func dialServer(ctx context.Context, addr string) (*client.Client, error) {
	c, err := client.Dial(addr)
	if err != nil {
		return nil, err
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err := c.Ping(pctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func tuiAction(ctx context.Context, cmd *cli.Command) error {
	if cmd.IsSet("server") && cmd.IsSet("db") {
		return usagef("pass --server or --db, not both")
	}
	var b tui.Backend
	switch {
	case cmd.IsSet("server"):
		c, err := dialServer(ctx, cmd.String("server"))
		if err != nil {
			return cli.Exit(fmt.Sprintf("no newspaper server at %s: %v", cmd.String("server"), err), exitRuntime)
		}
		b = tui.NewRemote(c)
	case !cmd.IsSet("db"):
		// The service's socket, if it is running.
		if c, err := dialServer(ctx, ""); err == nil {
			b = tui.NewRemote(c)
		}
	}
	if b == nil {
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
