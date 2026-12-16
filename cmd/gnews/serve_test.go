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
	if r := runCLI(t, "", "serve", "--config", bad, "--check"); r.code != exitUsage || !strings.Contains(r.stderr, "set site") {
		t.Errorf("bad config: %d %s", r.code, r.stderr)
	}

	// First run: the configuration is created, and it checks out.
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("NEWSPAPER_CONFIG", "")
	t.Setenv("CONFIGURATION_DIRECTORY", "")
	created := filepath.Join(home, "newspaper", "service.yaml")
	if _, err := os.Stat("/etc/newspaper/service.yaml"); err != nil && os.Geteuid() != 0 {
		r := runCLI(t, "", "serve", "--check")
		mustOK(t, r)
		if !strings.Contains(r.stdout, created+": OK, 0 jobs") || !strings.Contains(r.stderr, "file="+created) {
			t.Errorf("first run: %q %q", r.stdout, r.stderr)
		}
		if _, err := os.Stat(created); err != nil {
			t.Error(err)
		}
	}

	// --init creates the file where asked, once.
	at := filepath.Join(t.TempDir(), "etc", "service.yaml")
	mustOK(t, runCLI(t, "", "serve", "--config", at, "--init"))
	if b, err := os.ReadFile(at); err != nil || !strings.Contains(string(b), "jobs: []") {
		t.Fatalf("init: %v", err)
	}
	_ = os.WriteFile(at, []byte("jobs: []\n# mine\n"), 0o644)
	mustOK(t, runCLI(t, "", "serve", "--config", at, "--init"))
	if b, _ := os.ReadFile(at); string(b) != "jobs: []\n# mine\n" {
		t.Error("--init replaced an existing file")
	}
}

func TestServeOnce(t *testing.T) {
	base := site(t)
	cfg := writeConfig(t, "defaults: {max_age: \"off\"}\njobs: [{name: local, site: '"+base+"', schedule: '@hourly', nlp: false}]\n")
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

func TestTUIFlags(t *testing.T) {
	t.Setenv("NEWSPAPER_CLIENT_CONFIG", filepath.Join(t.TempDir(), "client.yaml"))
	sock := "unix:" + filepath.Join(t.TempDir(), "none.sock")
	if r := runCLI(t, "", "tui", "--server", sock); r.code != exitRuntime || !strings.Contains(r.stderr, "server "+sock) {
		t.Errorf("no server: %d %s", r.code, r.stderr)
	}
	if r := runCLI(t, "", "tui", "--server", "nope"); r.code != exitUsage || !strings.Contains(r.stderr, `no server "nope"`) {
		t.Errorf("unknown server: %d %s", r.code, r.stderr)
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("RUNTIME_DIRECTORY", "")
	if r := runCLI(t, "", "tui"); r.code != exitRuntime || !strings.Contains(r.stderr, "no newspaper server answers") {
		t.Errorf("nothing running: %d %s", r.code, r.stderr)
	}
}
