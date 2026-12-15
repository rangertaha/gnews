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
		&cli.StringFlag{Name: "server", Aliases: []string{"s"}, Sources: cli.EnvVars(paths.EnvServer),
			Usage: "read from the server `NAME` in client.yaml, or a URL or unix:PATH (default: the first server)"},
		&cli.StringFlag{Name: "client-config", Sources: cli.EnvVars(client.EnvConfig),
			Usage: "client configuration `FILE` (default: client.yaml in the user config directory, created if missing)"},
		&cli.StringFlag{Name: "db", Sources: cli.EnvVars(paths.EnvDB),
			Usage: "read the SQLite database at `PATH` directly, without a server"},
	}
	return &cli.Command{
		Name:  "tui",
		Usage: "read saved articles in the terminal",
		Description: "Browse, search and read saved articles from a newspaper server: the\n" +
			"servers are listed in client.yaml (created on first run), the first is\n" +
			"the default, and --server picks another. When the default server does\n" +
			"not answer, or with --db, the reader opens the database itself. Add\n" +
			"articles by URL, refresh sites and search Google News from inside the\n" +
			"reader. Press ? for the keys.",
		Flags:  append(flags, networkFlags()...),
		Action: tuiAction,
	}
}

// pingTimeout bounds how long the reader waits to find a server.
const pingTimeout = 3 * time.Second

// connect returns a client for target ("unix:PATH", a URL or "local") once
// the server answers.
func connect(ctx context.Context, target string) (*client.Client, error) {
	c, err := client.New(target)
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
	if !cmd.IsSet("db") {
		ccfg, err := client.LoadConfig(cmd.String("client-config"))
		if err != nil {
			return cli.Exit(err.Error(), exitUsage)
		}
		srv, err := ccfg.Server(cmd.String("server"))
		if err != nil {
			return usagef("%s", err.Error())
		}
		c, err := connect(ctx, srv.URL)
		switch {
		case err == nil:
			b = tui.NewRemote(c, srv.Name)
		case cmd.IsSet("server"):
			return cli.Exit(fmt.Sprintf("server %s (%s): %v", srv.Name, srv.URL, err), exitRuntime)
		}
		// The default server is not running: read the database directly.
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
