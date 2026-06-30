# Extending the library

The pipeline is built from **swappable parts**. Every stage is an interface held
on `Config`; leave a field nil to get the built-in default, or set it to your own
implementation to override that stage. Nothing else has to change.

```
            Downloader          ContentExtractor        Keyworder
   URL ──▶  (HTTP, file,   ──▶  (density │ HMM │   ──▶  Summarizer  ──▶ fields
            cache, …)           your CRF, …)            (your model)
                                     ▲                       ▲
                              Tokenizer (per-language)  MetadataExtractor
```

## The seams

| Interface           | Responsibility                        | Built-in default            |
|---------------------|---------------------------------------|-----------------------------|
| `Downloader`        | URL → raw HTML                        | HTTP client (`network.go`)  |
| `ContentExtractor`  | DOM → article body text               | density heuristic           |
| `MetadataExtractor` | DOM → title/author/date/…             | priority-ladder extractor   |
| `Tokenizer`         | text → word tokens (language-aware)   | Unicode word splitter       |
| `Keyworder`         | text → keywords                       | frequency + title bonus     |
| `Summarizer`        | text → extractive summary             | Luhn-style sentence scoring |
| `URLClassifier`     | URL → is-this-an-article?             | URL-shape heuristic         |

## Swapping the content extractor

Two built-ins ship today, selected by an enum:

```go
cfg := newspaper.DefaultConfig()
cfg.Extractor = newspaper.ExtractorHMM      // default is ExtractorDensity
```

Or provide a completely custom one — e.g. a trained CRF — by implementing the
interface:

```go
type CRFExtractor struct{ /* model */ }

func (e *CRFExtractor) Name() string { return "crf" }
func (e *CRFExtractor) Extract(doc *goquery.Document, lang string, cfg *newspaper.Config) (newspaper.ContentResult, error) {
    // ... your sequence labeling ...
    return newspaper.ContentResult{Text: text}, nil
}

cfg.ContentExtractor = &CRFExtractor{}      // overrides the enum entirely
```

The block-segmentation step (DOM → linear feature sequence) is shared, so a new
sequence model only has to implement the labeling, not the DOM walking.

## Adding a language

Drop a stopword file in `internal/stopwords/data/stopwords-XX.txt` (XX =
ISO-639-1). `//go:embed` compiles it in; `cfg.Language = "XX"` activates it for
extraction *and* NLP. For non-space-delimited scripts (Chinese, Japanese, Thai),
also supply a custom `Tokenizer`.

## Other common overrides

- **`Downloader`** — read from a local cache, a headless browser, or fixtures in
  tests (`Article.SetHTML` is the zero-network path).
- **`Keyworder` / `Summarizer`** — route to an LLM or a different algorithm while
  keeping the rest of the pipeline intact.
- **`URLClassifier`** — tune which links a `Source` crawl treats as articles.

## Design rule

Interfaces live in the **root package** and use only public types (`goquery`,
`Config`, strings), so anyone can implement them. The built-in implementations are
thin adapters over the pure functions in `internal/`, which keeps the algorithms
testable and the public surface small.
