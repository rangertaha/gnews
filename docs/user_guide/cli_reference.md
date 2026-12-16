# Command Line Interface (CLI)

`gnews` accepts the same options as newspaper4k's `python -m newspaper`, so
existing scripts keep working, and adds commands for crawling sites, topic
modeling, storage, the service and the MCP server.

```text
gnews [options] --url URL | --urls-from-file FILE | --urls-from-stdin
gnews <command> [options] [arguments...]
```

| Command     | Does                                                                 |
|-------------|----------------------------------------------------------------------|
| *(none)*    | extract articles (newspaper4k-compatible); same as `article`         |
| `article`   | extract one or more articles; URLs may also be given as arguments    |
| `build`     | discover a site's categories, feeds and article URLs                 |
| `sources`   | list and manage a server's news sources ([service](service.md#news-sources)) |
| `feeds`     | list and manage a server's feeds, each checked on its own schedule ([service](service.md#feeds)) |
| `watches`   | list a server's watches and their matches ([service](service.md#watches)) |
| `fulltext`  | print the body of an HTML file, offline                              |
| `topics`    | LDA topics across several articles                                   |
| `db`        | query, export and manage saved articles ([storage](storage.md))      |
| `mcp`       | run the MCP server for AI agents ([MCP](mcp.md))                     |
| `languages` | list supported language codes                                        |
| `popular`   | list well-known news sites                                           |
| `hot`       | list trending Google searches                                        |
| `cache`     | clear memoized URLs                                                  |
| `version`   | print the version                                                    |

`gnews help <command>` shows each command's options.

## Named Arguments

The newspaper4k-compatible options, accepted by the bare command and by
`article`. Short forms with two letters (`-uf`) work with one dash or two.

| Option | Short | Default | Description |
|---|---|---|---|
| `--url URL` | `-u` | | article to download and parse |
| `--urls-from-file FILE` | `-uf` | | URLs, one per line (`#` comments and blank lines skipped) |
| `--urls-from-stdin` | `-us` | | read URLs from stdin |
| `--html-from-file FILE` | `-hf` | | parse this HTML instead of downloading the first URL; `-` reads stdin |
| `--language CODE` | `-l` | detect | ISO-639-1 code; otherwise the page's declared language, else `en` |
| `--output-format F` | `-of` | `json` | `json`, `jsonl`, `csv`, `text` or `pretty` |
| `--output-file FILE` | `-o` | stdout | overwritten if it exists |
| `--read-more-link XPATH` | | | follow this "read more" link to the full article |
| `--skip-fetch-images` | | | skip the image scan; `top_image` falls back to the meta image |
| `--follow-meta-refresh` | | | follow one `<meta http-equiv="refresh">` redirect |
| `--browser-user-agent UA` | `-ua` | `random` | User-Agent: `random` (a current browser's, one per site), `named` (`newspaper-go/<version>`), or any string |
| `--proxy URL` | | | `http://host:port` or `socks5://host:port` |
| `--request-timeout SECONDS` | | `20` | per request |
| `--cookies STRING` | | | `name=value; name2=value2` |
| `--skip-ssl-verify` | | | do not verify TLS certificates |
| `--max-nr-keywords N` | | `10` | keywords to keep |
| `--skip-nlp` | | | no keywords, summary or entities |

## Arguments Reference

### Input Source

A URL without a scheme is taken as `https://` (`newspaper bbc.com/news/x`),
and the path of an existing local file as that file. URLs come from `--url`, `--urls-from-file`, `--urls-from-stdin` (use one of the
three) and from positional arguments. Output keeps the input order, although
downloads run in parallel.

### HTML Content

`--html-from-file` applies to the first URL only. Without any URL the file is
parsed as `file://<path>`. `file://` URLs are read from disk.

### Output

| Format | Shape |
|---|---|
| `json` | an indented array of article objects, the same keys and order as newspaper4k's `Article.to_json`, followed by `keyword_scores` and `entities` |
| `jsonl` | one compact object per line, good for streaming and `jq -c` |
| `csv` | a header row of the 20 newspaper4k fields, then one row per article; list fields are JSON arrays |
| `text` | the title, a blank line, the body; articles separated by blank lines |
| `pretty` | a readable report: metadata, keywords, entities, summary, wrapped text |

The JSON fields are: `url`, `read_more_link`, `language`, `title`, `top_image`,
`meta_img`, `images`, `movies`, `keywords`, `meta_keywords`, `tags`, `authors`,
`publish_date` (RFC 3339 or `null`), `summary`, `meta_description`, `meta_lang`,
`meta_favicon`, `meta_site_name`, `canonical_link`, `text`, then
`keyword_scores` and `entities` (`{"text", "type", "count"}`).

### Network & HTTP

| Option | Short | Description |
|---|---|---|
| `--header "Name: value"` | `-H` | extra request header; repeatable |
| `--obey-robots` | | obey robots.txt rules while crawling (`build`); by default robots.txt is read only for its sitemaps |
| `--threads N` | `-t` | articles downloaded in parallel (default 4) |

### Content Parsing

| Option | Default | Description |
|---|---|---|
| `--extractor` | `learned` | body extractor: `learned` (the density heuristic plus a trained body model), `density` (newspaper's heuristic) or `hmm` (see [HMM](../internals/hmm.md)) |
| `--max-summary-sent N` | `5` | sentences in the summary |
| `--db PATH` | | also save the articles in a SQLite database (`NEWSPAPER_DB`) |

## Commands

### `build SITE_URL`

```console
$ gnews build https://www.bbc.com                 # categories, feeds, article URLs
$ gnews build https://www.bbc.com --feeds -of text
$ gnews build https://www.bbc.com/sport --only-in-path -n 20 -of text
$ gnews build https://www.bbc.com --download -of jsonl > bbc.jsonl
```

| Option | Description |
|---|---|
| `--feeds`, `--categories` | list only feeds, or only category pages |
| `--limit N`, `-n` | at most N articles |
| `--only-homepage` | do not visit category pages |
| `--only-in-path` | only articles under the URL's path |
| `--memoize`, `--cache-dir DIR` | skip URLs returned by earlier runs |
| `--since YYYY-MM-DD`, `--until YYYY-MM-DD` | backfill: only stories published in the window, read from the site's archive sitemaps |
| `--download`, `-d` | download and parse the articles and print them (any article output format) |
| `--keep-all` | with `--download`, keep pages that fail `IsValidBody` |
| `--skip-nlp`, `--threads`, `--db`, `-of`, `-o`, network options | as above |

Without `--download`, `-of` is `pretty` (default), `json` or `text` (one URL per line).

### `backfill SITE_URL --since YYYY-MM-DD [--until YYYY-MM-DD]`

```console
$ gnews backfill https://www.theguardian.com --since 2026-11-01 --until 2026-12-01 --db news.db
$ gnews backfill https://www.dw.com/en --since 2026-12-01 -n 200 -of jsonl > dw.jsonl
```

Downloads and extracts the stories a site published in a past period. It reads
the site's archive sitemaps (the monthly or daily ones a normal build skips as
old) for the window and keeps only stories dated inside it, by their sitemap
entry, feed item or URL; undated links are dropped. `--until` defaults to now.
It takes the same options as `build --download`; with `--db` the stories are
saved, so `gnews db list --since ...` shows them.

### `sources`

Lists and manages a server's news sources: the sites it crawls on its
`sources` schedule (see [News sources](service.md#news-sources)).

```console
$ gnews sources                           # list, on the default server
$ gnews sources list --status candidate -s home
$ gnews sources import deploy/news-sources.csv           # 17,467 news sites, as candidates
$ gnews sources import --approve deploy/news-sources.csv # all of them, crawled from now on
$ gnews sources import deploy/news-sources.csv --country FR
$ gnews sources approve heatpumpmonthly.example
$ gnews sources pause example.com
$ gnews sources reject spam.example --reason "not news" --purge
$ gnews sources add https://www.bbc.co.uk/news --name BBC
$ gnews sources add reuters.com --schedule "@every 30m"
$ gnews sources schedule bbc.co.uk @hourly   # "" for the server's sources schedule
$ gnews sources remove example.com      # its saved articles stay
```

`add --schedule` and `schedule` take a cron expression (minute hour day month
weekday) or `@hourly`, `@daily`, `@every 30m`, …; a source with its own
schedule is crawled by its own job. `list` takes `--status`, `--all` (rejected
sources too) and `-of table|json|text`; every subcommand takes `--server` and
`--client-config`.

`gnews sources reject DOMAIN...` marks sites that are not valid (not news,
gone, spam). The server keeps each one with `--reason`, so nothing adds it
again: not an import (even `--approve`), not articles a client sends, not a
feed a crawl finds, not `sources add`. It is no longer crawled, its feeds are
no longer checked, and links to it already queued are dropped. `--purge` also
deletes the articles saved from it. A site the server never knew is recorded
rejected all the same. `gnews sources approve DOMAIN` undoes it; `remove`
forgets the site with no trace, so it can come back.

`gnews sources import FILE` adds a list of sites as **candidates**: listed
but not crawled until you approve them (`gnews sources approve DOMAIN...`),
so importing thousands of sites does not start thousands of crawls. FILE is
a CSV whose header names a `domain` or `url` column (and optionally `title`
or `name`, `country`, `enabled`), or a plain list of domains or URLs, one
per line. Sites the server already knows keep their status. `--approve`
adds them active instead, crawled on the shared sites schedule, and approves
the candidates among those it already knows (paused and rejected sites stay
as they are); the server's load governor paces the crawls. Rows marked
`enabled=false` are skipped unless `--all`; `--country CC` keeps one
country's.

`deploy/news-sources.csv` lists 17,467 news sites (14,344 enabled) from the
gns spider catalogue, with their title, language, country, home page and
known feeds.

### `feeds`

Lists and manages a server's feeds: the RSS, Atom and JSON feeds and news
sitemaps it checks for new articles, each on its own schedule (see
[Feeds](service.md#feeds)). Its crawls save the feeds they find.

```console
$ gnews feeds                              # list, on the default server
$ gnews feeds list --site bbc.com --status active -of json
$ gnews feeds add https://example.com/feed.xml --schedule "@every 10m"
$ gnews feeds schedule 3 "@every 15m"      # "" for the adaptive schedule
$ gnews feeds pause 3 7
$ gnews feeds resume 3
$ gnews feeds check                        # check the due feeds now
$ gnews feeds remove 7                     # its saved articles stay
```

Feeds are given by URL or by the id `list` shows. `list` takes `--site`,
`--status` (`active`, `paused`, `failed`) and `-of table|json|text`; every
subcommand takes `--server` and `--client-config`.

### `watches`

Lists a server's watches, set in its `service.yaml` (see
[Watches](service.md#watches)), with how many saved articles each matched and
when it last did. `-of json`, `--server`, `--client-config`.

### `fulltext [FILE|-]`

Prints the article body of an HTML file (stdin by default), without metadata or
network access. `-l` sets the language.

### `topics URL...`

Downloads the articles and prints `-k` topics (default 5) of `-w` words (default
8), found with LDA. Also takes `-uf`/`-us`. `-of json` for machine output.

### `db`, `mcp`

See [Storage](storage.md) and [MCP server](mcp.md).

### `languages`, `popular`, `hot`, `cache clean [SITE_URL]`, `version`

Self-explanatory; `cache clean` forgets the URLs remembered by `build --memoize`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | success |
| 1 | at least one URL failed (download error, blocked, no article content) or an I/O error; the rest is still printed, and failures are listed on stderr |
| 2 | usage error: unknown flag, bad value, missing argument |

## Examples

```console
# newspaper4k-style
$ gnews --url=https://example.com/story --output-format=json --output-file=article.json
$ gnews --urls-from-file=url_list.txt --output-format=csv --output-file=articles.csv
$ grep "cnn" list.txt | news --urls-from-stdin --output-format=csv
$ gnews --url=file:///path/to/file.html --output-format=json
$ gnews --url=https://lemonde.fr/... --language=fr --skip-nlp --output-format=text

# beyond newspaper4k
$ gnews article -of jsonl -t 8 $(cat urls.txt) | jq -r .title
$ gnews -u https://example.com/story -of pretty
$ curl -s https://example.com/story | newspaper -hf - -u https://example.com/story
$ gnews build https://www.theguardian.com --download --db news.db -of text > /dev/null
$ gnews db list --db news.db -q "climate" --since 2026-12-01
```
