// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/rangertaha/newspaper/internal/paths"
)

// EnvConfig names the client configuration file, overriding the default.
const EnvConfig = "NEWSPAPER_CLIENT_CONFIG"

// ConfigFile is the name of the client configuration in the user's config
// directory.
const ConfigFile = "client.yaml"

// DefaultURL is the server a new configuration points at: the newspaper
// service on this machine (see LocalSocket).
const DefaultURL = "local"

// defaultConfig is written on first use. It is a template to edit, so it
// keeps its comments.
const defaultConfig = `# newspaper client configuration: the servers that newspaper tui and
# newspaper mcp read from. The first is the default; choose another with
# --server NAME, or set NEWSPAPER_SERVER to a name or URL.
#
# url is one of:
#   local                  the newspaper service on this machine (gRPC)
#   unix:/path/to/socket   a service's socket on this machine (gRPC)
#   http://host:port       a service elsewhere (HTTP with JSON)
servers:
  - name: local
    url: ` + DefaultURL + `
#  - name: home
#    url: http://nas.lan:8080

# News search runs here, on this machine (newspaper search, the reader's
# :find, the MCP tool search_news); the results are sent to a server, which
# saves them and crawls their sites from then on. List the providers with
# newspaper providers.
# search:
#   provider: google-news          # the default
#   providers:
#     google-news: {country: US, language: en, period: 7d}
#     gdelt: {max_results: 100, exclude: [example.com]}
#     some-provider:
#       options: {api_key: "${SOME_PROVIDER_KEY}"}
`

// Server is a newspaper server in the configuration.
type Server struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

// Config is the client configuration.
type Config struct {
	Servers []Server `yaml:"servers"`
	Search  Search   `yaml:"search"`

	path    string
	created bool
}

// Path is the file the configuration was read from.
func (c *Config) Path() string { return c.path }

// Created reports whether LoadConfig created the file.
func (c *Config) Created() bool { return c.created }

// ConfigPath is where the client configuration lives:
// $NEWSPAPER_CLIENT_CONFIG, else client.yaml in the user's config directory
// (~/.config/newspaper/client.yaml).
func ConfigPath() (string, error) {
	if p := os.Getenv(EnvConfig); p != "" {
		return p, nil
	}
	dir, err := paths.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ConfigFile), nil
}

// LoadConfig reads the client configuration at path, or at ConfigPath when
// path is empty. If the file does not exist it is created with one server,
// DefaultURL.
func LoadConfig(path string) (*Config, error) {
	if path == "" {
		var err error
		if path, err = ConfigPath(); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(path)
	created := false
	if errors.Is(err, fs.ErrNotExist) {
		if err = writeNew(path, []byte(defaultConfig)); err != nil {
			return nil, fmt.Errorf("creating %s: %w", path, err)
		}
		data, created = []byte(defaultConfig), true
	} else if err != nil {
		return nil, err
	}
	c, err := ParseConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.path, c.created = path, created
	return c, nil
}

// writeNew creates path with data, failing if it exists, so two programs
// starting at once cannot clobber each other's file.
func writeNew(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// ParseConfig reads a client configuration from YAML.
func ParseConfig(data []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	seen := map[string]bool{}
	for i, s := range c.Servers {
		where := fmt.Sprintf("server %d", i+1)
		if s.Name == "" {
			return nil, fmt.Errorf("%s: no name", where)
		}
		if seen[s.Name] {
			return nil, fmt.Errorf("server %q: duplicate name", s.Name)
		}
		seen[s.Name] = true
		if err := checkURL(s.URL); err != nil {
			return nil, fmt.Errorf("server %q: %w", s.Name, err)
		}
	}
	if err := c.Search.check(); err != nil {
		return nil, err
	}
	return &c, nil
}

func checkURL(raw string) error {
	if raw == "local" {
		return nil
	}
	if path, ok := strings.CutPrefix(raw, "unix:"); ok {
		if !filepath.IsAbs(strings.TrimPrefix(path, "//")) {
			return fmt.Errorf("url %q: want unix:/absolute/path", raw)
		}
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("url %q: want local, unix:PATH, http://host:port or https://host", raw)
	}
	return nil
}

// Server returns the server named by name, which may also be a URL. An
// empty name means $NEWSPAPER_SERVER if set, else the first server.
func (c *Config) Server(name string) (Server, error) {
	if name == "" {
		name = os.Getenv(paths.EnvServer)
	}
	if name == "" {
		if len(c.Servers) == 0 {
			return Server{}, fmt.Errorf("no servers in %s", c.path)
		}
		return c.Servers[0], nil
	}
	for _, s := range c.Servers {
		if s.Name == name {
			return s, nil
		}
	}
	if name == "local" || strings.HasPrefix(name, "unix:") || strings.Contains(name, "://") {
		if err := checkURL(name); err != nil {
			return Server{}, err
		}
		for _, s := range c.Servers {
			if strings.TrimRight(s.URL, "/") == strings.TrimRight(name, "/") {
				return s, nil
			}
		}
		return Server{Name: name, URL: name}, nil
	}
	names := make([]string, len(c.Servers))
	for i, s := range c.Servers {
		names[i] = s.Name
	}
	return Server{}, fmt.Errorf("no server %q in %s (have %s)", name, c.path, strings.Join(names, ", "))
}

// expandEnv replaces ${VAR} with the environment's value.
func expandEnv(s string) string {
	return os.Expand(s, func(k string) string {
		if k == "$" {
			return "$"
		}
		return os.Getenv(k)
	})
}
