// SPDX-License-Identifier: MIT

package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDataDir(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG layout")
	}
	t.Setenv("STATE_DIRECTORY", "")
	t.Setenv("XDG_DATA_HOME", "/xdg/data")
	if d, _ := DataDir(); d != "/xdg/data/newspaper" {
		t.Errorf("XDG_DATA_HOME: %s", d)
	}
	t.Setenv("XDG_DATA_HOME", "relative/ignored")
	t.Setenv("HOME", "/home/u")
	if d, _ := DataDir(); d != "/home/u/.local/share/newspaper" {
		t.Errorf("default: %s", d)
	}
	t.Setenv("STATE_DIRECTORY", "/var/lib/newspaper:/var/lib/other")
	if p, _ := DefaultDB(); p != "/var/lib/newspaper/news.db" {
		t.Errorf("systemd: %s", p)
	}
}

func TestFindConfig(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG layout")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(EnvConfig, "")
	if p, _, _ := FindConfig("/explicit.yaml"); p != "/explicit.yaml" {
		t.Errorf("explicit: %s", p)
	}
	t.Setenv(EnvConfig, "/from/env.yaml")
	if p, _, _ := FindConfig(""); p != "/from/env.yaml" {
		t.Errorf("env: %s", p)
	}
	t.Setenv(EnvConfig, "")
	user := filepath.Join(dir, "newspaper", "config.yaml")
	if _, err := os.Stat(SystemConfigFile); err != nil {
		if _, tried, err := FindConfig(""); !errors.Is(err, fs.ErrNotExist) || len(tried) != 2 || tried[0] != user {
			t.Errorf("none: %v %v", tried, err)
		}
	}
	_ = os.MkdirAll(filepath.Dir(user), 0o755)
	_ = os.WriteFile(user, []byte("jobs: []"), 0o600)
	if p, _, err := FindConfig(""); p != user || err != nil {
		t.Errorf("user: %s %v", p, err)
	}
}

func TestDefaultSocket(t *testing.T) {
	t.Setenv("RUNTIME_DIRECTORY", "/run/newspaper")
	if got, _ := DefaultSocket(); got != filepath.Join("/run/newspaper", "grpc.sock") {
		t.Errorf("systemd: %s", got)
	}
	t.Setenv("RUNTIME_DIRECTORY", "")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if got, _ := DefaultSocket(); got != filepath.Join("/run/user/1000", "newspaper", "grpc.sock") {
		t.Errorf("XDG: %s", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", "relative")
	t.Setenv("STATE_DIRECTORY", "/var/lib/newspaper")
	if got, _ := DefaultSocket(); got != filepath.Join("/var/lib/newspaper", "grpc.sock") {
		t.Errorf("fallback: %s", got)
	}
}
