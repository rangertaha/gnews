// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper/client"
)

func configCommand() *cli.Command {
	show := func(ctx context.Context, cmd *cli.Command) error {
		c, server, err := connect(cmd)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		sc, err := c.Config(ctx)
		if err != nil {
			return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
		}
		return printConfig(cmd, sc)
	}
	showFlags := append([]cli.Flag{
		&cli.BoolFlag{Name: "overrides", Usage: "show only the settings clients changed"},
		&cli.BoolFlag{Name: "file", Usage: "show the configuration file as written (the defaults)"},
		&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "yaml", Usage: "yaml or json"},
	}, serverFlags()...)
	return &cli.Command{
		Name:  "config",
		Usage: "show or change a running server's configuration",
		Description: "A server's configuration file holds the defaults. Settings changed here are kept on\n" +
			"the server, on top of the file, and most take effect at once; those read only at\n" +
			"start (listen, socket, politeness.workers, ...) are listed as waiting for a restart.\n\n" +
			"  news config                                   the configuration in force\n" +
			"  news config set politeness.delay=2s articles.ttl=30d\n" +
			"  news config set 'jobs.0.schedule=@every 10m' notify.enabled=false\n" +
			"  news config reset politeness.delay           back to the file's value",
		Flags:  showFlags,
		Action: show,
		Commands: []*cli.Command{
			{Name: "show", Usage: "show the configuration in force", Flags: showFlags, Action: show},
			{Name: "set", Usage: "change settings: PATH=VALUE, VALUE in YAML", ArgsUsage: "PATH=VALUE...", Flags: serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					set := map[string]string{}
					for _, a := range cmd.Args().Slice() {
						p, v, ok := strings.Cut(a, "=")
						if !ok || strings.TrimSpace(p) == "" {
							return cli.Exit(fmt.Sprintf("%q: want PATH=VALUE, e.g. politeness.delay=2s", a), exitUsage)
						}
						set[strings.TrimSpace(p)] = v
					}
					if len(set) == 0 {
						return cli.Exit("give PATH=VALUE settings", exitUsage)
					}
					return updateConfig(ctx, cmd, set, nil)
				}},
			{Name: "reset", Usage: "bring settings back to the file's value", ArgsUsage: "PATH...", Flags: serverFlags(),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() == 0 {
						return cli.Exit("give the settings' PATHs", exitUsage)
					}
					return updateConfig(ctx, cmd, nil, cmd.Args().Slice())
				}},
		},
	}
}

func updateConfig(ctx context.Context, cmd *cli.Command, set map[string]string, reset []string) error {
	c, server, err := connect(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	sc, err := c.UpdateConfig(ctx, set, reset)
	if err != nil {
		return cli.Exit(fmt.Sprintf("server %s: %v", server, err), exitRuntime)
	}
	w := cmd.Root().Writer
	for _, o := range sc.Overrides {
		if _, err := fmt.Fprintf(w, "%s = %s\n", o.Path, o.Value); err != nil {
			return err
		}
	}
	if len(sc.Restart) > 0 {
		_, err = fmt.Fprintf(w, "takes effect at the next start: %s\n", strings.Join(sc.Restart, ", "))
	}
	return err
}

func printConfig(cmd *cli.Command, sc client.ServerConfig) error {
	w := cmd.Root().Writer
	if cmd.String("output-format") == "json" {
		if sc.Overrides == nil {
			sc.Overrides = []client.ConfigOverride{}
		}
		return writeJSON(w, sc)
	}
	switch {
	case cmd.Bool("overrides"):
		if len(sc.Overrides) == 0 {
			_, err := fmt.Fprintf(w, "No settings changed: the server runs %s as written.\n", sc.File)
			return err
		}
		for _, o := range sc.Overrides {
			if _, err := fmt.Fprintf(w, "%s = %s\n", o.Path, o.Value); err != nil {
				return err
			}
		}
	case cmd.Bool("file"):
		_, err := fmt.Fprint(w, sc.FileYAML)
		return err
	default:
		if _, err := fmt.Fprintf(w, "# %s, with %d changed settings\n%s", sc.File, len(sc.Overrides), sc.Effective); err != nil {
			return err
		}
	}
	if len(sc.Restart) > 0 {
		_, err := fmt.Fprintf(w, "# takes effect at the next start: %s\n", strings.Join(sc.Restart, ", "))
		return err
	}
	return nil
}
