# FAQ

## How is this different from newspaper4k?

It does the same job with the same CLI options and JSON output, and adds the
following (see [Benchmarks](benchmarks.md) for measurements):

- a single static binary, with no Python, lxml or NLTK data;
- 9–73× faster per article, with about half the memory;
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

## Which User-Agent does it send?

A browser's, picked at random for each site and kept for it (from current desktop browsers; `legacy` picks from the older browser strings of [uagent](https://github.com/rangertaha/uagent) instead),
robots.txt requests included. A site that answers 403 to it is asked once more
under the library's own name, which some bot protection lets through, and
gets that name from then on if it works. To send the library's own name instead, use `-ua named` (`user_agent: named` in the
service); any other value is sent as given. Bot-protection services check
much more than the User-Agent, so neither choice gets past them.

## Does it respect robots.txt?

Not by default: crawls read robots.txt for the sitemaps it lists, to find
articles, but don't obey its rules. `--obey-robots` (`obey_robots: true` in
the service, `cfg.IgnoreRobotsTxt = false` in Go) turns the rules on. In the EU, robots.txt is a machine-readable opt-out from text and data
mining (Directive 2019/790, article 4): where that applies, you are
responsible for honouring it, for example with `--obey-robots`. See
[Advanced](advanced.md#robotstxt-and-politeness).

## How do I get only new articles from a site each day?

`gnews build SITE --memoize --download`, or `Config.MemoizeArticles` in
Go. See [Caching](advanced.md#caching).

## How do I keep everything I've extracted?

Add `--db news.db`. See [Storage](storage.md).

## How do I use it with Claude or another agent?

`claude mcp add newspaper -- gnews mcp`. See [MCP server](mcp.md).

## The extracted text includes junk, or misses paragraphs

Try `--extractor hmm`. If that doesn't help, please open an issue with the URL;
better still, add the page as a fixture to `e2e/compare/testdata` with a gold
selector, so it stays fixed.

## Which license?

MIT.
