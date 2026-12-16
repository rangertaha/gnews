# newspaper

[![CI](https://github.com/rangertaha/newspaper/actions/workflows/ci.yml/badge.svg)](https://github.com/rangertaha/newspaper/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/rangertaha/newspaper.svg)](https://pkg.go.dev/github.com/rangertaha/newspaper)
[![Go version](https://img.shields.io/github/go-mod/go-version/rangertaha/newspaper)](go.mod)
[![Docs](https://img.shields.io/badge/docs-github%20pages-blue)](https://rangertaha.github.io/newspaper/)
[![License](https://img.shields.io/github/license/rangertaha/newspaper)](LICENSE)

A news article scraper and extractor written in Go. It downloads articles and pulls out the title, authors, publish date, text, images, keywords, summary and named entities.

It's a Go version of Python's [newspaper4k](https://github.com/AndyTheFactory/newspaper4k). The CLI takes the same options and prints the same JSON, so scripts written for one work with the other. It also runs as an MCP server so AI agents can read the news.

* Single static binary, no Python or NLTK data to install
* Crawls whole news sites: categories, RSS/Atom feeds and article links
* Google News search, topics and locations, with the links decoded to the publisher's URL
* 79 languages, including Chinese, Japanese and Thai, detected when the page doesn't say
* Reads JSON-LD metadata and legacy encodings such as windows-1251 and Shift_JIS
* Saves results to SQLite and can search and export them
* Keywords, summaries, named entities and LDA topics
* Two body extractors: the newspaper stopword-density method and an HMM

## Requirements

* [Go](https://go.dev/doc/install) 1.27 or newer, to build from source

## Installation

Download a `.deb`, `.rpm` or archive from the [releases](https://github.com/rangertaha/newspaper/releases) page:

```bash
sudo apt install ./newspaper_<version>_linux_amd64.deb   # Debian, Ubuntu
sudo dnf install ./newspaper_<version>_linux_amd64.rpm   # Fedora, RHEL
```

Or install with Go:

```bash
go install github.com/rangertaha/newspaper/cmd/newspaper@latest
```

Or build it:

```bash
make build   # bin/newspaper
```

## Usage

Extract an article:

```bash
newspaper -u https://www.theguardian.com/world/2026/dec/14/some-story -of pretty
```

The newspaper4k options work as they are: `-u`, `-uf` (URLs from a file), `-us` (from stdin), `-hf` (HTML from a file), `-l`, `-of json|jsonl|csv|text|pretty`, `-o`, `--skip-nlp` and so on.

```bash
newspaper -uf urls.txt -of jsonl -o articles.jsonl
newspaper build https://www.bbc.com --download -n 20 -of text
newspaper search heat pumps --period 7d
newspaper search --topic SCIENCE --download --db news.db
```

Save results with `--db` (or `NEWSPAPER_DB`), then search them:

```bash
newspaper db list --db news.db -q "heat pump" --since 2026-12-01
newspaper db export --db news.db -of csv -o articles.csv
```

`newspaper help` lists every command, and `newspaper help <command>` its options.

### Library

```go
a, err := newspaper.FetchArticle("https://example.com/2026/03/14/city-council-transit-plan", nil)
if err != nil {
	log.Fatal(err)
}
fmt.Println(a.Title, a.Authors, a.PublishDate)
fmt.Println(a.Text)

_ = a.NLP()
fmt.Println(a.Keywords, a.Summary)
```

### MCP server

Add it to Claude Code, or any MCP client, as a stdio server:

```bash
claude mcp add newspaper -- newspaper mcp
```

It has tools to extract articles, crawl a site and find topics, and to search the news, search, review (read, star) and collect articles, and manage news sources on the newspaper servers in `client.yaml`, all of them at once, each with a JSON Schema for its input and output. It also offers articles as resources (`newspaper://article/{url}`) and ready-made prompts such as `news_briefing` and `compare_coverage`. `newspaper mcp --http localhost:8080` serves it over HTTP instead.

### Service

`newspaper serve` crawls news sites on cron schedules and saves new articles to SQLite: the sites in its jobs, and its news sources, the sites of the articles clients send it (`newspaper search --save`, the reader's `:find`), crawled from then on. It does this with retries, per-site rate limits and bot-protection backoff. Its API is gRPC on a local socket for every user on the machine, and HTTP with JSON for clients elsewhere, with a Go client (`github.com/rangertaha/newspaper/client`), health checks, Prometheus metrics and, optionally, MCP. The first run writes `~/.config/newspaper/service.yaml` to add jobs to:

```bash
newspaper serve
docker run -v $PWD/service.yaml:/etc/newspaper/service.yaml:ro -v newspaper-data:/var/lib/newspaper -p 127.0.0.1:8080:8080 rangertaha/newspaper
```

See the [service guide](https://rangertaha.github.io/newspaper/user_guide/service.html) for the configuration, API, Docker image and systemd unit.

### Terminal reader

`newspaper tui` reads the saved articles in the terminal: a table of articles that loads as you scroll, and a reading pane that slides in from the right with the text, summary, keywords and entities. It stars and marks articles read, adds new ones by URL or a news search (`:find`), and reads from the servers in `~/.config/newspaper/client.yaml`: the local service over gRPC, or others over HTTP.

![newspaper tui](docs/_static/tui-pane.svg)

See the [reader guide](https://rangertaha.github.io/newspaper/user_guide/tui.html) for the keys.

## Benchmarks

`make compare` runs this CLI and newspaper4k side by side on the same pages. From the last run (newspaper4k 0.9.6.1, 32 live articles from Google News, December 2026):

| | newspaper | newspaper4k |
|---|---|---|
| text F1 against labelled pages (21) | 0.999 | 0.963 |
| live articles extracted | 24 of 32 | 21 of 32 |
| time per article (mean) | 0.24 s | 2.1 s |
| peak memory | 37 MiB | 85 MiB |

The rest of the numbers and how they're measured are in the [benchmarks](https://rangertaha.github.io/newspaper/user_guide/benchmarks.html) page.

## Documentation

The docs are at [rangertaha.github.io/newspaper](https://rangertaha.github.io/newspaper/): quickstart, CLI reference, examples, storage, MCP, API and how extraction works. `make docs` builds them locally.

## TODO

* Better extraction and NLP with vector-space methods ([#7](https://github.com/rangertaha/newspaper/issues/7))
* Service with scheduled crawling and an HTTP API ([#9](https://github.com/rangertaha/newspaper/issues/9))
* TUI for reading the news ([#10](https://github.com/rangertaha/newspaper/issues/10))
* Bigger fixture set for the newspaper4k comparison (`make compare`, run locally) ([#12](https://github.com/rangertaha/newspaper/issues/12))

## License

MIT, see [LICENSE](LICENSE). The extraction pipeline follows newspaper3k and newspaper4k (both MIT), and the stopword lists come from newspaper4k. The topic taxonomy is the [IPTC Media Topics](https://iptc.org/standards/media-topics/), © IPTC, used under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
