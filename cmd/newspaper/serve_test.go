// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rangertaha/newspaper/store"
)

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestServeCheck(t *testing.T) {
	good := writeConfig(t, "jobs: [{name: a, site: 'https://a.example', schedule: '@hourly'}]\n")
	r := runCLI(t, "", "serve", "--config", good, "--check")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "OK, 1 jobs") {
		t.Errorf("stdout = %q", r.stdout)
	}

	bad := writeConfig(t, "jobs: [{name: a, schedule: '@hourly'}]\n")
	if r := runCLI(t, "", "serve", "--config", bad, "--check"); r.code != exitUsage || !strings.Contains(r.stderr, "exactly one of site and gnews") {
		t.Errorf("bad config: %d %s", r.code, r.stderr)
	}

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("NEWSPAPER_CONFIG", "")
	if _, err := os.Stat("/etc/newspaper/config.yaml"); err != nil {
		if r := runCLI(t, "", "serve", "--check"); r.code != exitUsage || !strings.Contains(r.stderr, "no configuration file") {
			t.Errorf("no config: %d %s", r.code, r.stderr)
		}
	}
}

func TestServeOnce(t *testing.T) {
	base := site(t)
	cfg := writeConfig(t, "jobs: [{name: local, site: '"+base+"', schedule: '@hourly', nlp: false}]\n")
	db := filepath.Join(t.TempDir(), "data", "news.db")
	mustOK(t, runCLI(t, "", "serve", "--config", cfg, "--db", db, "--once", "--log-level", "warn"))

	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	runs, err := st.ListRuns("local", 0)
	if err != nil || len(runs) != 1 || runs[0].Found == 0 || runs[0].FinishedAt == nil {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
}

func TestDBDefaultsToDataDir(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("STATE_DIRECTORY", "")
	t.Setenv("NEWSPAPER_DB", "")
	if r := runCLI(t, "", "db", "stats"); r.code != exitUsage || !strings.Contains(r.stderr, filepath.Join(data, "newspaper", "news.db")) {
		t.Errorf("missing default db: %d %s", r.code, r.stderr)
	}
	st, err := store.Open(filepath.Join(data, "newspaper", "news.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	mustOK(t, runCLI(t, "", "db", "stats"))
}

func TestServeGRPCListenFlag(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg, []byte("jobs: [{name: a, site: 'https://a.example', schedule: '@daily'}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runCLI(t, "", "serve", "--config", cfg, "--grpc-listen", "0.0.0.0:9090", "--check"); r.code != exitUsage || !strings.Contains(r.stderr, "loopback") {
		t.Errorf("public --grpc-listen: %d %s", r.code, r.stderr)
	}
	for _, ok := range []string{"localhost:9090", "unix:/tmp/n.sock", "off"} {
		if r := runCLI(t, "", "serve", "--config", cfg, "--grpc-listen", ok, "--check"); r.code != 0 {
			t.Errorf("--grpc-listen %s: %d %s", ok, r.code, r.stderr)
		}
	}
}

func TestTUIFlags(t *testing.T) {
	if r := runCLI(t, "", "tui", "--server", "localhost:1", "--db", "x.db"); r.code != exitUsage || !strings.Contains(r.stderr, "not both") {
		t.Errorf("--server and --db: %d %s", r.code, r.stderr)
	}
	sock := "unix:" + filepath.Join(t.TempDir(), "none.sock")
	if r := runCLI(t, "", "tui", "--server", sock); r.code != exitRuntime || !strings.Contains(r.stderr, "no newspaper server at "+sock) {
		t.Errorf("no server: %d %s", r.code, r.stderr)
	}
}
