// SPDX-License-Identifier: MIT

package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// gnews's own files move from the folders named newspaper before 1.0;
// anything else there (newspaper-rs's files) stays, and so does a file
// already in the new place.
func TestMigrate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG layout")
	}
	root := t.TempDir()
	for k, v := range map[string]string{"HOME": root, "XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_DATA_HOME": filepath.Join(root, "data"), "XDG_CACHE_HOME": filepath.Join(root, "cache"),
		"STATE_DIRECTORY": ""} {
		t.Setenv(k, v)
	}
	write := func(p, body string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	write(old("config", "newspaper", "service.yaml"), "old")
	write(old("config", "newspaper", "client.yaml"), "old")
	write(old("config", "gnews", "client.yaml"), "new")
	write(old("config", "newspaper", "config.toml"), "rust")
	write(old("data", "newspaper", "news.db"), "db")
	write(old("data", "newspaper", "articles.db"), "rust")
	moved := Migrate()
	if len(moved) != 2 {
		t.Errorf("moved %v", moved)
	}
	for p, want := range map[string]string{
		old("config", "gnews", "service.yaml"):    "old",
		old("config", "gnews", "client.yaml"):     "new",
		old("config", "newspaper", "client.yaml"): "old",
		old("config", "newspaper", "config.toml"): "rust",
		old("data", "gnews", "news.db"):           "db",
		old("data", "newspaper", "articles.db"):   "rust",
	} {
		if b, err := os.ReadFile(p); err != nil || string(b) != want {
			t.Errorf("%s: %q %v, want %q", p, b, err, want)
		}
	}
	if again := Migrate(); len(again) != 0 {
		t.Errorf("second run moved %v", again)
	}
}

func TestOldVariables(t *testing.T) {
	t.Setenv("GNEWS_DB", "")
	os.Unsetenv("GNEWS_DB")
	t.Setenv("NEWSPAPER_DB", "/tmp/old.db")
	useOldVariables()
	if os.Getenv(EnvDB) != "/tmp/old.db" {
		t.Errorf("GNEWS_DB = %q", os.Getenv(EnvDB))
	}
}
