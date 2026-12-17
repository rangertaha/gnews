// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/urfave/cli/v3"

	"github.com/rangertaha/newspaper/internal/paths"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

// shutdownTimeout bounds how long serve waits for running jobs and requests
// when asked to stop.
const shutdownTimeout = 30 * time.Second

func serveCommand() *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "config", Aliases: []string{"c"}, Sources: cli.EnvVars(paths.EnvConfig),
			Usage: "configuration `FILE` (default: service.yaml in the user config directory, then " + paths.SystemConfigFile + "; created if missing)"},
		&cli.BoolFlag{Name: "init", Usage: "create the configuration file if it is missing, then exit"},
		&cli.StringFlag{Name: "db", Sources: cli.EnvVars(paths.EnvDB),
			Usage: "SQLite database `PATH` (default: the config's database, then news.db in the data directory)"},
		&cli.StringFlag{Name: "listen", Usage: "serve the public HTTP/JSON API on `ADDR` (or off), overriding the config's listen"},
		&cli.StringFlag{Name: "socket", Usage: "serve local gRPC clients on the Unix socket `PATH` (or off), overriding the config's socket"},
		&cli.BoolFlag{Name: "check", Usage: "check the configuration and exit"},
		&cli.BoolFlag{Name: "once", Usage: "run every job once, then exit (no scheduler, no API)"},
		&cli.StringFlag{Name: "log-format", Value: "text", Usage: "text or json"},
		&cli.StringFlag{Name: "log-level", Value: "info", Usage: "debug, info, warn or error"},
	}
	return &cli.Command{
		Name:    "server",
		Aliases: []string{"serve"},
		Usage:   "run as a service: crawl sites and Google News on a schedule and serve the results over HTTP",
		Description: "Jobs, schedules and limits come from a YAML configuration file, created\n" +
			"with the defaults on first run; see\n" +
			"https://rangertaha.github.io/newspaper/user_guide/service.html for the format.\n" +
			"Network flags set the defaults for every request the jobs make.",
		Flags:  append(flags, networkFlags()...),
		Action: serveAction,
	}
}

func serveAction(ctx context.Context, cmd *cli.Command) error {
	log, err := newLogger(cmd)
	if err != nil {
		return err
	}
	cfgPath, _, err := paths.FindConfig(cmd.String("config"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// First run: write the defaults, to edit later.
	case err != nil:
		return cli.Exit(err.Error(), exitRuntime)
	}
	if _, serr := os.Stat(cfgPath); errors.Is(serr, fs.ErrNotExist) {
		if err := service.WriteDefaultConfig(cfgPath); err != nil && !service.IsExist(err) {
			return cli.Exit(fmt.Sprintf("creating %s: %v", cfgPath, err), exitRuntime)
		} else if err == nil {
			log.Info("created configuration", "file", cfgPath)
		}
	}
	if cmd.Bool("init") {
		return nil
	}
	cfg, err := service.Load(cfgPath)
	if err != nil {
		return cli.Exit(fmt.Sprintf("%s: %v", cfgPath, err), exitUsage)
	}
	if l := cmd.String("listen"); l != "" {
		cfg.Listen = l
	}
	if p := cmd.String("socket"); p != "" {
		cfg.Socket = p
	}
	if cmd.Bool("check") {
		_, err := fmt.Fprintf(cmd.Root().Writer, "%s: OK, %d jobs\n", cfgPath, len(cfg.Jobs))
		return err
	}
	netCfg, err := configFrom(cmd)
	if err != nil {
		return err
	}

	dbPath := cmd.String("db")
	if dbPath == "" {
		dbPath = cfg.Database
	}
	if dbPath == "" {
		if dbPath, err = paths.DefaultDB(); err != nil {
			return cli.Exit("cannot find a data directory: pass --db PATH", exitUsage)
		}
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	defer func() { _ = st.Close() }()
	// The file holds the defaults; settings clients changed (UpdateConfig)
	// are kept in the database and applied on top. Flags still win.
	if cfg, err = service.LoadEffective(cfgPath, st); err != nil {
		return cli.Exit(fmt.Sprintf("%s: %v", cfgPath, err), exitUsage)
	}
	if l := cmd.String("listen"); l != "" {
		cfg.Listen = l
	}
	if p := cmd.String("socket"); p != "" {
		cfg.Socket = p
	}
	log.Info("starting", "config", cfgPath, "database", dbPath, "jobs", len(cfg.Jobs))

	svc := service.New(cfg, st, netCfg, log)
	if err := svc.SetConfigFile(cfgPath); err != nil {
		return cli.Exit(fmt.Sprintf("%s: %v", cfgPath, err), exitUsage)
	}
	if cmd.Bool("once") {
		err := svc.RunAll(ctx)
		// Its background loops (probes, feeds, expiry) stop before the
		// store they use is closed.
		stop, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = svc.Stop(stop)
		return err
	}

	var mcpHandler http.Handler
	if cfg.MCP {
		m := newMCPServer(netCfg, false, st, nil)
		mcpHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return m }, nil)
	}
	var servers []*http.Server
	errc := make(chan error, 2) // one per server
	serveOn := func(srv *http.Server, l net.Listener, msg string, args ...any) {
		servers = append(servers, srv)
		go func() {
			log.Info(msg, args...)
			if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	if cfg.Socket != service.Off {
		l, err := service.ListenSocket(cfg.Socket)
		if err != nil {
			return cli.Exit("socket: "+err.Error(), exitRuntime)
		}
		serveOn(svc.LocalServer(mcpHandler), l, "local gRPC listening", "socket", cfg.Socket)
	}
	if cfg.Listen != service.Off {
		l, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			for _, srv := range servers {
				_ = srv.Close()
			}
			return cli.Exit("listen: "+err.Error(), exitRuntime)
		}
		serveOn(svc.Server(cfg.Listen, mcpHandler), l, "public HTTP/JSON listening", "url", "http://"+cfg.Listen, "mcp", cfg.MCP)
	}
	if err := svc.Start(); err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}

	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case err := <-errc:
		log.Error("API server failed", "err", err)
		for _, srv := range servers {
			_ = srv.Close()
		}
		ctx = context.Background()
		defer func() { _ = svc.Stop(ctx) }()
		return cli.Exit(err.Error(), exitRuntime)
	}
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(sctx); err != nil {
			log.Warn("API shutdown", "err", err)
		}
	}
	if err := svc.Stop(sctx); err != nil {
		log.Warn("jobs did not finish in time", "err", err)
	}
	log.Info("stopped")
	return nil
}

func newLogger(cmd *cli.Command) (*slog.Logger, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(cmd.String("log-level"))); err != nil {
		return nil, usagef("--log-level %q: want debug, info, warn or error", cmd.String("log-level"))
	}
	opts := &slog.HandlerOptions{Level: level}
	w := cmd.Root().ErrWriter
	switch cmd.String("log-format") {
	case "text":
		return slog.New(slog.NewTextHandler(w, opts)), nil
	case "json":
		return slog.New(slog.NewJSONHandler(w, opts)), nil
	}
	return nil, usagef("--log-format %q: want text or json", cmd.String("log-format"))
}
