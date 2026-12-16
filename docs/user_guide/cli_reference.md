# Command Line Interface (CLI)

`newspaper` accepts the same options as newspaper4k's `python -m newspaper`, so
existing scripts keep working, and adds commands for crawling sites, searching
Google News, topic modeling, storage and the MCP server.

```text
news [options] --url URL | --urls-from-file FILE | --urls-from-stdin
news <command> [options] [arguments...]
```

| Command     | Does                                                                 |
|-------------|----------------------------------------------------------------------|
| *(none)*    | extract articles (newspaper4k-compatible); same as `article`         |
| `article`   | extract one or more articles; URLs may also be given as arguments    |
| `build`     | discover a site's categories, feeds and article URLs                 |
| `search`    | find articles by subject through a search provider                   |
| `providers` | list the search providers                                            |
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

`news help <command>` shows each command's options.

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
$ news build https://www.bbc.com                 # categories, feeds, article URLs
$ news build https://www.bbc.com --feeds -of text
$ news build https://www.bbc.com/sport --only-in-path -n 20 -of text
$ news build https://www.bbc.com --download -of jsonl > bbc.jsonl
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
$ news backfill https://www.theguardian.com --since 2026-11-01 --until 2026-12-01 --db news.db
$ news backfill https://www.dw.com/en --since 2026-12-01 -n 200 -of jsonl > dw.jsonl
```

Downloads and extracts the stories a site published in a past period. It reads
the site's archive sitemaps (the monthly or daily ones a normal build skips as
old) for the window and keeps only stories dated inside it, by their sitemap
entry, feed item or URL; undated links are dropped. `--until` defaults to now.
It takes the same options as `build --download`; with `--db` the stories are
saved, so `news db list --since ...` shows them.

### `search [WORDS...]`

Finds news articles by subject, topic, place or publisher through a search
provider, here on this machine: the one in the `search` section of
`client.yaml`, else Google News, or another with `--provider` (see
`providers`). `--save` sends the results to a newspaper server, which saves
the articles and from then on crawls their sites as news sources.

```console
$ news search                                  # top stories
$ news search heat pumps --period 7d
$ news search --topic SCIENCE --country GB -l en -n 20
$ news search --site reuters.com --start-date 2026-12-01 --end-date 2026-12-08
$ news search election --download -of jsonl --db news.db
$ news search offshore wind --period 30d --publishers   # who covers it
$ news search heat pumps -p gdelt --period 7d
$ news search heat pumps --period 7d --save -s home  # save on the home server
```

| Option | Description |
|---|---|
| `WORDS`, or `--keyword`, `-k`, `-q` | search terms |
| `--provider`, `-p` | search provider (default: `client.yaml`'s, else `google-news`; or `$NEWSPAPER_PROVIDER`) |
| `--topic` | one of the provider's topics; for Google News `WORLD`, `NATION`, `BUSINESS`, `TECHNOLOGY`, `ENTERTAINMENT`, `SPORTS`, `SCIENCE`, `HEALTH` |
| `--location` | headlines for a place |
| `--site` | one publisher |
| `--country`, `--language` | edition (Google News: default `US`, `en`) |
| `--period` | last `Nh`, `Nd`, `Nm`, `Ny` |
| `--start-date`, `--end-date` | `YYYY-MM-DD`; override `--period` |
| `--max-results`, `-n` | the provider's default when 0 (Google News 100, GDELT 100, at most 250) |
| `--exclude DOMAIN` | repeatable |
| `--keep-links` | keep the provider's links instead of resolving the publishers' URLs (faster) |
| `--publishers` | list the publishers found, most stories first, instead of the stories |
| `--save` | send the results to a server, which saves them and crawls their sites; prints what it did on stderr |
| `--server`, `-s` | with `--save`, the server's name in `client.yaml` or its URL (default: the first) |
| `--client-config FILE` | the client configuration (default `~/.config/newspaper/client.yaml`) |
| `--download` and friends | as for `build` |

A provider that does not support an option says so before searching. Options
left empty take the provider's settings in `client.yaml`:

```yaml
search:
  provider: google-news   # the default provider
  providers:
    google-news: {country: GB, language: en, period: 7d}
    gdelt: {max_results: 100, exclude: [example.com]}
    some-provider:
      options: {api_key: "${SOME_PROVIDER_KEY}"}  # provider-specific, from the environment
```

`newspaper gnews` is the old name; it always uses Google News.

### `providers`

Lists the search providers, which query fields each supports, and their
topics (`-of json` for scripts).

| Provider | What it is |
|---|---|
| `google-news` | Google News's public RSS feeds: top stories, searches, topics, places and publishers, for any country and language edition. Free and without a key, but not an official API. |
| `gdelt` | The [GDELT Project](https://www.gdeltproject.org)'s DOC 2.0 API: world news from the last three months, with each article's domain and country. Free and documented; it asks for at most one request every five seconds. Supports keyword, site, period (hours or days), dates and exclusions. |

### `sources`

Lists and manages a server's news sources: the sites it crawls on its
`sources` schedule (see [News sources](service.md#news-sources)).

```console
$ news sources                           # list, on the default server
$ news sources list --status candidate -s home
$ news sources import deploy/news-sources.csv           # 14,344 news sites, as candidates
$ news sources import deploy/news-sources.csv --country FR
$ news sources approve heatpumpmonthly.example
$ news sources pause example.com
$ news sources reject spam.example
$ news sources add https://www.bbc.co.uk/news --name BBC
$ news sources add reuters.com --schedule "@every 30m"
$ news sources schedule bbc.co.uk @hourly   # "" for the server's sources schedule
$ news sources remove example.com      # its saved articles stay
```

`add --schedule` and `schedule` take a cron expression (minute hour day month
weekday) or `@hourly`, `@daily`, `@every 30m`, …; a source with its own
schedule is crawled by its own job. `list` takes `--status` and
`-of table|json|text`; every subcommand takes `--server` and
`--client-config`.

`news sources import FILE` adds a list of sites as **candidates**: listed
but not crawled until you approve them (`news sources approve DOMAIN...`),
so importing thousands of sites does not start thousands of crawls. FILE is
a CSV whose header names a `domain` or `url` column (and optionally `title`
or `name`, `country`, `enabled`), or a plain list of domains or URLs, one
per line. Sites the server already knows keep their status. Rows marked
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
$ news feeds                              # list, on the default server
$ news feeds list --site bbc.com --status active -of json
$ news feeds add https://example.com/feed.xml --schedule "@every 10m"
$ news feeds schedule 3 "@every 15m"      # "" for the adaptive schedule
$ news feeds pause 3 7
$ news feeds resume 3
$ news feeds check                        # check the due feeds now
$ news feeds remove 7                     # its saved articles stay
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
$ news --url=https://example.com/story --output-format=json --output-file=article.json
$ news --urls-from-file=url_list.txt --output-format=csv --output-file=articles.csv
$ grep "cnn" list.txt | news --urls-from-stdin --output-format=csv
$ news --url=file:///path/to/file.html --output-format=json
$ news --url=https://lemonde.fr/... --language=fr --skip-nlp --output-format=text

# beyond newspaper4k
$ news article -of jsonl -t 8 $(cat urls.txt) | jq -r .title
$ news -u https://example.com/story -of pretty
$ curl -s https://example.com/story | newspaper -hf - -u https://example.com/story
$ news build https://www.theguardian.com --download --db news.db -of text > /dev/null
$ news db list --db news.db -q "climate" --since 2026-12-01
```
