# newspaper

A Go implementation of Python's [newspaper3k](https://github.com/codelucas/newspaper):
download a web page and extract the **article** — its title, authors, publish
date, full text, lead image, keywords, and summary — while throwing away the
navigation, ads, and boilerplate around it.

Both a **library** and a **CLI**.

```go
a := newspaper.NewArticle("https://example.com/some-story")
if err := a.Build(); err != nil { // Build = Download + Parse + NLP
    log.Fatal(err)
}
fmt.Println(a.Title)     // "City Council Approves New Transit Plan"
fmt.Println(a.Authors)   // ["Jane Reporter"]
fmt.Println(a.Text)      // the clean article body
fmt.Println(a.Keywords)  // ["transit", "council", "city", ...]
fmt.Println(a.Summary)   // an extractive summary
fmt.Println(a.Entities)  // [{Patricia Gonzalez PERSON} {Riverside Coalition ORG} ...]
```

## What's included

- **Article extraction** — title, authors, publish date, body text, top image,
  description, canonical URL, favicon, tags, language.
- **Two body extractors** — the newspaper3k-faithful stopword-**density**
  heuristic and a train-free **HMM** (Viterbi) that adds a contiguity prior.
  Swap with `cfg.Extractor = newspaper.ExtractorHMM`.
- **NLP** — frequency keywords, extractive summary, and heuristic **named-entity
  recognition** (PERSON / ORG / LOCATION).
- **Topic modeling** — unsupervised **LDA** (collapsed Gibbs) over a *corpus*.
- **Source crawling** — discover a site's sections, RSS/Atom feeds, and article
  URLs (built on [Colly](https://github.com/gocolly/colly)).
- **Multi-language** — bundled stopword sets drive extraction and NLP per locale.
- **Fully swappable** — every stage is an interface on `Config`; override any one
  (downloader, extractor, keyworder, NER, …). See [docs/extending.md](./docs/extending.md).

## How it works (the 30-second tour)

A news page is ~95% template and ~5% story. Extraction is the craft of keeping
the 5%. The pipeline has three verbs, inherited from newspaper3k:

1. **Download** — fetch raw HTML over HTTP.
2. **Parse** — load the HTML into a DOM and run focused *extractors*:
   metadata (title/author/date/meta), the main body text (via a text-density
   heuristic), and media (top image).
3. **NLP** — derive keywords and an extractive summary from the clean text.

Everything is driven by **stopwords** (the ultra-common words of a language).
Real prose is dense with them; menus and link-lists are not — so counting
stopwords per DOM node is a cheap, language-agnostic signal for "this is an
article paragraph." The same lists let NLP filter noise out of keywords.

See [`doc.go`](./doc.go) for the full annotated mental model.

## Install

```sh
go install github.com/rangertaha/newspaper/cmd/newspaper@latest
```

Or build from source:

```sh
make build   # → bin/newspaper
```

## CLI

```sh
# Extract one article (pretty output)
newspaper article https://example.com/story

# JSON for scripting; choose the HMM body extractor; force a language
newspaper article --json --extractor hmm -l en https://example.com/story

# Discover sections, feeds, and article links on a whole site
newspaper build https://example.com

# Model latent topics across several articles (a corpus method)
newspaper topics https://example.com/a https://example.com/b https://example.com/c -k 5

# List the bundled stopword languages
newspaper languages
```

## Library layout

| Path                    | Responsibility                                       |
|-------------------------|------------------------------------------------------|
| `config.go`             | `Config`: timeouts, user-agent, language, limits     |
| `network.go`            | HTTP fetching                                         |
| `article.go`            | `Article`: Download / Parse / NLP orchestration      |
| `source.go`             | `Source`: site crawling & feed discovery             |
| `internal/extractors`   | body (density + HMM), metadata, media extraction      |
| `internal/stopwords`    | embedded per-language stopword sets + tokenizer       |
| `internal/nlp`          | keywords, summary, named-entity recognition           |
| `internal/topics`       | LDA topic modeling (collapsed Gibbs sampling)         |
| `internal/urls`         | URL classification (is this link an article?)         |

## License

MIT — see [LICENSE](./LICENSE).
