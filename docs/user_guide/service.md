# Service: scheduled crawling and an API

`gnews server` runs as a long-lived service that crawls news sites: the
sites in its jobs, each on its own cron schedule, and its news sources, the
sites added with `gnews sources add` and those of the articles clients send
it. It downloads the articles it has not saved yet and stores them in
SQLite. One API serves the articles and job status in
two ways: gRPC on a Unix socket for clients on the same machine, and HTTP
with JSON for clients anywhere. Health checks, Prometheus metrics and
optionally MCP come with it.

```console
$ gnews server
```

The first run writes a default configuration with no jobs (see
[Files](#files)) and serves clients straight away; add jobs to the file and
restart, or just send it articles (see [News sources](#news-sources)).

What it does on each run of a job:

1. Discover article URLs: the site's homepage, section pages and RSS/Atom
   feeds.
2. Drop the URLs already in the database, those waiting for a retry, those it
   gave up on, and those on hosts that recently blocked it. Keep at most the
   job's `limit` of the rest.
3. Download them, a few at a time per job and per host (robots.txt rules
   only with `politeness: {obey_robots: true}`). Timeouts, HTTP 429 and 5xx responses are retried with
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
| Service configuration | `--config FILE`; `$GNEWS_CONFIG`; `$CONFIGURATION_DIRECTORY/service.yaml` under systemd; `$XDG_CONFIG_HOME/gnews/service.yaml` (`~/.config/gnews/service.yaml`); `/etc/gnews/service.yaml`. macOS: `~/Library/Application Support/newspaper/service.yaml`; Windows: `%AppData%\newspaper\service.yaml`. Created with the defaults when none exists: under systemd or for root in `/etc/gnews`, else in your config directory |
| Client configuration | `client.yaml` in your config directory (`~/.config/gnews/client.yaml`), or `$GNEWS_CLIENT_CONFIG`: the servers [`gnews tui`](tui.md) and [`gnews mcp`](mcp.md) read from. Created on first use |
| Database | `--db PATH`; `$GNEWS_DB`; `database:` in the configuration; `$STATE_DIRECTORY/news.db` under systemd (`/var/lib/gnews`); `$XDG_DATA_HOME/gnews/news.db` (`~/.local/share/gnews/news.db`). macOS: `~/Library/Application Support/newspaper/news.db`; Windows: `%LocalAppData%\newspaper\news.db` |
| Article texts | `articles` beside the default database (`~/.local/share/gnews/articles`, `/var/lib/gnews/articles` under systemd); `<name>-articles` beside any other |
| Download cache | `$CACHE_DIRECTORY` under systemd (`/var/cache/gnews`); `$XDG_CACHE_HOME/gnews` (`~/.cache/gnews`) |
| Local socket | `socket:` or `--socket`; `$RUNTIME_DIRECTORY/gnews.sock` under systemd (`/run/gnews/gnews.sock`); `$XDG_RUNTIME_DIR/gnews/gnews.sock`; `gnews.sock` in the data directory |

The `db` commands use the same default database, so `gnews db list` reads
what the service saved without `--db`.

## Configuration

A complete example is in
[`deploy/config.example.yaml`](https://github.com/rangertaha/gnews/blob/main/deploy/config.example.yaml).
`${VAR}` is replaced by the environment variable. Unknown keys are errors.
Check a file without starting anything:

```console
$ gnews server --check
/home/me/.config/gnews/service.yaml: OK, 4 jobs
```

```yaml
socket: /run/gnews/gnews.sock # local clients, gRPC (default: see Files; "off" for none)
listen: localhost:8080            # public API, HTTP with JSON (default; "off" for none)
mcp: true                         # also serve MCP at /mcp
timezone: UTC                     # for the schedules (default: local)

politeness:
  per_host: 2       # concurrent requests to one site
  delay: 1s         # between requests to one site
  delay_jitter: 500ms # random extra wait up to this on each delay (default delay/2; off: none)
  workers: 32       # article downloads at once, across every site, best links first
  concurrency: 4    # pages fetched at once while finding a site's links
  block_for: 6h     # skip a site this long after bot protection blocks us
  dry_streak: 12    # end a site's run after this many links in a row save nothing (-1: never)
  timeout: 20s      # per request

retry:
  attempts: 3       # tries within a run (timeouts, 429, 5xx)
  backoff: 2s       # first wait between them, doubled each time
  max_attempts: 5   # runs that may retry a URL before giving up on it
  later: 1h         # wait before the next run retries, doubled each time
  give_up_after: 30d # how long a site may be down before its pages and feeds are given up on (off: never)

defaults:
  limit: 50         # new articles per run
  nlp: true
  jitter: 2m        # random delay before each scheduled run

jobs:
  - name: guardian
    site: https://www.theguardian.com
    schedule: "*/30 * * * *"
    limit: 100

sources:
  schedule: "@every 5m"  # how often due sources are looked for; "off" for never
  min_interval: 15m      # the best sources are crawled this often
  max_interval: 24h      # the quietest this often
  limit: 20              # new articles per source per crawl
  activate_after: 1      # articles a new source needs before it is crawled
  exclude: [example.com] # domains never made sources
```

### Changing settings while the server runs

The configuration file holds the defaults. A client changes settings on the
running server with `gnews config` (or the `UpdateConfig` API call, or the
MCP tool `update_config`). The server keeps each change in its database and
applies it on top of the file, now and at every start. The file itself is
never rewritten, so its comments stay, and resetting a setting brings back
the file's value.

```console
$ gnews config set politeness.delay=2s articles.ttl=30d notify.enabled=false
$ gnews config set 'jobs.0.schedule=@every 10m' sources.max_interval=12h
$ gnews config --overrides       # only what clients changed
$ gnews config                   # the file with the changes, in force
$ gnews config reset politeness.delay
```

A setting is a dotted path into the file (`jobs.0` is the first job), and
its value is YAML: `2s`, `false`, `[a, b]`, `{ttl: 30d}`. The new
configuration is checked as a whole before anything changes, so a typo or an
unknown key is refused and the server keeps running as it was. Most settings
take effect at once:

- politeness delay, jitter and `per_host`;
- jobs, added, rescheduled or removed (a running job finishes its run);
- the sources schedule and intervals;
- feeds, articles, watches and notifications;
- the tracing sample.

The settings read only when the server starts (`socket`, `listen`, `mcp`, `pprof`,
`timezone`, `http_cache`, `training`, `ollama`, `run_overdue`, and the politeness
`workers`, `concurrency`, `timeout`, `obey_robots` and `user_agent`) are
kept and listed as taking effect at the next start. `database` can only be
changed in the file, because the changes are kept in the database.

### Jobs

| Key | Meaning |
|---|---|
| `name` | unique; letters, digits, `.`, `_`, `-` |
| `schedule` | cron expression (minute hour day month weekday) or `@hourly`, `@daily`, `@every 30m`, … |
| `site` | a news site's home or section URL to build |
| `only_homepage` | take links from the homepage only |
| `only_in_path` | keep only articles under the site URL's path, e.g. one section |
| `language` | ISO-639-1 code; default detected per article |
| `limit`, `nlp`, `jitter` | override the defaults |
| `idle_backoff` | while a site's runs find no new links, skip scheduled runs: 1 after the first idle run, then 3, 7, … up to this many times the interval (default 8; `1` runs on every tick). A run that finds something resets it, and `newspaper_idle_runs_skipped_total` counts the skips |

`sources` and `client` are reserved names: the crawl of the news sources, and
the runs saving articles clients send.

### News sources

Articles a client sends (`AddArticles`, or `FetchArticle` for one URL) are
saved in the background, and each one's site is recorded as a news source,
with how many distinct articles came from it and the searches that found
them. A source becomes **active** once `activate_after` of its articles have
been sent (1 by default: at once; 0 to approve each by hand) and is then
crawled on the `sources` schedule like a job, homepage first, `limit` new
articles at a time, `at_once` sources (default 64) at the same time. Until
then it is a **candidate**.

Each active source without a `schedule` of its own has its own next crawl
time, kept in the database (`next_crawl`), so the sources form one queue by
due time that survives restarts. Every `schedule` tick crawls the due
sources, best score first, `at_once` at a time, until none is due. After a
crawl the next one is set by its score: `max_interval / (1 + 4 × score)`,
between `min_interval` and `max_interval`. A site that brings matches and
new articles comes round every 15 minutes, a quiet one once a day, and with
thousands of sources the low-ranked ones still get their turn.

| Status | Crawled | How it gets there |
|---|---|---|
| `candidate` | no | first article from it sent, below `activate_after` |
| `active` | yes | enough articles sent, approved, or added by hand |
| `paused` | no | paused by hand |
| `rejected` | no, and never made active again by articles sent | rejected by hand |

A source can also have its own cron schedule, given when it is added or
later: it then has its own job, `source:DOMAIN`, listed with the others, and
leaves the shared `sources` schedule. Pausing, rejecting or removing the
source removes its job.

The sites in `jobs` are listed as sources too (origin `job`), and are not
recorded again. Manage the sources with `gnews sources`, the MCP tools
`list_sources`, `add_source`, `set_source_status` and `remove_source`, or the
RPCs below. A site that is not valid is rejected (`gnews sources reject
DOMAIN --reason TEXT [--purge]`, the `RejectSource` RPC): kept, never crawled,
and never added again until approved.

```console
$ gnews sources add reuters.com                   # crawl it from now on
$ gnews sources
SOURCE                       STATUS    ORIGIN  SENT  SAVED  CRAWLED    NAME
theguardian.com              active    job        0    212  2026-12-15 
heatpumpmonthly.example      active    client     4      9  2026-12-15 Heat Pump Monthly
$ gnews sources pause heatpumpmonthly.example
$ gnews sources add https://www.bbc.co.uk/news
$ gnews sources add reuters.com --schedule "@every 30m"   # its own schedule
$ gnews sources schedule bbc.co.uk @hourly
$ gnews sources schedule bbc.co.uk ""                     # back to the shared one
```

### How long articles are kept

Saved articles are removed `ttl` after they were first saved, 90 days by
default, with their story links, topics, vectors and entity mentions; a
story left with no articles goes too. Starred articles and those a watch
matched stay unless `keep_starred` or `keep_matched` is false. Expired
articles are looked for every `sweep` (1 hour), and
`newspaper_articles_expired_total` counts them.

```yaml
articles:
  ttl: 90d            # "off" keeps every article
  keep_starred: true
  keep_matched: true
  sweep: 1h
  check_head: true    # stop downloading a link once its <head> says it is not an article
```

With `check_head` (on by default), a link is downloaded only as far as the
end of the page's `<head>` when its `og:type` says the page is not an
article: `website`, `profile`, `music.radio_station` and the like. The rest
of the page is never fetched, and the link counts as `not_article`. Pages
whose head says nothing, and video stories (`video.other`), are downloaded
whole. Measured on a snapshot of 22 news sites, this stopped about a third
of the non-article pages (0.6 GB of 2.6 GB) and dropped 5 of 2,241 news
articles (0.2%). The check saves bandwidth, not requests: the request is
made either way. `newspaper_fetch_bytes` shows the effect.

### Feeds

Every crawl saves the feeds it finds: those the pages declare
(`<link rel="alternate">`), feed links in the pages (a footer's "RSS"
link, a section's own feed), the usual paths (`/feed`, `/rss`, ...) for a
site with none saved yet, and the news sitemaps robots.txt lists. RSS,
Atom, JSON Feed and news sitemaps are all feeds here. Each is checked on
its own schedule for new items, which are saved as articles (run
`feeds`); a site with saved feeds is crawled from them, without guessing
paths again.

A feed's schedule adapts to it: it is checked about twice as often as it
publishes (half the median gap between its items' dates), more often
after new items and less often after none, within `min_interval` and
`max_interval`. Checks are conditional (ETag, Last-Modified), so a feed
that hasn't changed costs a 304. Give a feed its own cron schedule to
override that. A feed that fails `give_up_after` times in a row is marked
`failed` and no longer checked.

```yaml
feeds:
  check: 1m             # how often due feeds are looked for; "off" stops feed checks
  min_interval: 5m      # bounds of the adaptive schedule
  max_interval: 6h
  batch: 500            # due feeds checked per round
  limit: 1000           # new articles saved per round
  max_age: 48h          # skip items dated earlier
  give_up_after: 8      # errors in a row before a feed is marked failed
```

```console
$ gnews feeds                                     # list, on the default server
  ID KIND    STATUS  ORIGIN CHECKS  ITEMS  SCHEDULE       NEXT        URL
   3 rss     active  crawl      41    212  every 15m      12-16 03:10 https://www.bbc.com/news/rss.xml
   7 sitemap active  crawl      12     88  every 30m      12-16 03:25 https://www.lemonde.fr/sitemap_news.xml
$ gnews feeds add https://example.com/feed.xml --schedule "@every 10m"
$ gnews feeds schedule 3 ""                       # back to the adaptive schedule
$ gnews feeds pause 7
$ gnews feeds check                               # check the due ones now
```

To check feeds the crawl would not find, list them in the config; they are
added at start, and a feed already known keeps its state:

```yaml
feeds:
  urls:
    - https://example.com/rss
```

### Watches

A watch is what you want followed: keywords, a regular expression, IPTC
Media Topics and named entities. Add them from a client, where they are kept
in the server's database and take effect at once:

```console
$ gnews watches add energy --topic "renewable energy" --keyword "heat pump" --entity ORG:Ørsted
$ gnews watches update energy --keyword "heat pump" --keyword "heat pumps"
$ gnews watches                # list, with matches; FROM is client or config
$ gnews watches remove energy  # its matches stay
```

The same is `AddWatch`, `UpdateWatch` and `DeleteWatch` in the API and
`add_watch`, `update_watch` and `remove_watch` in `gnews mcp`. A topic is
given by English label or code (`20000763`, `medtop:20000763`) and matches
the labels of its narrower topics too (election: presidential election,
local election, …). An entity is `Name` or `TYPE:Name` (PERSON, ORG,
LOCATION, EVENT, MISC); an article matches when its named entities include it, of
that type, or its text names it.

Watches can also be set in `service.yaml` (below); those are listed with
the others but changed only in the file. Every article saved is checked; a
match is recorded once per article, notified, and steers crawling:

- links whose words match a watch are fetched first, so a run's `limit`
  keeps them;
- sources with matching articles score higher, so they are crawled first
  and more often, with up to twice the `sources.limit`;
- a candidate source with a match becomes active (unless `activate_after`
  is 0).

```yaml
watches:
  - name: heat-pumps
    keywords: [heat pump, heat pumps]   # whole words or phrases, any case
  - name: elections
    topics: [election]                  # IPTC Media Topics, narrower ones included
    entities: ["ORG:Electoral Commission"]
  - name: strikes
    regex: '(?i)\b(rail|port) strikes?\b'
    in: [title, summary]                # default: title, summary, keywords, text
    sites: [reuters.com, apnews.com]    # default: every site
    notify: false                       # record, but do not notify

notify:
  enabled: true        # default false: matches are recorded, nothing is sent
  desktop: true        # default: when a desktop session is reachable
  command: [sh, -c, 'curl -s -d "$GNEWS_BODY" ntfy.sh/my-news']
  max_per_hour: 30     # past it, matches are recorded but not notified
```

Notifications are off until `notify.enabled` is true. Then they are sent
after each run, one per watch ("heat-pumps, 3 new
articles" and the first headlines). The command runs without a shell (use
`sh -c` for one) with `GNEWS_WATCH`, `GNEWS_TITLE`, `GNEWS_BODY`,
`GNEWS_URL` and `GNEWS_COUNT` set. Desktop notifications need the
service to run in your desktop session (a `systemctl --user` unit or a
terminal); a system service has no desktop to show them on, so use `command`
there. `gnews watches` lists the watches and their matches, and
`ListArticles` with `watch` a watch's articles.

### Topics

With a local [Ollama](https://ollama.com) server, the service tags saved
articles with [IPTC Media Topics](https://iptc.org/standards/media-topics/),
the subject taxonomy news agencies use (17 top-level topics such as politics,
economy, sport and health, and about a thousand narrower ones):

```yaml
ollama:
  url: http://localhost:11434
  embed_model: nomic-embed-text   # default
  every: 10m                      # default
  min_score: 0.6                  # default
  story_topics: 5                 # topics per story (default)
```

Every `every`, articles saved in the last week are embedded (title,
description and the start of the text) and stored in `article_vectors`. Each
is tagged with its closest top-level topic, and with its closest narrower
topic when that scores at least `min_score`; tags go in `article_topics`. The
taxonomy is built in and is embedded once, on the first pass. Each story is
tagged with the `story_topics` topics (at any level) closest to the average
of its sources' embeddings, ranked, in `story_topics`. None of this
runs while crawling: it is background work, off unless `url` is set.

The taxonomy is © IPTC, used under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

### Which sites are crawled first

Every news source in the database is ranked after each of its crawls. Its
row keeps running averages of what its crawls brought (each new crawl
counts 30%, so a site that changes is re-ranked within a few crawls):
saved articles, watch matches, and the share of crawls that worked. Its
score is

    reliability × (matches per crawl + 0.25 × saved per crawl) + 0.1 × ln(1 + articles clients sent)

Before a site is first crawled, the server looks at its homepage once (a
probe). One request tells a live site from a dead one, where a crawl takes
about twenty, and sites are different hosts, so probes go out side by side,
as many at once as the load governor allows downloads: a list of thousands
of sites is sorted out in minutes. A site that answers is scored from what
its homepage promises, on the same scale: 0.25 × the articles a crawl is
expected to save, the link model's chance summed over the homepage's
article links and capped at `limit`. Its declared feeds are saved, and it is
due at once. One that does not answer keeps the error, scores 0 and is
tried again in a quarter of `max_interval` (within `min_interval` when it
only timed out or was overloaded). A site neither probed nor crawled scores
0.5, about a site saving two articles a crawl, so new sites get their
turn. The sources job crawls the due sources highest
score first, `at_once` at a time, the score sets how soon each comes round
again (see [News sources](#news-sources)), and `gnews sources list` shows the score first
(`ListSources` returns `score`, `crawls`, `saved_per_crawl`,
`matched_per_crawl` and `reliability`).

### Which links are fetched first

A crawl finds a site's links on its homepage, sections and feeds, then
fetches at most `limit` new ones. The service learns which links are worth
it: a link model (logistic regression over the link's site, section, path
words, depth and age) is trained from every fetch. A hit is a saved article
that matched a [watch](#watches) (any saved article if there are no watches)
and is no older than `max_age`; a page that is not an article, or not
wanted, is a miss. Links are ranked by the model's chance of a hit, plus 1
for links whose words match a watch, plus a freshness bonus so breaking
news goes first: 0.7 for a link listed just now, fading by half every three
hours to 0.1, and nothing after two days. A fifth of the limit goes to the site's freshest other links, so
the model keeps learning from links it would rank low.

The model is kept in the database and improves with every run; each run
logs what it learned (`link model learned`: examples, hits, predicted hits,
log loss), and `newspaper_link_model_examples` and
`newspaper_link_outcomes_total{outcome}` track it.

Sources list their links freshest first: dated (by their feed item, else
their URL, such as `/2026/12/15/`) in the last two days, newest first; then
undated links, homepage first; then older dated links.

Every crawl running at the same time (jobs, sources, `at_once` of them)
hands its ranked links to one queue, the **frontier**, and `workers`
downloaders (default 32) share it. Each takes the highest-ranked link from
any site that can take a request now: fewer than `per_host` of its
downloads running, and `delay` since its last request. So a link matching a
watch on one site goes ahead of an ordinary link on another, and a site
with a long queue never holds a worker while other sites wait.

```yaml
politeness:
  per_host: 2      # at most 2 requests to one site at a time
  delay: 1s        # and at least 1 s between their starts
  workers: 32      # downloads at once in all
sources:
  at_once: 64      # sources crawled at the same time
```

A crawl visits at most `max_categories` section pages (default 15, `-1`
for all), in the order the homepage links them, its most prominent first,
so that the requests go to articles rather than to every section a site
has.

Links dated more than `max_age` ago (default `7d`) are skipped; set
`max_age: off` in `defaults` or on a job to keep them. Articles sent by
clients are always saved.

### Training data

The service improves its models from what it crawls:

- The link model learns from every fetch (see above).
- The body model, which finds an article's text, learns from labelled pages.
  The service keeps a sample of the pages it fetches for labelling:

```yaml
training:
  sample: 0.02     # share of fetched pages kept (0 keeps none)
  keep: 200        # most unlabelled pages kept at once
  auto: 1000       # most pages labelled from their JSON-LD articleBody (-1: none)
  retrain_every: 20 # retrain after a run once this many new labels came in (-1: schedule only)
  retrain: "@daily" # also retrain on this schedule when there are new labels ("off": never)
```

Many news pages carry their full text in JSON-LD `articleBody`. When it
is at least 150 words long and at least 80% of it is found in the page's
blocks, those blocks are kept as a labelled page, with no one labelling
it (`labeled_by: jsonld`). The service thus trains continuously on the
sites it crawls; people and agents label the pages that have no such
text.

A labeller (Claude through MCP, or a script through the API) reads a kept
page as blocks of text with the model's score for each
(`GetTrainingPage`), and answers with the blocks that are the article's own
text, or that the page has no article (`LabelTrainingPage`).
`GetTrainingStatus` reports the labels and the models.

Retraining (on the `retrain` schedule, or now with `TrainBodyModel`) needs
at least 10 labelled pages. It fine-tunes the shipped body model on the
pages of four sites in five and holds the fifth site's pages out, so a
site's layout is never both learned and tested: the new model is used, and
kept across restarts, only if its text F1 on the held-out pages is at least
the shipped model's and the current one's. `newspaper_body_model_f1`
tracks it.

### Starting up

When the service starts, jobs that never ran, or whose last run is older than
their schedule (it was down when one was due), start right away, 200 ms
apart, instead of waiting a whole interval. At most `overdue_at_once` (default
32) run at once; the rest start as those finish, so a server with thousands
of sources doesn't open them all together. Set `run_overdue: false` to wait
for the schedule.

### Failures and retries

Every URL that fails is recorded with its cause and the time of its next
attempt (see `ListFailures` in the [API](#api)):

| Cause | Retried |
|---|---|
| `timeout`, `network`, `http_429`, `http_5xx` | within the run, then on later runs with backoff |
| other `http_4xx` | on later runs with backoff |
| `http_404`, `http_410`, `http_451`, `robots`, `binary`, `not_article` | never |
| `blocked` (Cloudflare, PerimeterX, …) | the whole host is skipped for `block_for` |

After `max_attempts` runs a URL is given up on, except when its site is
down (`timeout`, `network`, `http_429`, `http_5xx`): then it is retried at
least daily until `give_up_after` (30 days) has passed since it first
failed. Feeds follow the same rule: a feed whose site is down backs off to
one check a day and is kept for `give_up_after`, while one that answers
with another error is given up after `feeds.give_up_after` errors in a row.

### Sites that are down

Sites go down for minutes at a time (a deploy, an overloaded server) and
sometimes for days. The service rides it out:

- Three failures in a row that look like an outage (`timeout`, `network`,
  `http_429`, `http_5xx`) pause the site for a minute, doubled for each
  outage in a row up to 30 minutes. Its queued links are put off until
  then, with no request and without using up their retries
  (`ListFailures` shows them with cause `host_down`).
- A site job whose start page fails that way, or answers 404 or 410, runs
  again after 1, 2, 4, 8 and 16 minutes instead of waiting for its next
  scheduled run. The start page is always fetched fresh, never from the
  page cache.
- One success clears the site. The log records `site seems down; pausing
  it` and `site is back`, and `newspaper_site_outages_total` counts the
  pauses; an outage never sends a notification.

### Staying within the machine

The server watches the machine it runs on and sizes its work to the room
there is. Every 2 seconds it reads the available memory (or its cgroup's
memory limit, in a container) and the number of tasks running on the
machine right now, smoothed over about 10 seconds, and keeps two shares:

- the **CPU share** sizes the work that uses the CPU: the stages after a
  download (parsing, saving, stories) and overdue jobs at once;
- the **network share** sizes the work that mostly waits on the network:
  requests in total (`politeness.workers`), sites crawled at once
  (`sources.at_once`), feed checks at once (`politeness.concurrency`), and
  requests to one site at once (`politeness.per_host`, only ever down). It
  follows memory only: the available memory, and the kernel's memory
  pressure (PSI) where there is one, as a machine swapping can show plenty
  available: past 5% of the time with every task waiting for memory, it
  shrinks in proportion; when more than 256 downloaded articles wait to be
  parsed, saved or grouped into stories, requests in total are held to 8,
  and past 1,024 to 2, so articles do not pile up in memory.

- Each resource gives a factor, its target over its use: memory, the
  available memory over twice the floor (`min_free_memory_mb`); CPU, the
  cores the server may use over the cores it uses. It may use what the CPU
  target (three quarters of `max_load_per_core` × cores) leaves after the
  other tasks running on the machine, and at least half a core. The share
  heads a fifth of the way to share × the smaller factor on each reading.
- A crawl mostly waits on the network, so when other programs keep the
  machine busy the server gives up the CPU it uses, not its work: it goes
  on crawling on what it is left instead of stopping.
- So it grows while work is waiting and there is room, up to `max_scale`
  times the configured numbers; shrinks in proportion to how far a
  resource is over its target, to one of each when others need the machine;
  and settles where the machine is busy but not overloaded. With no work
  waiting it stays at the configured numbers.
- **Memory critically low** (under half the floor): it pauses. No new crawl
  or download starts, and scheduled runs are skipped, until memory is back
  above the floor.

Work already running always finishes. The settings apply live:

```yaml
load:
  min_free_memory_mb: 0    # 0: the larger of 1536 MB and a tenth of RAM (in a container or
                           # memory-limited scope, a tenth of its limit); -1 off
  max_load_per_core: 1.5   # -1 off
  max_scale: 16            # how far past the configured numbers it may grow; 1: never
```

Each site gets its own pace too (`politeness.adaptive`, on by default): a site
answering 429 or 503 has its delay doubled (at least 1 s, and at least its
`Retry-After`, up to 5 minutes); a site timing out or failing with another
5xx has it grown by half; a slow site gets one request per its average
response time ÷ `per_host`; and healthy answers bring it back to
`politeness.delay`. Cached pages don't count.

So a server crawling all 14,000 catalogue sites can be left at the default
concurrency: on a busy or small machine it slows itself down instead.
`newspaper_load_share` and `newspaper_load_net_share` show the shares in
use (0 while paused),
`newspaper_concurrency_limit{kind}` the limits in force now (`requests`,
`sites`, `feeds`, `per_host`),
`newspaper_load_pauses_total` counts pauses, and
`newspaper_memory_available_bytes` is the last reading,
`newspaper_memory_stall_percent` the memory pressure. Rust `newspaperd` has
the same settings and defaults.

## Command line

| Option | Meaning |
|---|---|
| `--config FILE`, `-c` | configuration file |
| `--db PATH` | database, overriding the configuration |
| `--socket PATH` | local socket, overriding the configuration (`off` for none) |
| `--listen ADDR` | public HTTP/JSON address, overriding the configuration (`off` for none) |
| `--init` | create the configuration file if it is missing, and exit |
| `--check` | check the configuration and exit |
| `--once` | run every job once and exit, without the scheduler or API (for cron or CI) |
| `--log-format text\|json` | log format on stderr (default `text`) |
| `--log-level LEVEL` | `debug`, `info`, `warn` or `error` |
| network options | `--proxy`, `-ua`, `--cookies`, `-H`, … as for the other commands |

The service stops on `SIGINT` or `SIGTERM`: it stops scheduling, lets each
running job finish the article it is on (up to 30 seconds), and leaves the
rest for the next run. Every article is saved in its own transaction, so the
database is always consistent.

## API

The API is `newspaper.v1.NewspaperService`, defined in
[`proto/newspaper/v1/newspaper.proto`](https://github.com/rangertaha/gnews/blob/main/proto/newspaper/v1/newspaper.proto)
and served with the [Connect](https://connectrpc.com) protocol. The service
offers it in two places:

| | Local socket | Public address |
|---|---|---|
| Where | `socket:` (see [Files](#files)) | `listen:` (`localhost:8080`) |
| For | `gnews tui`, `gnews mcp`, programs on this machine | clients anywhere: other machines, scripts, browsers |
| Protocol | gRPC (HTTP/2, protobuf); Connect and JSON work too | HTTP with JSON bodies only: protobuf and gRPC requests get `415` |
| Who may connect | every user on the machine (the socket is mode `666`) | anyone who can reach the address |

There is no authentication on either. The public address defaults to
`localhost`; set `listen: 0.0.0.0:8080` only on a network you trust, or put a
proxy that checks who is asking in front of it.

| RPC | Does |
|---|---|
| `ListArticles` | saved articles without their text, newest first. Filters `site`, `language`, `search`, `since`, `until`, `unreadOnly`, `starredOnly`; `order`; `pageSize` (1–500, default 50) and `pageToken`; `view: ARTICLE_VIEW_FULL` for the text |
| `GetArticle`, `UpdateArticle`, `DeleteArticle` | one article; set `read` and `starred` |
| `FetchArticle` | download and save one URL, and record its site as a news source |
| `ListSites` | articles and unread articles per site |
| `GetTrainingStatus`, `ListTrainingPages`, `GetTrainingPage`, `LabelTrainingPage`, `TrainBodyModel` | the [training data](#training-data): pages kept for labelling, their blocks with the body model's scores, and labels |
| `ListWatches` | the watches and how many articles each matched; `ListArticles` takes `watch`, and each article lists the watches that matched it |
| `GetConfig`, `UpdateConfig` | the configuration file, the settings clients changed and the result; change settings (`set`: path to YAML value, `resetPaths`), see [Changing settings](#changing-settings-while-the-server-runs) |
| `AddArticles` | save articles a client found, in the background, and record their sites as news sources |
| `ListSources`, `AddSource`, `UpdateSource`, `DeleteSource` | the news sources: list (by `status`), add one to crawl (with its own `schedule` or the shared one), approve, pause, reject or reschedule one, forget one; each with what its last crawl learned (feeds, categories) |
| `ListJobs`, `RunJob`, `ListRuns` | the configured jobs and `sources`, start one now, its recent runs |
| `Collect`, `GetRun`, `WatchRun` | crawl a site once, and follow the run; `WatchRun` streams the run's counts until it finishes |
| `ListFailures` | failed URLs and their next attempt |

Each RPC is a `POST` to `/newspaper.v1.NewspaperService/<RPC>`:

```console
$ curl -s --compressed -H 'Content-Type: application/json' \
    -d '{"search": "climate", "site": "theguardian.com", "pageSize": 5}' \
    localhost:8080/newspaper.v1.NewspaperService/ListArticles
$ curl -s -H 'Content-Type: application/json' -d '{"name": "guardian"}' \
    localhost:8080/newspaper.v1.NewspaperService/RunJob
$ grpcurl -plaintext -unix -import-path proto -proto newspaper/v1/newspaper.proto \
    -d '{"page_size": 3}' $XDG_RUNTIME_DIR/gnews/gnews.sock \
    newspaper.v1.NewspaperService/ListArticles
```

Answers over 1 KiB are gzipped for clients that accept it (`curl
--compressed`, and `gnews` clients, which also gzip what they send): article
lists shrink by about 70%. The local socket sends protobuf, which is smaller
still and not compressed.

Errors are JSON, `{"code": "not_found", "message": "…"}`, with the matching
HTTP status: `invalid_argument` (400), `not_found` (404),
`failed_precondition` (409, the job is already running), `unavailable` (503, a
site failed or the service is stopping).

Both places also serve:

| Path | Returns |
|---|---|
| `GET /healthz` | `200` while the process is up (liveness) |
| `GET /readyz` | `200` when the database answers (readiness) |
| `GET /metrics` | Prometheus metrics |
| `/mcp` | the [MCP server](mcp.md), over streamable HTTP (with `mcp: true`) |

### Go client

The package
[`github.com/rangertaha/gnews/client`](https://pkg.go.dev/github.com/rangertaha/gnews/client)
wraps the API in plain Go types, with paging and run watching built in. It
speaks gRPC to a socket and JSON to a URL:

```go
cfg, err := client.LoadConfig("") // client.yaml, created on first use
if err != nil {
	return err
}
srv, err := cfg.Server("") // $GNEWS_SERVER, else the first server
if err != nil {
	return err
}
c, err := client.New(srv.URL) // "local", "unix:/run/…", or "http://host:8080"
if err != nil {
	return err
}
defer c.Close()

for a, err := range c.Articles(ctx, client.ListOptions{Search: "heat pumps", UnreadOnly: true}) {
	if err != nil {
		return err
	}
	fmt.Println(a.Published.Format(time.DateOnly), a.Title)
}

run, err := c.Collect(ctx, client.CollectRequest{Site: "https://www.bbc.com/news", Limit: 20})
if err != nil {
	return err
}
run, err = c.Wait(ctx, run.ID)
fmt.Printf("saved %d of %d new\n", run.Saved, run.New)

sources, err := c.Sources(ctx, client.SourceCandidate)   // waiting for approval
_, err = c.SetSourceStatus(ctx, "example.com", client.SourceActive)
```

Errors from a server match `client.ErrNotFound`, `ErrInvalidArgument`,
`ErrConflict` and `ErrUnavailable` with `errors.Is`. Clients in other
languages can generate their own from the `.proto` file, or send JSON.

`client.Pool` holds every server in `client.yaml`: it switches between them,
checks them all at once, and reads them together as one list, in order and
with each article once however many servers saved it (see
[Servers](tui.md#servers) for how copies are matched). Starring, marking read
and deleting an item act on every copy:

```go
p := client.NewPool(cfg)
defer p.Close()

for _, st := range p.Status(ctx) { // all servers, pinged at once
	fmt.Println(st.Name, st.URL, st.Up(), st.Latency)
}
p.Use("home") // p.Client("") is now home's client

v := p.View(client.ListOptions{Search: "heat pumps"}) // every server
items, err := v.Items(ctx, 0, 50)                     // loads pages as needed
if err != nil {
	return err
}
for _, it := range items {
	fmt.Println(it.Title, len(it.Copies), "copies")
}
yes := true
err = p.SetFlags(ctx, items[0], nil, &yes) // star every copy
fmt.Println(v.Errors())                    // servers left out, if any
```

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
| `newspaper_feed_checks_total` | counter | `outcome` (`ok`, `not_modified`, `not_feed`, `http_<status>`, `error`) |
| `newspaper_feeds_found_total` | counter | |
| `newspaper_job_last_success_timestamp_seconds` | gauge | `job` |
| `newspaper_articles_expired_total` | counter | |

These say where requests and time go and how good the crawl's choices are:

| Metric | Type | Labels | Tells you |
|---|---|---|---|
| `newspaper_fetches_total` | counter | `kind` (`homepage`, `section`, `feed`, `sitemap`, `robots`, `article`, `search`), `status` (`2xx` … `5xx`, `error`), `cache` (`hit`, `revalidated`, `miss`) | where the request budget goes |
| `newspaper_fetch_wait_seconds` | histogram | `kind` | time waiting for a site's turn (politeness) |
| `newspaper_fetch_request_seconds` | histogram | `kind` | time the request itself took |
| `newspaper_fetch_bytes` | histogram | `kind` | size of a fetched page after decompression: where the bandwidth goes |
| `newspaper_api_request_bytes`, `newspaper_api_response_bytes` | histogram | `procedure`, `codec` (`proto`, `json`), `encoding` (`gzip`, `identity`) | API message sizes on the wire, after compression; a stream counts all its messages |
| `newspaper_article_outcomes_total` | counter | `outcome` (`new`, `not_article`, `http_404`, `timeout`, `host_down`, …) | which article fetches were wasted, and why |
| `newspaper_discovery_lag_seconds` | histogram | | saved minus published, for news under 48h old: how late breaking news is found |
| `newspaper_feed_new_items` | histogram | | new items per feed check: 0 means checked too often, many means items may be missed |
| `newspaper_link_calibration_total` | counter | `bucket` (link score `0.0` … `0.9`), `article` (`true`, `false`) | whether link scores mean what they say: the article share per bucket should rise with the score |
| `newspaper_article_fields_missing_total` | counter | `field` (`title`, `authors`, `publish_date`, `image`) | extraction gaps |
| `newspaper_probes_total` | counter | `result` (`live`, `dead`) | sites sorted out by one look at their homepage, before any crawl |
| `newspaper_dns_window` | gauge | DNS lookups the shared resolver may have in flight: halved when the resolver times out or fails, grown by one per window of answers (4 to 256). |
| `newspaper_dns_answers_total`, `newspaper_dns_no_name_total`, `newspaper_dns_resolver_failures_total`, `newspaper_dns_cached_total` | counter | Lookups answered with addresses, for names that do not exist, failed by the resolver (timeout, SERVFAIL), and served from the 5-minute cache. Named as newspaper-rs names them. |
| `newspaper_extraction_drift_total` | counter | | sites whose body length or field fill rate fell by half against their own average: a changed layout (the site is logged) |
| `newspaper_stage_replicas`, `newspaper_stage_busy`, `newspaper_stage_waiting` | gauge | `stage` | each stage of the article path after a download (`extract`, `save`, `story`): replicas it may run, running now, and items queued |
| `newspaper_stage_arrivals_total`, `newspaper_stage_done_total`, `newspaper_stage_busy_seconds_total`, `newspaper_stage_wait_seconds_total` | counter | `stage` | items that reached and finished a stage, time spent running, and time spent queued: rate × service time is the replicas it needs |
| `newspaper_entities_found_total` | counter | `type` | named entities found in saved articles (`PERSON`, `ORG`, `LOCATION`, `EVENT`, `MISC`) |
| `newspaper_entity_articles_total` | counter | `has` | saved articles with `entities`, with `none`, with `authors`, and with a `publisher` the page names (not the domain fallback) |
| `newspaper_entity_merges_total` | counter | | short names (lone surnames, acronyms) merged into the full name they are |
| `newspaper_entities` | gauge | `type` | entities stored |
| `newspaper_entities_linked` | gauge | | entities with a Wikidata id |
| `newspaper_entities_cross_type`, `newspaper_entities_split_names` | gauge | | duplicates left: names stored under two types, and lone surnames beside a full person's name they may be |
| `newspaper_entity_mentions` | gauge | | links between saved articles and their entities |

The entity gauges count the database at most once a minute.

plus the standard `go_*` and `process_*` metrics. A job that has stopped
succeeding shows up as
`time() - newspaper_job_last_success_timestamp_seconds > 3 * <interval>`.

### Tracing

Tracing follows single articles through the pipeline: one trace per article,
a root span `article` and spans `discover`, `queue_wait` (in the frontier
until a worker takes it), `throttle_wait` (the site's delay), `fetch`,
`extract`, `enrich`, `save` and `match`, each with `site`, `page_type`,
`outcome` and, for fetches, `cache`. A share of articles is kept, and every
one that failed:

```yaml
tracing:
  sample: 0.01                      # share of articles traced (failures always)
  file: /var/lib/gnews/spans.jsonl
  endpoint: http://localhost:4318   # an OTLP/HTTP collector (Jaeger, Tempo, …)
```

`file` gets one JSON line per span (`trace_id`, `span_id`, `parent_id`,
`name`, `start_unix_nano`, `end_unix_nano`, `attrs`); `endpoint` gets OTLP
JSON at `/v1/traces`. With neither set, nothing is traced.

## Docker

The image `rangertaha/gnews` is built for `linux/amd64` and `linux/arm64`
on every release. It is distroless, runs as an unprivileged user, and keeps the
database in the volume `/var/lib/gnews`.

```console
$ docker run -d --name newspaper \
    -p 127.0.0.1:8080:8080 \
    -v $PWD/service.yaml:/etc/gnews/service.yaml:ro \
    -v gnews-data:/var/lib/gnews \
    rangertaha/gnews
```

The container serves the public API on `0.0.0.0:8080` and logs JSON; publish
the port on `127.0.0.1` unless the network is trusted. Use `/healthz` and
`/readyz` for liveness and readiness probes. Its local socket is
`/var/lib/gnews/gnews.sock`, in the volume, and the database is next
to it. Read the database from the host with the same image:

```console
$ docker run --rm -v gnews-data:/var/lib/gnews rangertaha/gnews db stats
```

## systemd

[`deploy/systemd/gnews.service`](https://github.com/rangertaha/gnews/blob/main/deploy/systemd/gnews.service)
runs the service as a dynamic user with a hardened sandbox. systemd creates
`/var/lib/gnews` (database), `/var/cache/gnews` (cache) and
`/run/gnews` (the local socket, which every user's `gnews tui` finds
by itself). The first start writes `/etc/gnews/service.yaml` with the
defaults; add jobs and restart.

The `.deb` and `.rpm` packages install it as
`/usr/lib/systemd/system/gnews.service`, enable it and start it; removing
the package stops and disables it. Without the packages:

```console
$ sudo install -Dm755 gnews /usr/bin/gnews
$ sudo install -Dm644 deploy/systemd/gnews.service /etc/systemd/system/gnews.service
$ sudo systemctl daemon-reload
$ sudo systemctl enable --now gnews
```

Then:

```console
$ sudoedit /etc/gnews/service.yaml && sudo systemctl restart gnews
$ journalctl -u gnews -f
```

Files used before 1.0 under the name `newspaper` (`/etc/newspaper`,
`/var/lib/newspaper`, `~/.config/newspaper` and so on) are moved to the
`gnews` ones by the package on install, or by `gnews` on its first run for
your own.
