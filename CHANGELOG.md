# Changelog

## [1.0.0] - Unreleased

### Added
- `newspaper serve`: crawls sites and Google News queries on cron schedules and saves new articles, with per-site rate limits, retries with backoff, failure tracking and bot-protection backoff; HTTP API (`/api/v1`), health checks and Prometheus metrics; optional MCP over HTTP at `/mcp`
- `newspaper tui`: a terminal reader for saved articles, through a running service over gRPC, or on a database directly (`--db`): a table of articles with infinite scroll and a reading pane that slides in from the right, with keywords, summary and entities; search and filters, summary mode, star and read/unread, delete, add by URL, refresh a site, Google News search, open in the browser, copy the link
- Articles have `read` and `starred` flags (kept when an article is saved again); the API can set them, delete articles, fetch one URL (`POST /api/v1/articles`), list sites with unread counts (`/api/v1/sites`) and run one-off collections (`POST /api/v1/collect`, `GET /api/v1/runs/{id}`)
- Local gRPC API for `newspaper serve`: `newspaper.v1.NewspaperService` with articles, sites, jobs, runs, one-off collections, failures and a `WatchRun` stream, the standard health service and server reflection. No authentication: it listens on a Unix socket (mode 600; `/run/newspaper/grpc.sock` under systemd, `$XDG_RUNTIME_DIR/newspaper/grpc.sock` otherwise) or a loopback address, and refuses other clients. Definition in `proto/`, generated Go package in `api/newspaper/v1`
- Go client for the gRPC API, `github.com/rangertaha/newspaper/client`: plain Go types, an iterator over every page of articles, `Watch` and `Wait` for runs, and errors that match `ErrNotFound`, `ErrInvalidArgument`, `ErrConflict` and `ErrUnavailable`
- Container image `rangertaha/newspaper` for linux/amd64 and linux/arm64, published on releases; a hardened systemd unit and an example configuration in `deploy/`
- `HostThrottle` (`Config.Throttle`) limits concurrent requests and spaces them out per host
- Standard file locations: the configuration is found in `$XDG_CONFIG_HOME/newspaper` or `/etc/newspaper`, and the `db` commands default to `news.db` in `$XDG_DATA_HOME/newspaper`
- MCP resources (`newspaper://article/{url}`, `newspaper://saved/{url}`, `newspaper://saved`, `newspaper://languages`) and prompts (`summarize_article`, `news_briefing`, `compare_coverage`, `site_digest`, `research_saved`)
- MCP tool input schemas with enums, formats and limits; bad arguments are rejected before the tool runs
- Weekly comparison run with newspaper4k and a benchmark history page in the docs
- 14 more labelled comparison fixtures: Arc, Hearst and Next.js layouts, a paywalled teaser, a live blog, a ranked list, and Italian, Portuguese, Dutch, Polish, Russian, Japanese, Turkish and Swedish articles

### Fixed
- The CLI now stops cleanly on SIGTERM as well as Ctrl-C
- Article text dropped live blog posts and list entries that each carry a link
- Words on either side of a `<br>` were joined together
- Subtitles (dek, standfirst) were included in the article text
- Headings of list entries next to the article body were dropped
- Newsletter sign-up boxes and affiliate disclaimers were included in the article text

## [0.1.0] - 2026-12-15

### Added
- CLI with the same options and JSON output as newspaper4k, plus `jsonl` and `pretty` output
- `build`, `gnews`, `fulltext`, `topics`, `languages`, `popular`, `hot` and `cache` commands
- MCP server (`newspaper mcp`, stdio or HTTP)
- SQLite storage with GORM (`--db`, `newspaper db ...`)
- Google News search, topics and locations, with URL decoding
- 71 more languages (79 in all), CJK segmentation and language detection
- JSON-LD metadata, `<meta charset>` decoding, read-more links, meta refresh, proxies and cookies
- Side-by-side comparison with newspaper4k (`make compare`)
- Sphinx docs on GitHub Pages, `.deb` and `.rpm` packages

### Changed
- Go 1.27
- Default User-Agent is `newspaper/<version>`

### Fixed
- Article bodies split across sibling blocks were cut short
- Authors picked up site names, URL slugs and related-story bylines
- Sentence splitting on abbreviations (p.m., U.S., Jan.)

[1.0.0]: https://github.com/rangertaha/newspaper/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/rangertaha/newspaper/releases/tag/v0.1.0
