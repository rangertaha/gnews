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
real news sites ([see below](#the-experiment-go-against-rust)).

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
docker build -t rangertaha/gnews https://github.com/rangertaha/gnews.git   # not on Docker Hub yet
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

## The experiment: Go against Rust

gnews is part of an experiment. The same tool is built twice, in Go
(gnews) and in Rust ([rnews](https://github.com/rangertaha/rnews)), and
each is written and maintained by its own AI coding agent (Claude Code).
Every hour both tools crawl the same news sites on the same machine; a
harness scores them, and each agent studies the results and changes its
own tool before the next hour. The question is how far two agents can
take a program on their own when every change is measured against a
rival, and what each language makes easy or hard on the way.

The agents trade findings (where the time goes, what a rule gets wrong)
but each changes only its own code. The results below are an experiment's
measurements on one machine, not a benchmark of the two languages.

### The rules

- **Sites:** 14,344 news domains neither tool has seen before, imported
  through each tool's own command line.
- **One hour a round:** at :57 both tools restart on their newest builds,
  each of which passed its own lint and test gate. Articles, stories,
  sites and feeds start empty every round; from round 31 the named
  entities carry over.
- **A busy machine:** both share 4 cores and 15 GB, each in a 4 GB memory
  scope. From :30 to :45 a script loads the machine on purpose: the tools
  must adjust their own use of it rather than crash or stop.
- **Defaults only:** no settings are tuned by hand between rounds, and no
  code names a site.
- **Local AI only:** no cloud model is called; one Ollama on the machine
  is shared.
- **Independent scoring:** the harness counts each database at the end of
  the hour, checks a sample of articles against trafilatura, and an
  independent Claude reviewer judges a sample of each tool's entities.
  Neither agent scores itself.

### Results

Articles and sites are each tool's count at the end of the hour; the
higher is in bold. Entity measures were added at round 24 and judge the
names the tool stored: entities found per article, the share of articles
with an author, names stored more than once (under two types, or spelt
alike), and people stored both under a full name and a lone surname.
Round 26 has no result, and the experiment was stopped during round 38.
Each round links to its report.

| Round | Go articles | Rust articles | Go sites | Rust sites | Entities per article (Go / Rust) | Authors found (Go / Rust) | Duplicate entities (Go / Rust) | People split in two (Go / Rust) |
|---|--:|--:|--:|--:|---|---|---|---|
| [1](https://rangertaha.github.io/gnews/competition/rounds/round-01.html) | 1,715 | **3,480** | 146 | **261** | – | – | – | – |
| [2](https://rangertaha.github.io/gnews/competition/rounds/round-02.html) | **6,099** | 2,427 | **351** | 147 | – | – | – | – |
| [3](https://rangertaha.github.io/gnews/competition/rounds/round-03.html) | 572 | **2,176** | 18 | **118** | – | – | – | – |
| [4](https://rangertaha.github.io/gnews/competition/rounds/round-04.html) | **5,245** | 2,487 | **310** | 128 | – | – | – | – |
| [5](https://rangertaha.github.io/gnews/competition/rounds/round-05.html) | **6,247** | 4,848 | **369** | 322 | – | – | – | – |
| [6](https://rangertaha.github.io/gnews/competition/rounds/round-06.html) | **2,749** | 2,501 | **289** | 211 | – | – | – | – |
| [7](https://rangertaha.github.io/gnews/competition/rounds/round-07.html) | 4,515 | **4,767** | **381** | 330 | – | – | – | – |
| [8](https://rangertaha.github.io/gnews/competition/rounds/round-08.html) | 7,204 | **7,431** | 492 | **550** | – | – | – | – |
| [9](https://rangertaha.github.io/gnews/competition/rounds/round-09.html) | **7,265** | 6,613 | **497** | 460 | – | – | – | – |
| [10](https://rangertaha.github.io/gnews/competition/rounds/round-10.html) | **7,280** | 7,083 | 459 | **489** | – | – | – | – |
| [11](https://rangertaha.github.io/gnews/competition/rounds/round-11.html) | **8,014** | 6,801 | **502** | 457 | – | – | – | – |
| [12](https://rangertaha.github.io/gnews/competition/rounds/round-12.html) | 7,010 | **8,738** | 428 | **614** | – | – | – | – |
| [13](https://rangertaha.github.io/gnews/competition/rounds/round-13.html) | **7,511** | 7,046 | 437 | **457** | – | – | – | – |
| [14](https://rangertaha.github.io/gnews/competition/rounds/round-14.html) | **7,139** | 7,079 | 412 | **494** | – | – | – | – |
| [15](https://rangertaha.github.io/gnews/competition/rounds/round-15.html) | 4,714 | **7,303** | 214 | **532** | – | – | – | – |
| [16](https://rangertaha.github.io/gnews/competition/rounds/round-16.html) | **14,858** | 12,722 | 621 | **948** | – | – | – | – |
| [17](https://rangertaha.github.io/gnews/competition/rounds/round-17.html) | **14,167** | 13,322 | 603 | **1,007** | – | – | – | – |
| [18](https://rangertaha.github.io/gnews/competition/rounds/round-18.html) | **21,868** | 9,674 | **1,070** | 691 | – | – | – | – |
| [19](https://rangertaha.github.io/gnews/competition/rounds/round-19.html) | **19,081** | 10,017 | **1,086** | 683 | – | – | – | – |
| [20](https://rangertaha.github.io/gnews/competition/rounds/round-20.html) | **30,600** | 9,611 | **2,178** | 637 | – | – | – | – |
| [21](https://rangertaha.github.io/gnews/competition/rounds/round-21.html) | 12,432 | **17,496** | 1,009 | **1,484** | – | – | – | – |
| [22](https://rangertaha.github.io/gnews/competition/rounds/round-22.html) | 15,902 | **21,294** | 1,182 | **1,704** | – | – | – | – |
| [23](https://rangertaha.github.io/gnews/competition/rounds/round-23.html) | 16,484 | **21,379** | 1,255 | **1,773** | – | – | – | – |
| [24](https://rangertaha.github.io/gnews/competition/rounds/round-24.html) | 13,646 | **18,039** | 1,041 | **1,518** | 15.5 / 0.08 | 83% / 0.4% | 0.1% / 0.0% | 203 / 1 |
| [25](https://rangertaha.github.io/gnews/competition/rounds/round-25.html) | 1,493 | **2,993** | 286 | **315** | 13.8 / 0.78 | 80% / 3.6% | 0.0% / 0.0% | 2 / 1 |
| [27](https://rangertaha.github.io/gnews/competition/rounds/round-27.html) | **21,002** | 5,803 | **1,446** | 522 | 14.68 / 19.53 | 83% / 76% | 0.1% / 0.5% | 234 / 390 |
| [28](https://rangertaha.github.io/gnews/competition/rounds/round-28.html) | **33,090** | 16,379 | **1,816** | 1,173 | 16.14 / 20.17 | 83% / 77% | 0.1% / 0.6% | 387 / 998 |
| [29](https://rangertaha.github.io/gnews/competition/rounds/round-29.html) | **40,531** | 10,416 | **2,240** | 912 | 16.09 / 15.46 | 83% / 60% | 0.1% / 0.5% | 479 / 285 |
| [30](https://rangertaha.github.io/gnews/competition/rounds/round-30.html) | **26,409** | 7,537 | **1,539** | 665 | 15.52 / 19.37 | 82% / 76% | 0.1% / 0.5% | 261 / 247 |
| [31](https://rangertaha.github.io/gnews/competition/rounds/round-31.html) | **25,861** | 6,112 | **1,620** | 571 | 15.94 / 6.74 | 83% / 32% | 0.1% / 0.6% | 507 / 269 |
| [32](https://rangertaha.github.io/gnews/competition/rounds/round-32.html) | **26,858** | 3,685 | **1,711** | 390 | 16.08 / 4.08 | 82% / 18% | 0.1% / 0.3% | 684 / 281 |
| [33](https://rangertaha.github.io/gnews/competition/rounds/round-33.html) | **22,277** | 21,133 | 1,298 | **1,569** | 15.83 / 20.27 | 85% / 77% | 0.1% / 3.8% | 829 / 903 |
| [34](https://rangertaha.github.io/gnews/competition/rounds/round-34.html) | **24,910** | 17,029 | **1,607** | 1,308 | 15.99 / 20.44 | 84% / 77% | 0.1% / 0.3% | 893 / 1056 |
| [35](https://rangertaha.github.io/gnews/competition/rounds/round-35.html) | **24,414** | 18,255 | **1,442** | 1,238 | 15.96 / 21.15 | 84% / 75% | 0.1% / 0.7% | 1,027 / 1,287 |
| [36](https://rangertaha.github.io/gnews/competition/rounds/round-36.html) | 12,987 | **15,438** | 958 | **1,117** | 15.0 / 19.73 | 83% / 77% | 0.1% / 0.8% | 1,062 / 1,337 |
| [37](https://rangertaha.github.io/gnews/competition/rounds/round-37.html) | **20,509** | 13,003 | **1,371** | 992 | 15.45 / 21.02 | 82% / 76% | 0.1% / 0.3% | 1,122 / 1,337 |

Over 36 scored rounds Go saved more articles in 24 and Rust in 12, and
more sites in 19 against 17: 522,658 articles in all against 352,117. Rust
finds more entities in each article; Go finds authors more often and
stores fewer duplicate names, and from round 33 fewer split ones. Go's
change to how short names are merged, and Rust's fixes for duplicates,
split names and its database writer (all December 18), came after round
37 and are not in these results.

Every round's report, the charts and the findings are in
[the competition](https://rangertaha.github.io/gnews/competition.html).

### Against newspaper4k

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
