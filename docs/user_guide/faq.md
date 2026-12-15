# FAQ

## How is this different from newspaper4k?

It does the same job with the same CLI options and JSON output, and adds the
following (see [Benchmarks](benchmarks.md) for measurements):

- a single static binary, with no Python, lxml or NLTK data;
- 12–68× faster per article, with about half the memory;
- batches keep going past failed URLs;
- JSON-LD metadata, bodies split across sibling blocks, stricter authors;
- Chinese, Japanese and Thai segmentation without extra packages;
- legacy encodings declared only in `<meta charset>` (windows-1251,
  Shift_JIS, GBK, …) are decoded, and undeclared languages are detected;
- SQLite storage, an MCP server for AI agents, LDA topics, named entities, an
  HMM body extractor.

## Can I use it from Python or another language?

Call the CLI and read its JSON (`-of json` or `-of jsonl`). The output matches
newspaper4k's `Article.to_json()`, so code written for one reads the other.

## Why does a site return 403, or "no article content"?

It is almost always bot protection or a JavaScript-only page. See
[Known issues](known_issues.md).

## Why doesn't it pretend to be a browser?

Bot-protection services check much more than the User-Agent, and a browser
User-Agent sent without a browser's other headers tends to be challenged
sooner. An honest `newspaper/<version>` works on more sites. You can still set
any User-Agent with `-ua`.

## Does it respect robots.txt?

Crawls (`build`, sources) do. Downloading a URL you give it explicitly does
not consult robots.txt, as with newspaper4k and with browsers. See
[Advanced](advanced.md#robotstxt-and-politeness).

## How do I get only new articles from a site each day?

`newspaper build SITE --memoize --download`, or `Config.MemoizeArticles` in
Go. See [Caching](advanced.md#caching).

## How do I keep everything I've extracted?

Add `--db news.db`. See [Storage](storage.md).

## How do I use it with Claude or another agent?

`claude mcp add newspaper -- newspaper mcp`. See [MCP server](mcp.md).

## The extracted text includes junk, or misses paragraphs

Try `--extractor hmm`. If that doesn't help, please open an issue with the URL;
better still, add the page as a fixture to `e2e/compare/testdata` with a gold
selector, so it stays fixed.

## Which license?

MIT.
