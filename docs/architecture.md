# Architecture

## The three verbs

newspaper3k organises everything around three operations, and so do we:

```
            ┌──────────┐      ┌────────┐      ┌──────┐
  URL ────▶ │ Download │ ───▶ │ Parse  │ ───▶ │ NLP  │ ───▶ fields
            └──────────┘      └────────┘      └──────┘
             raw HTML          structured       keywords
                               fields           + summary
```

- **Download** is the *only* networked stage. It does one thing: turn a URL into
  a raw HTML string. Keeping it isolated means every later stage can be tested
  offline by feeding in fixture HTML (`Article.SetHTML`).
- **Parse** turns HTML into structured fields by running a series of focused
  *extractors* over a DOM.
- **NLP** is optional and works purely on the already-extracted text.

`Article.Build()` is just sugar for "Download then Parse then NLP".

## Why this shape?

The design goal is **separation of concerns so the hard parts stay testable and
swappable**:

- Network code never touches parsing logic.
- Each extractor (title, author, date, content, image) is an independent
  function: DOM in, value out. No shared mutable state, no ordering surprises.
- The orchestration (the stateful `Article`) lives in the root package; the
  algorithms live in `internal/` and are pure where possible.

That is what lets you, say, replace the content-scoring heuristic without
understanding the HTTP layer, or add a language by dropping in a text file.

## Package map

```
newspaper/                  ← public API (the root package)
├── doc.go                  ← annotated overview (start here in code)
├── config.go               ← Config: timeouts, user-agent, language, limits
├── network.go              ← HTTP fetching (the Download stage)
├── article.go              ← Article type: Download/Parse/NLP orchestration
├── source.go               ← Source type: site-level crawling & feeds
│
├── internal/extractors/    ← DOM-in, data-out extraction functions
│   ├── content.go          ← the text-density body algorithm
│   ├── metadata.go         ← title, authors, date, meta tags, canonical
│   └── media.go            ← top image / videos
├── internal/stopwords/     ← embedded per-language word sets + tokenizer
├── internal/nlp/           ← keyword & summary algorithms
├── internal/urls/          ← URL classification (is a link an article?)
│
└── cmd/newspaper/          ← the CLI (urfave/cli subcommands)
```

## Data flow inside Parse

```
raw HTML ─▶ goquery.Document (the DOM)
                │
                ├─▶ metadata extractor ─▶ Title, Authors, PublishDate, Meta…
                ├─▶ content extractor  ─▶ top node ─▶ cleaned Text
                └─▶ media extractor    ─▶ TopImage, Images, Movies
```

The content extractor is the centrepiece and depends on the stopword set chosen
by `Config.Language`. See [extraction.md](./extraction.md).

## Why `internal/`?

The `internal/` packages are implementation detail. Putting them under
`internal/` means external code cannot import them directly — callers depend
only on the stable root-package API (`Article`, `Source`, `Config`). We are free
to refactor the algorithms without breaking anyone.
