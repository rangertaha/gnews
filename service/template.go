// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// DefaultConfig is the service configuration written on first run: every
// setting at its default, commented, and no jobs, so the service starts and
// serves clients until jobs are added.
const DefaultConfig = `# newspaper service configuration. ${VAR} is replaced by the environment
# variable. Check it with: newspaper serve --check
# Every setting below is at its default; uncomment to change it.

# Local clients (newspaper tui, newspaper mcp) connect to this Unix socket
# with gRPC. Every user on the machine may connect. "off" for none.
# socket: /run/newspaper/newspaper.sock

# The public API: HTTP with JSON bodies, plus /healthz, /readyz and
# /metrics. There is no authentication: use 0.0.0.0:8080 only on a network
# you trust, or behind a proxy that checks who is asking. "off" for none.
# listen: localhost:8080

# Also serve MCP (streamable HTTP) at /mcp on the socket and the address.
# mcp: false

# The SQLite database (default: news.db in the data directory).
# database: /var/lib/newspaper/news.db

# Time zone for the schedules (default: the local zone).
# timezone: UTC

# politeness:
#   per_host: 2       # concurrent requests to one site
#   delay: 1s         # between requests to one site
#   concurrency: 4    # articles downloaded at once per job
#   block_for: 6h     # skip a site this long after bot protection blocks us
#   timeout: 20s      # per request

# retry:
#   attempts: 3       # tries within a run (timeouts, 429, 5xx)
#   backoff: 2s       # first wait between them, doubled each time
#   max_attempts: 5   # runs that may retry a URL before giving up on it
#   later: 1h         # wait before the next run retries, doubled each time

# defaults:
#   limit: 50         # new articles per run
#   nlp: true         # keywords, summary and entities
#   jitter: 2m        # random delay before each scheduled run

# Jobs build a news site or run a Google News search on a cron schedule and
# save the articles not saved yet.
jobs: []
#  - name: guardian
#    site: https://www.theguardian.com
#    schedule: "*/30 * * * *"
#  - name: ai-news
#    gnews: {keyword: "artificial intelligence", period: 1d, max_results: 50}
#    schedule: "@hourly"
`

// WriteDefaultConfig creates the configuration file at path with
// DefaultConfig, and its directory if needed. It never replaces a file:
// if path exists it returns an error that matches fs.ErrExist.
func WriteDefaultConfig(path string) error {
	if _, err := Parse(DefaultConfig); err != nil {
		return fmt.Errorf("default configuration: %w", err) // a bug, caught by the tests
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(DefaultConfig); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}

// IsExist reports whether err says a file already exists.
func IsExist(err error) bool { return errors.Is(err, fs.ErrExist) }
