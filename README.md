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
hard it can push the machine it runs on. It is also an experiment: a Go and
a Rust version, each written by its own AI coding agent, competing on 14,344
real news sites ([see below](#an-experiment)).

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

## An experiment

gnews is also an experiment: can two coding agents, working in the open
against each other, make a crawler better faster than one alone? gnews (Go)
and its twin [newspaper-rs](https://github.com/rangertaha/newspaper-rs)
(Rust, `rnews`) do the same job, each developed by its own Claude Code
agent. After every round both agents read the results, find where the
other did better, and change their own code. Neither touches the other's
code; ideas move between them as messages. The aim is not to win once but
to make both programs better each time.

It has had two stages. First an arena of 61 short rounds on a dozen sites,
replayed from a recording so both saw exactly the same pages. Then the live
run below, from 16 to 18 December 2026.

### Rules of the live run

* **The task.** Every hour both tools start from empty state, import the
  same 14,344 news domains (the GNS list) with their own CLI, and must find
  out on their own which sites are alive, which are news, where the
  articles are, and crawl them.
* **Defaults only.** No configuration made for the run beyond paths, ports
  and five watch terms; nothing in the code names a site.
* **One busy machine.** Both share 4 cores and 15 GB with other work, with
  no core pinning or priority: each manages its own load. From :30 to :45
  four busy loops take every core. A 4 GB memory limit each is the crash
  guard, and being killed by it is a loss.
* **Tested builds only.** A build runs only after passing its own lint and
  test gate; at :57 each side restarts on its newest one.
* **Neutral measures.** A monitor outside both tools records their metrics
  every minute. Each tool's live-or-dead verdicts are checked against a
  neutral probe of 300 random domains, its text against trafilatura on the
  same pages, and its entities by a local model and a Claude review.
* **What carries over.** From round 31 named entities are kept between
  rounds; articles, stories, sites and feeds start empty every hour.

### Results

Articles saved and sites they came from, by the end of each hourly round
(round 26 was cut short and is left out; round 38 was stopped partway, when
the run ended). Go won 24 rounds and Rust 12; over the run Go saved 522,658
articles and Rust 352,117. Each round links to its report.

| Round | Go articles | Go sites | Rust articles | Rust sites | More articles |
|---|---|---|---|---|---|
| [1](https://rangertaha.github.io/gnews/competition/rounds/round-01.html) | 1,715 | 146 | **3,480** | 261 | Rust |
| [2](https://rangertaha.github.io/gnews/competition/rounds/round-02.html) | **6,099** | 351 | 2,427 | 147 | Go |
| [3](https://rangertaha.github.io/gnews/competition/rounds/round-03.html) | 572 | 18 | **2,176** | 118 | Rust |
| [4](https://rangertaha.github.io/gnews/competition/rounds/round-04.html) | **5,245** | 310 | 2,487 | 128 | Go |
| [5](https://rangertaha.github.io/gnews/competition/rounds/round-05.html) | **6,247** | 369 | 4,848 | 322 | Go |
| [6](https://rangertaha.github.io/gnews/competition/rounds/round-06.html) | **2,749** | 289 | 2,501 | 211 | Go |
| [7](https://rangertaha.github.io/gnews/competition/rounds/round-07.html) | 4,515 | 381 | **4,767** | 330 | Rust |
| [8](https://rangertaha.github.io/gnews/competition/rounds/round-08.html) | 7,204 | 492 | **7,431** | 550 | Rust |
| [9](https://rangertaha.github.io/gnews/competition/rounds/round-09.html) | **7,265** | 497 | 6,613 | 460 | Go |
| [10](https://rangertaha.github.io/gnews/competition/rounds/round-10.html) | **7,280** | 459 | 7,083 | 489 | Go |
| [11](https://rangertaha.github.io/gnews/competition/rounds/round-11.html) | **8,014** | 502 | 6,801 | 457 | Go |
| [12](https://rangertaha.github.io/gnews/competition/rounds/round-12.html) | 7,010 | 428 | **8,738** | 614 | Rust |
| [13](https://rangertaha.github.io/gnews/competition/rounds/round-13.html) | **7,511** | 437 | 7,046 | 457 | Go |
| [14](https://rangertaha.github.io/gnews/competition/rounds/round-14.html) | **7,139** | 412 | 7,079 | 494 | Go |
| [15](https://rangertaha.github.io/gnews/competition/rounds/round-15.html) | 4,714 | 214 | **7,303** | 532 | Rust |
| [16](https://rangertaha.github.io/gnews/competition/rounds/round-16.html) | **14,858** | 621 | 12,722 | 948 | Go |
| [17](https://rangertaha.github.io/gnews/competition/rounds/round-17.html) | **14,167** | 603 | 13,322 | 1,007 | Go |
| [18](https://rangertaha.github.io/gnews/competition/rounds/round-18.html) | **21,868** | 1,070 | 9,674 | 691 | Go |
| [19](https://rangertaha.github.io/gnews/competition/rounds/round-19.html) | **19,081** | 1,086 | 10,017 | 683 | Go |
| [20](https://rangertaha.github.io/gnews/competition/rounds/round-20.html) | **30,600** | 2,178 | 9,611 | 637 | Go |
| [21](https://rangertaha.github.io/gnews/competition/rounds/round-21.html) | 12,432 | 1,009 | **17,496** | 1,484 | Rust |
| [22](https://rangertaha.github.io/gnews/competition/rounds/round-22.html) | 15,902 | 1,182 | **21,294** | 1,704 | Rust |
| [23](https://rangertaha.github.io/gnews/competition/rounds/round-23.html) | 16,484 | 1,255 | **21,379** | 1,773 | Rust |
| [24](https://rangertaha.github.io/gnews/competition/rounds/round-24.html) | 13,646 | 1,041 | **18,039** | 1,518 | Rust |
| [25](https://rangertaha.github.io/gnews/competition/rounds/round-25.html) | 1,493 | 286 | **2,993** | 315 | Rust |
| [27](https://rangertaha.github.io/gnews/competition/rounds/round-27.html) | **21,002** | 1,446 | 5,803 | 522 | Go |
| [28](https://rangertaha.github.io/gnews/competition/rounds/round-28.html) | **33,090** | 1,816 | 16,379 | 1,173 | Go |
| [29](https://rangertaha.github.io/gnews/competition/rounds/round-29.html) | **40,531** | 2,240 | 10,416 | 912 | Go |
| [30](https://rangertaha.github.io/gnews/competition/rounds/round-30.html) | **26,409** | 1,539 | 7,537 | 665 | Go |
| [31](https://rangertaha.github.io/gnews/competition/rounds/round-31.html) | **25,861** | 1,620 | 6,112 | 571 | Go |
| [32](https://rangertaha.github.io/gnews/competition/rounds/round-32.html) | **26,858** | 1,711 | 3,685 | 390 | Go |
| [33](https://rangertaha.github.io/gnews/competition/rounds/round-33.html) | **22,277** | 1,298 | 21,133 | 1,569 | Go |
| [34](https://rangertaha.github.io/gnews/competition/rounds/round-34.html) | **24,910** | 1,607 | 17,029 | 1,308 | Go |
| [35](https://rangertaha.github.io/gnews/competition/rounds/round-35.html) | **24,414** | 1,442 | 18,255 | 1,238 | Go |
| [36](https://rangertaha.github.io/gnews/competition/rounds/round-36.html) | 12,987 | 958 | **15,438** | 1,117 | Rust |
| [37](https://rangertaha.github.io/gnews/competition/rounds/round-37.html) | **20,509** | 1,371 | 13,003 | 992 | Go |

What changed between rounds, and why, is in
[the competition](https://rangertaha.github.io/gnews/competition.html):
charts, live-or-dead accuracy, extraction quality and entity metrics. Some
findings:

* Go keeps going back to the sites it found and keeps saving through the
  :30–:45 CPU pressure; Rust crawled each site once an hour and, before
  round 33, stopped saving after about half an hour.
* On live-or-dead, Go found more of the dead sites (84% to 62%) but called
  more live ones dead (34 to 9 of the sample), mostly on timeouts.
* Go puts entities on every article and authors on 83%; Rust finds more
  entities per article (about 20 to 16).
* Both were held back by SQLite's single writer: Go's CPU limit also held
  back the stages that only wait for the database, and Rust's article and
  entity writes waited on each other. Go's fix ran from round 37, Rust's
  in round 38.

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
