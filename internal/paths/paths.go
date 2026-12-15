// SPDX-License-Identifier: MIT

// Package paths says where newspaper keeps its configuration and data, by the
// platform's conventions: the XDG Base Directory specification on Linux and
// BSD, ~/Library/Application Support on macOS and %AppData% / %LocalAppData%
// on Windows, with /etc/newspaper and /var/lib/newspaper for a system
// service.
package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

const app = "newspaper"

// Environment variables that override the defaults.
const (
	EnvConfig = "NEWSPAPER_CONFIG" // configuration file
	EnvDB     = "NEWSPAPER_DB"     // SQLite database
	EnvServer = "NEWSPAPER_SERVER" // gRPC address of a running newspaper serve
)

// SystemConfigFile is the configuration file of a system-wide service.
const SystemConfigFile = "/etc/newspaper/config.yaml"

// ConfigDir is the per-user configuration directory:
// $XDG_CONFIG_HOME/newspaper (~/.config/newspaper), ~/Library/Application
// Support/newspaper on macOS, %AppData%\newspaper on Windows.
func ConfigDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, app), nil
}

// DataDir is the per-user data directory, where the database lives:
// $XDG_DATA_HOME/newspaper (~/.local/share/newspaper), ~/Library/Application
// Support/newspaper on macOS, %LocalAppData%\newspaper on Windows. Under
// systemd with StateDirectory= set, it is $STATE_DIRECTORY.
func DataDir() (string, error) {
	if d := os.Getenv("STATE_DIRECTORY"); d != "" {
		// systemd may pass several, colon-separated; the first is ours.
		return filepath.SplitList(d)[0], nil
	}
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LocalAppData"); d != "" {
			return filepath.Join(d, app), nil
		}
	case "darwin", "ios":
		d, err := os.UserConfigDir() // ~/Library/Application Support
		if err != nil {
			return "", err
		}
		return filepath.Join(d, app), nil
	default:
		if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
			return filepath.Join(d, app), nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", app), nil
}

// DefaultDB is the database file used when none is given: news.db in DataDir.
func DefaultDB() (string, error) {
	d, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "news.db"), nil
}

// DefaultSocket is the Unix socket the service serves gRPC on unless told
// otherwise, and where clients look for it: $RUNTIME_DIRECTORY/grpc.sock
// under systemd with RuntimeDirectory= set, else
// $XDG_RUNTIME_DIR/newspaper/grpc.sock, else grpc.sock in DataDir.
func DefaultSocket() (string, error) {
	if d := os.Getenv("RUNTIME_DIRECTORY"); d != "" {
		return filepath.Join(filepath.SplitList(d)[0], "grpc.sock"), nil
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(d) {
		return filepath.Join(d, app, "grpc.sock"), nil
	}
	d, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "grpc.sock"), nil
}

// FindConfig returns the configuration file to use: explicit if set, else
// $NEWSPAPER_CONFIG, else config.yaml in ConfigDir, else SystemConfigFile.
// It returns the candidates it looked at when none exists.
func FindConfig(explicit string) (string, []string, error) {
	if explicit != "" {
		return explicit, nil, nil
	}
	if env := os.Getenv(EnvConfig); env != "" {
		return env, nil, nil
	}
	var tried []string
	if d, err := ConfigDir(); err == nil {
		tried = append(tried, filepath.Join(d, "config.yaml"))
	}
	if runtime.GOOS != "windows" {
		tried = append(tried, SystemConfigFile)
	}
	for _, p := range tried {
		if _, err := os.Stat(p); err == nil {
			return p, tried, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", tried, err
		}
	}
	return "", tried, fs.ErrNotExist
}
