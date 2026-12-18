# Newspaper: web article scraping, analysis & processing

**newspaper** downloads news articles and extracts what matters: title, authors,
publish date, clean body text, images, keywords, a summary and named entities,
while discarding navigation, ads and other boilerplate. It is a Go
implementation of Python's [newspaper4k](https://github.com/AndyTheFactory/newspaper4k)
(itself the successor of newspaper3k). It ships as a **library**, a
**command-line tool**, and an **MCP server** that AI agents can use.

It accepts the same CLI options as newspaper4k and produces the same JSON. It
also:

- runs 9–73× faster per article, with about half the memory ([benchmarks](user_guide/benchmarks.md));
- keeps going when one URL in a batch fails, where newspaper4k's CLI stops;
- reads JSON-LD (schema.org) metadata, merges bodies that are split across
  sibling blocks, and supports 79 languages, Chinese, Japanese and Thai included;
- stores results in SQLite and lets you search and export them;
- is a single static binary, with no Python, C compiler, or NLTK data to install.

## Go compatibility

Go 1.27 or newer. The CLI is a single binary for Linux, macOS and Windows.

## At a glance

```go
package main

import (
	"fmt"
	"log"

	"github.com/rangertaha/gnews"
)

func main() {
	a, err := newspaper.FetchArticle("https://example.com/2026/03/14/city-council-transit-plan", nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(a.Title)       // City Council Approves New Transit Plan
	fmt.Println(a.Authors)     // [Jane Reporter]
	fmt.Println(a.PublishDate) // 2026-03-14 09:30:00 +0000 UTC
	fmt.Println(a.TopImage)    // https://example.com/images/transit-hero.jpg
	fmt.Println(a.Text)        // the article body

	if err := a.NLP(); err != nil { // keywords, summary, entities
		log.Fatal(err)
	}
	fmt.Println(a.Keywords) // [city plan transit council ...]
	fmt.Println(a.Summary)
}
```

The same from the shell:

```console
$ gnews --url https://example.com/2026/03/14/city-council-transit-plan -of pretty
```

## Using the builder API

The three newspaper verbs (**Download**, **Parse**, **NLP**) can be run
separately, for example to parse HTML you already have:

```go
a := newspaper.NewArticle("https://example.com/story")
a.SetHTML(html)      // or a.Download()
if err := a.Parse(); err != nil {
	log.Fatal(err)
}
if err := a.NLP(); err != nil {
	log.Fatal(err)
}
```

For a whole news site, build a `Source`:

```go
s, err := newspaper.Build("https://example.com", nil, newspaper.BuildOptions{})
fmt.Println(s.Categories, s.Feeds, s.Size())
s.DownloadArticles()
s.ParseArticles() // drops non-articles and duplicates
```

## Installation

```console
$ go install github.com/rangertaha/gnews/cmd/gnews@latest   # the CLI
$ go get github.com/rangertaha/gnews                             # the library
```

See [Installation](user_guide/installation.md) for other options.

## User Guide

```{toctree}
:maxdepth: 2
:caption: User Guide

user_guide/quickstart
user_guide/installation
user_guide/cli_reference
user_guide/examples
user_guide/nlp_keywords_summary
user_guide/advanced
user_guide/storage
user_guide/mcp
user_guide/service
user_guide/tui
user_guide/api_reference
user_guide/benchmarks
user_guide/benchmark_history
user_guide/known_newssites
user_guide/known_issues
user_guide/languages
user_guide/faq
```

```{toctree}
:maxdepth: 2
:caption: Competition

competition
```

```{toctree}
:maxdepth: 2
:caption: How it works

internals/architecture
internals/stopwords
internals/extraction
internals/hmm
internals/metadata
internals/nlp
internals/sources
internals/extending
```

## LICENSE

MIT. See [LICENSE](https://github.com/rangertaha/gnews/blob/main/LICENSE).

## Credits

The extraction pipeline follows [newspaper3k](https://github.com/codelucas/newspaper)
by Lucas Ou-Yang and its maintained successor
[newspaper4k](https://github.com/AndyTheFactory/newspaper4k) by Andrei Paraschiv,
both MIT licensed. The bundled stopword lists come from newspaper4k, which takes
them from [stopwords-iso](https://github.com/stopwords-iso). The density
heuristic descends from [Goose](https://github.com/GravityLabs/goose).
