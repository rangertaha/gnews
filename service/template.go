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
# variable. Check it with: gnews server --check
# Every setting below is at its default; uncomment to change it.

# Local clients (gnews tui, gnews mcp) connect to this Unix socket
# with gRPC. Every user on the machine may connect. "off" for none.
# socket: /run/newspaper/newspaper.sock

# The public API: HTTP with JSON bodies, plus /healthz, /readyz and
# /metrics. There is no authentication: use 0.0.0.0:8080 only on a network
# you trust, or behind a proxy that checks who is asking. "off" for none.
# listen: localhost:8080

# Also serve MCP (streamable HTTP) at /mcp on the socket and the address.
# mcp: false
# pprof: false       # Go profiles at /debug/pprof/ on the listener

# The SQLite database (default: news.db in the data directory).
# database: /var/lib/newspaper/news.db

# Time zone for the schedules (default: the local zone).
# timezone: UTC

# politeness:
#   per_host: 2       # concurrent requests to one site
#   delay: 1s         # between requests to one site
#   delay_jitter: 500ms # random extra wait up to this, so a site sees no fixed beat (default delay/2; off: none)
#   workers: 32       # article downloads at once, across every site, best links first
#   concurrency: 4    # pages fetched at once while finding a site's links
#   block_for: 6h     # skip a site this long after bot protection blocks us
#   timeout: 20s      # per request
#   dry_streak: 12    # end a site's run after this many links in a row save nothing (-1: never)

# retry:
#   attempts: 3       # tries within a run (timeouts, 429, 5xx)
#   backoff: 2s       # first wait between them, doubled each time
#   max_attempts: 5   # runs that may retry a URL before giving up on it
#   later: 1h         # wait before the next run retries, doubled each time
#   give_up_after: 30d # how long a site may be down (timeouts, 5xx, 429) before its pages and feeds are given up on (off: never)

# defaults:
#   limit: 50         # new articles per run
#   nlp: true         # keywords, summary and entities
#   jitter: 2m        # random delay before each scheduled run
#   max_categories: 15  # section pages a crawl visits, the homepage's most prominent first; -1 for all

# News sources: the sites of the articles clients send (a search's results,
# an article added by URL), and those added by hand. Active ones are
# crawled on this schedule.
# sources:
#   schedule: "@every 5m"  # how often due sources are looked for; "off" for never
#   min_interval: 15m      # the best sources come round this often
#   max_interval: 24h      # the quietest this often
#   limit: 20              # new articles per source per crawl
#   at_once: 64            # sources crawled at the same time
#   only_homepage: false   # links from the homepage only (faster)
#   activate_after: 1      # articles a source needs before it is crawled; 0: approve by hand
#   exclude: []            # domains never made sources

# load: back off when the machine runs short (changes apply live). Under
# the memory floor, or over the load limit, fewer crawls and downloads run at
# once; under half the floor new work pauses until memory recovers.
#   min_free_memory_mb: 0     # 0: the larger of 1536 MB and a tenth of RAM; -1 off
#   max_load_per_core: 1.5    # 1-minute load average per core; -1 off
#   max_scale: 16             # with room to spare and work waiting, grow up to 16x the configured numbers

# Notifications of watch matches (watches are added with gnews watches add).
# Off by default; matches are recorded either way.
# notify:
#   enabled: false         # true: send a notification for each watch match
#   desktop: true          # default: when a desktop session is reachable
#   max_per_hour: 30

# Articles: how long saved articles are kept.
# articles:
#   ttl: 90d               # removed this long after first saved; "off" keeps them all
#   keep_starred: true     # starred articles stay past the ttl
#   keep_matched: true     # articles a watch matched stay past the ttl
#   sweep: 1h              # how often expired articles are looked for
#   check_head: true       # stop a link's download at </head> when og:type says it is not an article

# Feeds: the RSS, Atom and JSON feeds and news sitemaps crawls find (and
# those added with gnews feeds add), each checked on its own schedule:
# about twice as often as it publishes, within these bounds.
# feeds:
#   check: 1m             # how often due feeds are looked for; "off" stops feed checks
#   min_interval: 5m
#   max_interval: 6h
#   batch: 500            # due feeds checked per round
#   limit: 1000           # new articles saved per round
#   max_age: 48h          # skip items dated earlier
#   give_up_after: 8      # errors in a row before a feed is marked failed

# Pages fetched are cached on disk: served again while fresh, revalidated
# (If-None-Match / If-Modified-Since) once stale.
# http_cache:
#   enabled: true
#   min_ttl: 0s           # fresh at least this long; 0 revalidates every time
#   max_ttl: 1h           # fresh at most this long, whatever max-age says

# Topics: with a local Ollama server, saved articles are embedded and tagged
# with IPTC Media Topics, and each story with its closest topics. Off unless
# url is set; never runs while crawling.
# ollama:
#   url: http://localhost:11434
#   embed_model: nomic-embed-text
#   every: 10m            # how often new articles are tagged
#   min_score: 0.6        # similarity a narrower topic needs
#   story_topics: 5       # topics per story

# Start, when the service starts, the jobs that never ran or missed a run
# while it was down, instead of waiting a whole interval, at most
# overdue_at_once of them running at once.
run_overdue: true
overdue_at_once: 32

# Jobs crawl a news site on a cron schedule and save the articles not saved
# yet.
jobs: []
#  - name: guardian
#    site: https://www.theguardian.com
#    schedule: "*/30 * * * *"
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
