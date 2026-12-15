# Service: scheduled crawling and an HTTP API

`newspaper serve` runs as a long-lived service. It builds news sites and runs
Google News queries on cron schedules, downloads the articles it has not saved
yet, and stores them in SQLite. An HTTP API and a gRPC API serve the results
and job status, with health checks and Prometheus metrics, and optionally the
MCP endpoint.

```console
$ newspaper serve --config config.yaml
```

What it does on each run of a job:

1. Discover article URLs: the site's homepage, section pages and RSS/Atom
   feeds, or the Google News results.
2. Drop the URLs already in the database, those waiting for a retry, those it
   gave up on, and those on hosts that recently blocked it. Keep at most the
   job's `limit` of the rest.
3. Download them, a few at a time per job and per host, respecting
   `robots.txt`. Timeouts, HTTP 429 and 5xx responses are retried with
   exponential backoff.
4. Parse them, run NLP (keywords, summary, entities) unless `nlp: false`, and
   save the ones that are full articles.

Runs of the same job never overlap: if a run is still going when the next one
is due, the new one is skipped and counted in
`newspaper_job_runs_skipped_total`.

## Files

newspaper follows the XDG Base Directory specification on Linux and BSD, and
the usual locations on macOS and Windows.

| What | Where (first match wins) |
|---|---|
| Configuration | `--config FILE`; `$NEWSPAPER_CONFIG`; `$XDG_CONFIG_HOME/newspaper/config.yaml` (`~/.config/newspaper/config.yaml`); `/etc/newspaper/config.yaml`. macOS: `~/Library/Application Support/newspaper/config.yaml`; Windows: `%AppData%\newspaper\config.yaml` |
| Database | `--db PATH`; `$NEWSPAPER_DB`; `database:` in the configuration; `$STATE_DIRECTORY/news.db` under systemd (`/var/lib/newspaper`); `$XDG_DATA_HOME/newspaper/news.db` (`~/.local/share/newspaper/news.db`). macOS: `~/Library/Application Support/newspaper/news.db`; Windows: `%LocalAppData%\newspaper\news.db` |
| Download cache | `$XDG_CACHE_HOME/newspaper` (`~/.cache/newspaper`) |
| gRPC socket | `grpc_listen` or `--grpc-listen`; `$RUNTIME_DIRECTORY/grpc.sock` under systemd (`/run/newspaper`); `$XDG_RUNTIME_DIR/newspaper/grpc.sock`; `grpc.sock` in the data directory |

The `db` commands use the same default database, so `newspaper db list` reads
what the service saved without `--db`.

## Configuration

A complete example is in
[`deploy/config.example.yaml`](https://github.com/rangertaha/newspaper/blob/main/deploy/config.example.yaml).
`${VAR}` is replaced by the environment variable, so secrets can stay out of
the file. Unknown keys are errors. Check a file without starting anything:

```console
$ newspaper serve --check
/home/me/.config/newspaper/config.yaml: OK, 4 jobs
```

```yaml
listen: localhost:8080            # HTTP API; leave out for none
grpc_listen: unix:/run/newspaper/grpc.sock # local gRPC API; default socket if left out, "off" for none
api_token: ${NEWSPAPER_API_TOKEN} # required as a Bearer token when set
mcp: true                         # also serve MCP at /mcp
timezone: UTC                     # for the schedules (default: local)

politeness:
  per_host: 2       # concurrent requests to one site
  delay: 1s         # between requests to one site
  concurrency: 4    # articles downloaded at once per job
  block_for: 6h     # skip a site this long after bot protection blocks us
  timeout: 20s      # per request

retry:
  attempts: 3       # tries within a run (timeouts, 429, 5xx)
  backoff: 2s       # first wait between them, doubled each time
  max_attempts: 5   # runs that may retry a URL before giving up on it
  later: 1h         # wait before the next run retries, doubled each time

defaults:
  limit: 50         # new articles per run
  nlp: true
  jitter: 2m        # random delay before each scheduled run

jobs:
  - name: guardian
    site: https://www.theguardian.com
    schedule: "*/30 * * * *"
    limit: 100
  - name: heat-pumps
    gnews: { keyword: "heat pumps", period: 1d }
    schedule: "0 * * * *"
```

### Jobs

| Key | Meaning |
|---|---|
| `name` | unique; letters, digits, `.`, `_`, `-` |
| `schedule` | cron expression (minute hour day month weekday) or `@hourly`, `@daily`, `@every 30m`, … |
| `site` | a news site's home or section URL to build |
| `only_homepage` | take links from the homepage only |
| `only_in_path` | keep only articles under the site URL's path, e.g. one section |
| `gnews` | a Google News query: `keyword`, `topic`, `location`, `site`, `country`, `language`, `period`, `max_results`, `exclude_websites` (as the `gnews` command) |
| `language` | ISO-639-1 code; default detected per article |
| `limit`, `nlp`, `jitter` | override the defaults |

Each job has exactly one of `site` and `gnews`.

### Failures and retries

Every URL that fails is recorded with its cause and the time of its next
attempt (see `GET /api/v1/failures`):

| Cause | Retried |
|---|---|
| `timeout`, `network`, `http_429`, `http_5xx` | within the run, then on later runs with backoff |
| other `http_4xx` | on later runs with backoff |
| `http_404`, `http_410`, `http_451`, `robots`, `binary`, `not_article` | never |
| `blocked` (Cloudflare, PerimeterX, …) | the whole host is skipped for `block_for` |

After `max_attempts` runs a URL is given up on.

## Command line

| Option | Meaning |
|---|---|
| `--config FILE`, `-c` | configuration file |
| `--db PATH` | database, overriding the configuration |
| `--listen ADDR` | HTTP API address, overriding the configuration |
| `--grpc-listen ADDR` | gRPC address (`unix:PATH` or a loopback address), overriding the configuration |
| `--check` | check the configuration and exit |
| `--once` | run every job once and exit, without the scheduler or API (for cron or CI) |
| `--log-format text\|json` | log format on stderr (default `text`) |
| `--log-level LEVEL` | `debug`, `info`, `warn` or `error` |
| network options | `--proxy`, `-ua`, `--cookies`, `-H`, … as for the other commands |

The service stops on `SIGINT` or `SIGTERM`: it stops scheduling, lets each
running job finish the article it is on (up to 30 seconds), and leaves the
rest for the next run. Every article is saved in its own transaction, so the
database is always consistent.

## HTTP API

Responses are JSON. Errors use the [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457)
problem format (`application/problem+json`). When `api_token` is set, every
`/api/v1` and `/mcp` request needs `Authorization: Bearer <token>`.

| Method and path | Returns |
|---|---|
| `GET /healthz` | `200` while the process is up (liveness) |
| `GET /readyz` | `200` when the database answers (readiness) |
| `GET /metrics` | Prometheus metrics |
| `GET /api/v1/articles` | saved articles without their text: `total`, `limit`, `offset`, `articles`. Filters: `site`, `language`, `since`, `until` (`YYYY-MM-DD`), `search`, `unread`, `starred` (`true`), `order` (`published`, `saved`, `title`), `limit` (1–500, default 50), `offset` |
| `POST /api/v1/articles` | download and save one article: `{"url": "…", "nlp": true}`. `201` with the article, `422` for a bad URL, `502` when the site fails |
| `GET /api/v1/articles/{id}` | one article in full |
| `PATCH /api/v1/articles/{id}` | set `read` and `starred`: `{"read": true}` |
| `DELETE /api/v1/articles/{id}` | delete it: `204` |
| `GET /api/v1/sites` | each site's number of articles, unread articles and newest article |
| `GET /api/v1/sources` | the sites crawled |
| `POST /api/v1/collect` | collect once, outside the schedule: `{"site": "https://…"}` or `{"gnews": {"keyword": "…"}}`, with `limit`, `nlp`, `language`, `only_homepage`, `only_in_path`. `202` with the run; follow `Location` |
| `GET /api/v1/runs/{id}` | one run: counts, and `finished_at` once it is done |
| `GET /api/v1/jobs` | each job's schedule, whether it is running, its next run and its last run's counts |
| `GET /api/v1/jobs/{name}/runs` | a job's recent runs (`limit`, default 20) |
| `POST /api/v1/jobs/{name}/run` | start a job now: `202`, or `409` if it is running |
| `GET /api/v1/failures` | failed URLs, their cause and next attempt (`limit`, default 100) |
| `/mcp` | the [MCP server](mcp.md), over streamable HTTP (with `mcp: true`) |

```console
$ curl -s -H "Authorization: Bearer $NEWSPAPER_API_TOKEN" \
    'localhost:8080/api/v1/articles?site=theguardian.com&search=climate&limit=5'
$ curl -s -X POST -H "Authorization: Bearer $NEWSPAPER_API_TOKEN" localhost:8080/api/v1/jobs/guardian/run
```

Request bodies are JSON (`Content-Type: application/json`); unknown fields are
rejected.

Keep the API on `localhost`, or behind a reverse proxy with TLS, unless
`api_token` is set.

### Metrics

| Metric | Type | Labels |
|---|---|---|
| `newspaper_articles_saved_total` | counter | `job` |
| `newspaper_article_failures_total` | counter | `job`, `cause` |
| `newspaper_download_retries_total` | counter | `job` |
| `newspaper_job_runs_total` | counter | `job`, `status` (`success`, `error`) |
| `newspaper_job_runs_skipped_total` | counter | `job` (previous run still going) |
| `newspaper_job_run_duration_seconds` | histogram | `job` |
| `newspaper_job_running` | gauge | `job` |
| `newspaper_job_last_success_timestamp_seconds` | gauge | `job` |

plus the standard `go_*` and `process_*` metrics. A job that has stopped
succeeding shows up as
`time() - newspaper_job_last_success_timestamp_seconds > 3 * <interval>`.

## gRPC API

The service also serves `newspaper.v1.NewspaperService` over gRPC, for
clients on the same machine: [`newspaper tui`](tui.md) and programs using the
[Go client](#go-client). It has the same articles, sites, jobs, runs and
failures as the HTTP API, plus `WatchRun`, which streams a run's counts as
they change until it finishes. The definition is
[`proto/newspaper/v1/newspaper.proto`](https://github.com/rangertaha/newspaper/blob/main/proto/newspaper/v1/newspaper.proto).

It has no authentication, so it is local only:

- `grpc_listen` (or `--grpc-listen`) must be a Unix socket, `unix:PATH`, or a
  loopback address such as `localhost:9090`; anything else is a configuration
  error.
- A Unix socket is created with mode `600`, so only the user the service runs
  as (and root) can connect.
- Calls from a non-loopback address are refused with `PERMISSION_DENIED`,
  whatever the listener.

By default it listens on a Unix socket, which is where clients look for it:

| Running as | Socket |
|---|---|
| systemd unit (`RuntimeDirectory=`) | `/run/newspaper/grpc.sock` |
| your user | `$XDG_RUNTIME_DIR/newspaper/grpc.sock` (`/run/user/1000/newspaper/grpc.sock`), else `grpc.sock` in the data directory |

`grpc_listen: off` turns it off. `$NEWSPAPER_SERVER` tells clients a different
address.

| RPC | Does |
|---|---|
| `ListArticles` | saved articles with the same filters as the HTTP list; `page_size` (1–500) and `page_token` for paging, `view: ARTICLE_VIEW_FULL` for the text |
| `GetArticle`, `UpdateArticle`, `DeleteArticle` | one article; set `read` and `starred` |
| `FetchArticle` | download and save one URL |
| `ListSites` | articles and unread articles per site |
| `ListJobs`, `RunJob`, `ListRuns` | the configured jobs, start one now, its recent runs |
| `Collect`, `GetRun`, `WatchRun` | collect a site or a Google News search once, and follow the run |
| `ListFailures` | failed URLs and their next attempt |

The standard health service (`grpc.health.v1.Health`) and server reflection
are served too, so [grpcurl](https://github.com/fullstorydev/grpcurl) and
`buf curl` work without the `.proto` file:

```console
$ S=$XDG_RUNTIME_DIR/newspaper/grpc.sock
$ grpcurl -plaintext -unix "$S" list newspaper.v1.NewspaperService
$ grpcurl -plaintext -unix -d '{"search": "heat pumps", "page_size": 5}' \
    "$S" newspaper.v1.NewspaperService/ListArticles
```

Errors use the standard codes: `INVALID_ARGUMENT`, `NOT_FOUND`,
`FAILED_PRECONDITION` (the job is already running), `UNAVAILABLE` (a site
failed, or the service is shutting down), `PERMISSION_DENIED` (not a local
client). On shutdown the server reports `NOT_SERVING`, finishes the calls in
flight, then stops and removes its socket.

### Go client

The package
[`github.com/rangertaha/newspaper/client`](https://pkg.go.dev/github.com/rangertaha/newspaper/client)
wraps the API in plain Go types, with paging and run watching built in:

```go
c, err := client.Dial("") // $NEWSPAPER_SERVER, else the default socket
if err != nil {
	return err
}
defer c.Close()

// Every matching article, a page at a time.
for a, err := range c.Articles(ctx, client.ListOptions{Search: "heat pumps", UnreadOnly: true}) {
	if err != nil {
		return err
	}
	fmt.Println(a.Published.Format(time.DateOnly), a.Title)
}

// Collect a site and wait for it.
run, err := c.Collect(ctx, client.CollectRequest{Site: "https://www.bbc.com/news", Limit: 20})
if err != nil {
	return err
}
run, err = c.Wait(ctx, run.ID)
fmt.Printf("saved %d of %d new\n", run.Saved, run.New)
```

Errors from the server match `client.ErrNotFound`, `ErrInvalidArgument`,
`ErrConflict` and `ErrUnavailable` with `errors.Is`. `c.RPC()` is the
generated stub, from `github.com/rangertaha/newspaper/api/newspaper/v1`, for
anything else. Clients in other languages can generate their own from the
`.proto` file.

## Docker

The image `rangertaha/newspaper` is built for `linux/amd64` and `linux/arm64`
on every release. It is distroless, runs as an unprivileged user, and keeps the
database in the volume `/var/lib/newspaper`.

```console
$ docker run -d --name newspaper \
    -p 127.0.0.1:8080:8080 \
    -e NEWSPAPER_API_TOKEN=change-me \
    -v $PWD/config.yaml:/etc/newspaper/config.yaml:ro \
    -v newspaper-data:/var/lib/newspaper \
    rangertaha/newspaper
```

The container serves HTTP on `0.0.0.0:8080` and logs JSON. Use `/healthz` and
`/readyz` for liveness and readiness probes. The gRPC socket is
`/var/lib/newspaper/grpc.sock`, in the volume, so the reader can run from the
same image:

```console
$ docker run --rm -it -v newspaper-data:/var/lib/newspaper rangertaha/newspaper \
    tui --server unix:/var/lib/newspaper/grpc.sock
``` Read the database from the host
with the same image:

```console
$ docker run --rm -v newspaper-data:/var/lib/newspaper rangertaha/newspaper db stats
```

## systemd

[`deploy/systemd/newspaper.service`](https://github.com/rangertaha/newspaper/blob/main/deploy/systemd/newspaper.service)
runs the service as a dynamic user with a hardened sandbox. systemd creates
`/var/lib/newspaper` (database) and `/var/cache/newspaper` (cache).

```console
$ sudo install -Dm644 deploy/systemd/newspaper.service /etc/systemd/system/newspaper.service
$ sudo install -Dm640 deploy/config.example.yaml /etc/newspaper/config.yaml
$ echo "NEWSPAPER_API_TOKEN=$(openssl rand -hex 32)" | sudo install -Dm600 /dev/stdin /etc/newspaper/env
$ sudo systemctl daemon-reload
$ sudo systemctl enable --now newspaper
$ journalctl -u newspaper -f
```
