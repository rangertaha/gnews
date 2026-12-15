// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/paths"
	"github.com/rangertaha/newspaper/internal/tui"
)

func tuiCommand() *cli.Command {
	return &cli.Command{
		Name:  "tui",
		Usage: "read saved articles in the terminal",
		Description: "Browse, search and read the articles on newspaper servers. The servers are\n" +
			"listed in client.yaml in the user config directory, created on first run\n" +
			"with the service on this machine; the first is the default, --server picks\n" +
			"another, and the Servers screen (3) switches between them or reads them\n" +
			"all as one list. Press ? for the keys.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "server", Aliases: []string{"s"}, Sources: cli.EnvVars(paths.EnvServer),
				Usage: "start on the server `NAME` in client.yaml, a URL, unix:PATH, or * for all of them"},
			&cli.StringFlag{Name: "client-config", Sources: cli.EnvVars(client.EnvConfig),
				Usage: "client configuration `FILE` (default: client.yaml in the user config directory)"},
		},
		Action: tuiAction,
	}
}

// pingTimeout bounds how long the reader waits for the servers to answer.
const pingTimeout = 3 * time.Second

// openPool loads the client configuration and returns a pool on the server
// named by name ("" for the default), with a reason when it moved to
// another server because the default did not answer.
func openPool(ctx context.Context, cmd *cli.Command, name string) (*client.Pool, string, error) {
	cfg, err := client.LoadConfig(cmd.String("client-config"))
	if err != nil {
		return nil, "", cli.Exit(err.Error(), exitUsage)
	}
	if name != "" && name != tui.AllServers {
		if _, err := cfg.Server(name); err != nil {
			return nil, "", usagef("%s", err.Error())
		}
	}
	p := client.NewPool(cfg)
	if name != "" && name != tui.AllServers {
		if _, err := p.Use(name); err != nil {
			_ = p.Close()
			return nil, "", usagef("%s", err.Error())
		}
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	status := p.Status(pctx)
	cur := p.Current().Name
	var down []string
	for _, st := range status {
		if st.Up() {
			if st.Name == cur {
				return p, "", nil
			}
			continue
		}
		msg := fmt.Sprintf("%s (%s): %v", st.Name, st.URL, st.Err)
		if st.Name == cur && name != "" && name != tui.AllServers {
			_ = p.Close()
			return nil, "", cli.Exit("server "+msg, exitRuntime)
		}
		down = append(down, msg)
	}
	for _, st := range status {
		if st.Up() {
			_, _ = p.Use(st.Name)
			return p, fmt.Sprintf("%s does not answer: reading from %s", cur, st.Name), nil
		}
	}
	_ = p.Close()
	msg := "no newspaper server answers; start one with `newspaper serve`, or add servers to " + cfg.Path()
	if len(down) > 0 {
		msg += "\n  " + strings.Join(down, "\n  ")
	}
	return nil, "", cli.Exit(msg, exitRuntime)
}

func tuiAction(ctx context.Context, cmd *cli.Command) error {
	name := cmd.String("server")
	p, note, err := openPool(ctx, cmd, name)
	if err != nil {
		return err
	}
	b := tui.NewPool(p)
	defer func() { _ = b.Close() }()
	if name == tui.AllServers {
		if err := b.Use(tui.AllServers); err != nil {
			return cli.Exit(err.Error(), exitRuntime)
		}
	}
	if note != "" {
		_, _ = fmt.Fprintln(cmd.Root().ErrWriter, note)
	}
	in, out := cmd.Root().Reader, cmd.Root().Writer
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	if err := tui.Run(ctx, b, in, out); err != nil && !errors.Is(err, context.Canceled) {
		return cli.Exit(err.Error(), exitRuntime)
	}
	return nil
}
