// SPDX-License-Identifier: MIT

// Package paths says where gnews keeps its configuration and data, by the
// platform's conventions: the XDG Base Directory specification on Linux and
// BSD, ~/Library/Application Support on macOS and %AppData% / %LocalAppData%
// on Windows. A system service uses the Linux standard locations, set by
// systemd: /etc/gnews, /var/lib/gnews, /var/cache/gnews and /run/gnews.
package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

const app = "gnews"

// oldApp is the name the folders had before 1.0; Migrate moves them.
const oldApp = "newspaper"

// Environment variables that override the defaults.
const (
	EnvConfig = "GNEWS_CONFIG" // service configuration file
	EnvDB     = "GNEWS_DB"     // SQLite database
	EnvServer = "GNEWS_SERVER" // server clients use: a name from client.yaml, a URL or unix:PATH
)

// The variables' names before 1.0, still read when the new one is unset.
func init() { useOldVariables() }

func useOldVariables() {
	for _, v := range []string{EnvConfig, EnvDB, EnvServer, "GNEWS_CLIENT_CONFIG"} {
		old := "NEWSPAPER_" + v[len("GNEWS_"):]
		if _, set := os.LookupEnv(v); !set {
			if val, ok := os.LookupEnv(old); ok {
				_ = os.Setenv(v, val)
			}
		}
	}
}

// ServiceConfigFile is the name of the service configuration file.
const ServiceConfigFile = "service.yaml"

// SystemConfigFile is the configuration file of a system-wide service.
const SystemConfigFile = "/etc/gnews/" + ServiceConfigFile

// ConfigDir is the per-user configuration directory:
// $XDG_CONFIG_HOME/gnews (~/.config/gnews), ~/Library/Application
// Support/gnews on macOS, %AppData%\gnews on Windows.
func ConfigDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, app), nil
}

// DataDir is the per-user data directory, where the database and the
// article texts live: $XDG_DATA_HOME/gnews (~/.local/share/gnews),
// ~/Library/Application Support/gnews on macOS, %LocalAppData%\gnews on
// Windows. Under systemd with StateDirectory= set, it is $STATE_DIRECTORY
// (/var/lib/gnews).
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

// SystemSocket is the system service's Unix socket (systemd
// RuntimeDirectory=gnews).
const SystemSocket = "/run/gnews/gnews.sock"

// socketFile is the socket's file name.
const socketFile = "gnews.sock"

// CacheDir is where downloads and other data that can be fetched again are
// kept: $CACHE_DIRECTORY under systemd (/var/cache/gnews), else
// $XDG_CACHE_HOME/gnews (~/.cache/gnews), ~/Library/Caches/gnews on macOS,
// %LocalAppData%\gnews on Windows, else gnews in the temporary directory.
func CacheDir() string {
	if d := os.Getenv("CACHE_DIRECTORY"); d != "" {
		return filepath.SplitList(d)[0]
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, app)
	}
	return filepath.Join(os.TempDir(), app)
}

// DefaultSocket is the Unix socket the service serves local clients on
// unless told otherwise: $RUNTIME_DIRECTORY/gnews.sock under systemd
// (/run/gnews/gnews.sock), else $XDG_RUNTIME_DIR/gnews/gnews.sock, else
// gnews.sock in DataDir.
func DefaultSocket() (string, error) {
	if d := os.Getenv("RUNTIME_DIRECTORY"); d != "" {
		return filepath.Join(filepath.SplitList(d)[0], socketFile), nil
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(d) {
		return filepath.Join(d, app, socketFile), nil
	}
	d, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, socketFile), nil
}

// FindConfig returns the service configuration file to use: explicit if
// set, else $GNEWS_CONFIG, else service.yaml in $CONFIGURATION_DIRECTORY
// (systemd), else service.yaml in ConfigDir, else SystemConfigFile. When
// none exists it returns fs.ErrNotExist, the candidates it looked at, and
// the path to create one at: the systemd directory, SystemConfigFile for
// root, else the user's.
func FindConfig(explicit string) (string, []string, error) {
	if explicit != "" {
		return explicit, nil, nil
	}
	if env := os.Getenv(EnvConfig); env != "" {
		return env, nil, nil
	}
	var tried []string
	if d := os.Getenv("CONFIGURATION_DIRECTORY"); d != "" {
		tried = append(tried, filepath.Join(filepath.SplitList(d)[0], ServiceConfigFile))
	}
	user := ""
	if d, err := ConfigDir(); err == nil {
		user = filepath.Join(d, ServiceConfigFile)
		tried = append(tried, user)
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
	create := user
	switch {
	case os.Getenv("CONFIGURATION_DIRECTORY") != "":
		create = tried[0]
	case runtime.GOOS != "windows" && os.Geteuid() == 0, create == "":
		create = SystemConfigFile
	}
	return create, tried, fs.ErrNotExist
}

// Migrate moves gnews's own files from the folders it used before 1.0,
// named newspaper, to the gnews ones: service.yaml and client.yaml from
// ~/.config/newspaper, and news.db from ~/.local/share/newspaper, each
// only when the new file does not exist yet. Only these files move:
// newspaper-rs keeps its own files in the same folders. The cache is left
// to refill, and texts saved there before 1.0 are still read from it (see
// LegacyTextDirs). It returns the files it moved.
func Migrate() []string {
	var moved []string
	move := func(fromDir, toDir string, names ...string) {
		for _, n := range names {
			from, to := filepath.Join(fromDir, n), filepath.Join(toDir, n)
			if _, err := os.Stat(to); !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if fi, err := os.Stat(from); err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if os.MkdirAll(toDir, 0o700) == nil && os.Rename(from, to) == nil {
				moved = append(moved, to)
			}
		}
	}
	if d, err := os.UserConfigDir(); err == nil {
		move(filepath.Join(d, oldApp), filepath.Join(d, app), ServiceConfigFile, "client.yaml")
	}
	if os.Getenv("STATE_DIRECTORY") == "" {
		if d, err := DataDir(); err == nil {
			// The write-ahead log first, so the database never moves without it.
			move(filepath.Join(filepath.Dir(d), oldApp), d, "news.db-wal", "news.db-shm", "news.db")
		}
	}
	return moved
}

// LegacyTextDirs are where article texts were kept before 1.0: the user
// cache directory, which newspaper-rs shared, and newspaper-rs's data
// directory, where it moved that folder. The store still reads a text
// from them when it is not in the new place.
func LegacyTextDirs() []string {
	var out []string
	if d, err := os.UserCacheDir(); err == nil {
		out = append(out, filepath.Join(d, oldApp, "articles"))
	}
	if d, err := DataDir(); err == nil && os.Getenv("STATE_DIRECTORY") == "" {
		out = append(out, filepath.Join(filepath.Dir(d), oldApp, "articles"))
	}
	return out
}
