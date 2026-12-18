# gnews

> [!WARNING]
> 🚧 **Under construction.** gnews is still changing fast on its way to 1.0:
> commands, configuration and the database layout can change between
> commits. Pin a version if you depend on it.

[![CI](https://github.com/rangertaha/gnews/actions/workflows/ci.yml/badge.svg)](https://github.com/rangertaha/gnews/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/rangertaha/gnews.svg)](https://pkg.go.dev/github.com/rangertaha/gnews)
[![Go version](https://img.shields.io/github/go-mod/go-version/rangertaha/gnews)](go.mod)
[![Docs](https://img.shields.io/badge/docs-github%20pages-blue)](https://rangertaha.github.io/gnews/)
[![License](https://img.shields.io/github/license/rangertaha/gnews)](LICENSE)

A news crawler and article extractor in Go. Give it news sites, or thousands
of them, and it finds their articles, pulls out the title, authors, date,
clean text, images, named entities and IPTC topics, and groups articles
about the same event into stories.

It started as a Go version of Python's
[newspaper4k](https://github.com/AndyTheFactory/newspaper4k): the CLI takes
the same options and prints the same JSON. It has grown into a crawler
service that learns which sites are alive, where their articles are and how
hard it can push the machine it runs on.

* Single static binary: CLI, server, terminal reader and MCP server
* Crawls whole sites through their home pages, sections, sitemaps and RSS/Atom feeds
* Decides which sites are alive and backs off from slow or failing ones
* Sizes its own work to the free CPU and memory, so it shares a busy machine
* Named entities with authors and publishers, merged across spellings
* Stories: articles about the same event grouped and tagged with IPTC topics
* Watches for keywords, regular expressions, topics and entities
* 79 languages, including Chinese, Japanese and Thai
* SQLite storage with search and export; article texts in files beside it

## Install

Packages from the [releases](https://github.com/rangertaha/gnews/releases)
page install the `gnews` binary and a systemd service, and start it:

```bash
sudo apt install ./gnews_<version>_linux_amd64.deb   # Debian, Ubuntu
sudo dnf install ./gnews_<version>_linux_amd64.rpm   # Fedora, RHEL
```

Or with Go 1.27 or newer:

```bash
go install github.com/rangertaha/gnews/cmd/gnews@latest
```

Or from source with `make build` (`bin/gnews`).

## Usage

Extract one article:

```bash
gnews -u https://www.theguardian.com/world/2026/dec/14/some-story -of pretty
```

The newspaper4k options work as they are: `-u`, `-uf` (URLs from a file),
`-us` (from stdin), `-hf` (HTML from a file), `-l`, `-of
json|jsonl|csv|text|pretty`, `-o`, `--skip-nlp` and so on.

```bash
gnews -uf urls.txt -of jsonl -o articles.jsonl
gnews build https://www.bbc.com --download -n 20 -of text
gnews entities -u apnews.com -k 10     # entities on a site's latest articles
gnews topics -u https://www.npr.org    # its IPTC topics
```

`gnews help` lists every command, and `gnews help <command>` its options.

### Server

`gnews server` is the crawler. Add sites and it keeps them crawled:

```bash
gnews sources import --approve sites.txt   # a list of domains or URLs
gnews sources list
gnews watches add --help                   # follow keywords, topics or entities
gnews tui                                  # read the stories in the terminal
```

It serves gRPC on a local socket and JSON over HTTP, with a Go client
(`github.com/rangertaha/gnews/client`), Prometheus metrics, health checks and
optional MCP. Its files are in the standard places:

| | System service | Your user |
|---|---|---|
| Configuration | `/etc/gnews/service.yaml` | `~/.config/gnews/service.yaml` |
| Database and article texts | `/var/lib/gnews` | `~/.local/share/gnews` |
| Download cache | `/var/cache/gnews` | `~/.cache/gnews` |
| Socket | `/run/gnews/gnews.sock` | `$XDG_RUNTIME_DIR/gnews/gnews.sock` |

The first start writes the configuration with every setting and its
default. Most settings can also be changed while it runs, with `gnews
config`. See the [service guide](https://rangertaha.github.io/gnews/user_guide/service.html).

```bash
sudo systemctl status gnews       # installed by the packages
docker run -v gnews-data:/var/lib/gnews -p 127.0.0.1:8080:8080 rangertaha/gnews
```

### Library

```go
a, err := newspaper.FetchArticle("https://example.com/2026/03/14/city-council-transit-plan", nil)
if err != nil {
	log.Fatal(err)
}
fmt.Println(a.Title, a.Authors, a.PublishDate)
fmt.Println(a.Text)
```

The module is `github.com/rangertaha/gnews`; the package is `newspaper`.

### MCP

```bash
claude mcp add gnews -- gnews mcp
```

Agents get tools to extract articles, crawl sites, search stories and
entities, edit and merge entities, review uncertain ones, read quality
reports, and manage sources and feeds, each with a JSON Schema for its input
and output, and prompts such as `news_briefing` and `research_topic`. See
the [MCP guide](https://rangertaha.github.io/gnews/user_guide/mcp.html).

## How well it works

gnews competes with its Rust twin,
[newspaper-rs](https://github.com/rangertaha/newspaper-rs), every hour on
14,344 real news sites neither knows anything about, on one busy 4-core
machine. Each round's results, charts and the changes they led to are in
[the competition](https://rangertaha.github.io/gnews/competition.html).

Against newspaper4k on the same pages (`make compare`, December 2026):

| | gnews | newspaper4k |
|---|---|---|
| text F1 against labelled pages (21) | 0.999 | 0.963 |
| live articles extracted | 24 of 32 | 21 of 32 |
| time per article (mean) | 0.24 s | 2.1 s |
| peak memory | 37 MiB | 85 MiB |

## Documentation

[rangertaha.github.io/gnews](https://rangertaha.github.io/gnews/): quickstart,
CLI reference, the service, storage, MCP, how extraction works and the
competition. `make docs` builds it locally.

## TODO

* Better extraction and NLP with vector-space methods ([#7](https://github.com/rangertaha/gnews/issues/7))
* Bigger fixture set for the newspaper4k comparison ([#12](https://github.com/rangertaha/gnews/issues/12))

## License

MIT, see [LICENSE](LICENSE). The extraction pipeline follows newspaper3k and
newspaper4k (both MIT), and the stopword lists come from newspaper4k. The
topic taxonomy is the [IPTC Media Topics](https://iptc.org/standards/media-topics/),
© IPTC, used under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
