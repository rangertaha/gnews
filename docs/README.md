# Documentation

Teaching-oriented documentation for the `newspaper` library and CLI — a Go port
of Python's [newspaper3k](https://github.com/codelucas/newspaper).

Read these in order if you are new to article extraction:

1. **[Architecture](./architecture.md)** — the big picture: the three-verb
   pipeline (Download → Parse → NLP) and how the packages fit together.
2. **[Stopwords](./stopwords.md)** — why the boring words of a language are the
   secret engine behind both extraction and NLP.
3. **[Content extraction](./extraction.md)** — a step-by-step walkthrough of the
   text-density algorithm that finds the article body inside a noisy page.
4. **[Metadata extraction](./metadata.md)** — how title, authors, publish date,
   and the lead image are recovered.
5. **[NLP](./nlp.md)** — frequency-based keywords and extractive summaries.
6. **[Source crawling](./sources.md)** — pointing at a whole site to discover
   sections, feeds, and article links.
7. **[CLI usage](./cli.md)** — the `newspaper` command.
8. **[Extending the library](./extending.md)** — add a language, swap an
   extractor, or change the scoring.

## The one-paragraph version

A news page is ~95% template and ~5% article. This library keeps the 5%. It
downloads the HTML, loads it into a DOM, and runs small focused *extractors*
that each recover one thing (title, author, date, body text, image). The body
extractor works by counting **stopwords** per DOM node — prose is dense with
them, boilerplate is not — and bubbling those scores up to find the container
that holds the story. With clean text in hand, an optional NLP stage computes
keywords and a summary. Everything but the initial download is pure and offline,
so it is easy to test and extend.
