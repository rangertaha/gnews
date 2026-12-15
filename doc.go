// SPDX-License-Identifier: MIT

// Package newspaper is a Go implementation of Python's newspaper4k library
// (the successor of newspaper3k): a toolkit for downloading web pages and
// extracting the *article* from the surrounding clutter (navigation, ads,
// comments, sidebars, footers).
//
// # What problem does this solve?
//
// A news web page is mostly NOT the article. A typical page is 95% template
// (menus, related-links, newsletter prompts, social buttons, legal boilerplate)
// and 5% the story you actually want. "Article extraction" is the art of
// throwing away the 95% and keeping the 5%, plus the structured metadata that
// describes it (title, author, publish date, lead image, and so on).
//
// newspaper3k popularised a pragmatic pipeline for doing this, and newspaper4k
// maintains it. This package reproduces that pipeline in idiomatic Go, with the
// same JSON output and CLI options. If you have never seen newspaper, here is
// the whole mental model in four steps:
//
//	a := newspaper.NewArticle("https://example.com/story")
//	a.Download()  // 1. fetch the raw HTML over HTTP
//	a.Parse()     // 2. turn HTML into structured fields (title, text, author…)
//	a.NLP()       // 3. (optional) derive keywords + a summary from the text
//	fmt.Println(a.Text)
//
// The same three verbs (Download, Parse, NLP) are the spine of the original
// library, and we keep them so prior knowledge transfers directly.
//
// # The pipeline, stage by stage
//
//  1. DOWNLOAD (network.go): an HTTP GET (via Colly) with redirects, proxy,
//     cookies and a timeout. The only output is the raw HTML string. Kept deliberately
//     separate from parsing so you can also feed in HTML you already have
//     (see Article.SetHTML) without touching the network.
//
//  2. PARSE (article.go + internal/extractors): the raw HTML is loaded into a
//     DOM (we use goquery, Go's jQuery-like wrapper over golang.org/x/net/html).
//     A series of focused "extractors" then each pull one kind of information
//     out of that DOM:
//
//     - metadata: title, authors, publish date, meta description/keywords,
//     canonical URL, language, favicon, OpenGraph tags and JSON-LD.
//     - content:  the main article body. This is the hard part and uses a
//     text-density heuristic (internal/extractors/density.go) or an optional
//     train-free HMM (internal/extractors/hmm.go).
//     - media:    the lead ("top") image and embedded videos.
//
//  3. NLP (internal/nlp): with clean article text in hand, we compute keywords
//     (most significant non-stopword terms) and an extractive summary (the few
//     sentences that best represent the whole). This stage is intentionally
//     optional and dependency-light: it is classic frequency analysis, not a
//     neural model.
//
// # Why is everything driven by "stopwords"?
//
// Stopwords are the ultra-common words of a language ("the", "is", "and").
// newspaper3k uses them as a cheap, language-agnostic signal in two places:
//
//   - Extraction: real prose is dense with stopwords; navigation menus and link
//     lists are not. Counting stopwords per DOM node is therefore a surprisingly
//     good proxy for "this node contains a paragraph of an article."
//   - NLP: keywords are interesting precisely because they are NOT stopwords, so
//     we filter stopwords out before ranking term frequency.
//
// Because the stopword list is per-language, swapping the language swaps the
// whole behaviour, which is how one extractor handles dozens of languages.
// See internal/stopwords.
//
// # Sources: crawling a whole site, not just one article
//
// Beyond single articles, newspaper3k can point at a news *site* and discover
// its sections and article links. That lives in source.go (the Source type),
// built on category detection and RSS/Atom feed parsing. GoogleNewsSource
// (gnews.go) finds articles through Google News instead.
//
// # Convenience functions
//
// FetchArticle and ParseArticle cover the common single-article cases,
// FetchArticles and BuildSources work on many URLs in parallel, and Fulltext
// extracts body text from HTML with no network access. Results can be stored in
// SQLite with the store package.
//
// # Package layout (a map for the reader)
//
//	newspaper/                 (this package, the public API)
//	  doc.go                   you are here
//	  config.go                Config: timeouts, user-agent, language, limits
//	  network.go               HTTP fetching
//	  article.go               Article: the Download/Parse/NLP orchestration
//	  source.go                Source: site-level crawling & feed discovery
//	  memo.go                  remembering article URLs between builds
//	  gnews.go                 Google News search and URL decoding
//	  api.go                   FetchArticle, Fulltext, PopularURLs, Hot, …
//	store/                     SQLite storage (GORM)
//	internal/extractors/       pure DOM-in, data-out extraction functions
//	internal/stopwords/        embedded per-language stopword sets + tokenizer
//	internal/nlp/              keyword & summary algorithms
//	internal/urls/             URL classification helpers (is this an article?)
//	internal/topics/           LDA topic modeling
//	cmd/newspaper/             the CLI and MCP server
//	e2e/compare/               side-by-side benchmark against newspaper4k
//
// The internal/ packages are pure and side-effect free where possible: they
// take a DOM or a string and return data. All the stateful orchestration lives
// in the root package. That separation is what makes the library easy to test
// (feed fixtures, no network) and easy to extend (add an extractor without
// touching the pipeline).
package newspaper
