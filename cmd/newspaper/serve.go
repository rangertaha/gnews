// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/urfave/cli/v3"
	"google.golang.org/grpc"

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
			Usage: "configuration `FILE` (default: config.yaml in the user config directory, then " + paths.SystemConfigFile + ")"},
		&cli.StringFlag{Name: "db", Sources: cli.EnvVars(paths.EnvDB),
			Usage: "SQLite database `PATH` (default: the config's database, then news.db in the data directory)"},
		&cli.StringFlag{Name: "listen", Usage: "serve the HTTP API on `ADDR`, overriding the config's listen"},
		&cli.StringFlag{Name: "grpc-listen", Usage: "serve the gRPC API on `ADDR` (unix:PATH or a loopback address), overriding the config's grpc_listen"},
		&cli.BoolFlag{Name: "check", Usage: "check the configuration and exit"},
		&cli.BoolFlag{Name: "once", Usage: "run every job once, then exit (no scheduler, no API)"},
		&cli.StringFlag{Name: "log-format", Value: "text", Usage: "text or json"},
		&cli.StringFlag{Name: "log-level", Value: "info", Usage: "debug, info, warn or error"},
	}
	return &cli.Command{
		Name:  "serve",
		Usage: "run as a service: crawl sites and Google News on a schedule and serve the results over HTTP",
		Description: "Jobs, schedules and limits come from a YAML configuration file; see\n" +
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
	cfgPath, tried, err := paths.FindConfig(cmd.String("config"))
	if errors.Is(err, fs.ErrNotExist) {
		return usagef("no configuration file: pass --config FILE (looked in %s)", strings.Join(tried, ", "))
	} else if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	cfg, err := service.Load(cfgPath)
	if err != nil {
		return cli.Exit(fmt.Sprintf("%s: %v", cfgPath, err), exitUsage)
	}
	if l := cmd.String("listen"); l != "" {
		cfg.Listen = l
	}
	if l := cmd.String("grpc-listen"); l != "" {
		if l != service.GRPCOff {
			if err := service.CheckGRPCAddr(l); err != nil {
				return usagef("--grpc-listen %q: %v", l, err)
			}
		}
		cfg.GRPCListen = l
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
	log.Info("starting", "config", cfgPath, "database", dbPath, "jobs", len(cfg.Jobs))

	svc := service.New(cfg, st, netCfg, log)
	if cmd.Bool("once") {
		return svc.RunAll(ctx)
	}

	var srv *http.Server
	errc := make(chan error, 2) // one per server
	if cfg.Listen != "" {
		var mcpHandler http.Handler
		if cfg.MCP {
			m := newMCPServer(netCfg, false, st)
			mcpHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return m }, nil)
		}
		srv = svc.Server(cfg.Listen, mcpHandler)
		go func() {
			log.Info("API listening", "addr", "http://"+cfg.Listen, "mcp", cfg.MCP, "auth", cfg.APIToken != "")
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	var gsrv *grpc.Server
	if cfg.GRPCListen != "" && cfg.GRPCListen != service.GRPCOff {
		lis, err := service.ListenGRPC(cfg.GRPCListen)
		if err != nil {
			return cli.Exit("grpc_listen: "+err.Error(), exitRuntime)
		}
		gsrv = svc.GRPCServer()
		go func() {
			log.Info("gRPC listening", "addr", cfg.GRPCListen)
			if err := gsrv.Serve(lis); err != nil {
				errc <- err
			}
		}()
	}
	if err := svc.Start(); err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}

	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case err := <-errc:
		log.Error("API server failed", "err", err)
		if gsrv != nil {
			gsrv.Stop()
		}
		ctx = context.Background()
		defer func() { _ = svc.Stop(ctx) }()
		return cli.Exit(err.Error(), exitRuntime)
	}
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if srv != nil {
		if err := srv.Shutdown(sctx); err != nil {
			log.Warn("API shutdown", "err", err)
		}
	}
	if gsrv != nil {
		svc.StopGRPC(sctx, gsrv)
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
