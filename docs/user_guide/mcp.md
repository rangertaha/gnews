# MCP server (for AI agents)

`newspaper mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io)
server, so that AI agents (Claude Code, Claude Desktop, Cursor, VS Code, and
others) can read the news: extract articles, crawl sites, search Google News,
model topics, and search what they have already read.

## Setup

Claude Code:

```console
$ claude mcp add newspaper -- newspaper mcp --db ~/news.db
```

Claude Desktop, Cursor and other clients take a JSON entry:

```json
{
  "mcpServers": {
    "newspaper": {
      "command": "newspaper",
      "args": ["mcp", "--db", "/home/me/news.db"]
    }
  }
}
```

Over HTTP (streamable HTTP transport), for remote or shared use:

```console
$ newspaper mcp --http localhost:8080          # endpoint http://localhost:8080/
```

| Option | Default | Meaning |
|---|---|---|
| `--http ADDR` | | serve HTTP instead of stdio |
| `--db PATH` | `NEWSPAPER_DB` | save every extracted article, and enable the search tools |
| `--threads N` | 8 | parallel downloads per call |
| `--allow-file-urls` | off | let tools read `file://` URLs; off so a prompt cannot make the agent read local files |
| network options | | `--proxy`, `-ua`, `--cookies`, `-H`, … as for the CLI |

## Tools

All tools are read-only (they fetch public pages and change nothing remote).

| Tool | Arguments (`?` = optional) | Returns |
|---|---|---|
| `extract_article` | `url`, `html?` (parse this instead of downloading), `language?`, `skip_nlp?`, `max_chars?` (default 20000, -1 for no limit), `include_html?`, `read_more_xpath?`, `extractor?` (`density` or `hmm`), `max_keywords?` | title, authors, date, text, top image, keywords, summary, entities, word count, and whether it looks like a full article |
| `extract_articles` | `urls` (1–50), and the options above except `url` and `html` | one result per URL; failures are reported per URL |
| `discover_source` | `url`, `only_homepage?`, `only_in_path?`, `limit?` (default 200) | brand, description, categories, feeds, article URLs |
| `search_google_news` | `keyword?`, `topic?`, `location?`, `site?`, `country?`, `language?`, `period?`, `start_date?`, `end_date?`, `max_results?`, `exclude_websites?` | titles, publishers, dates, decoded article URLs |
| `fulltext` | `html`, `language?` | body text of HTML you already have; no network |
| `find_topics` | `urls` (2–50), `topics?`, `words?` | LDA topics across the articles |
| `list_languages` | | supported language codes |
| `search_saved_articles`* | `search?`, `site?`, `language?`, `since?`, `until?`, `limit?` | saved articles, newest first |
| `get_saved_article`* | `url`, `max_chars?` | a saved article, without downloading it again |

\* only with `--db`.

Results are structured (`structuredContent`) and also returned as JSON text.
Long article texts are cut at `max_chars` and flagged with `text_truncated: true`,
to keep agents within their context budget.

## Example prompts

- *"What are today's top science stories? Summarise the three most important."*
- *"Read https://… and list every person quoted, with their role."*
- *"Find coverage of the port strike from the last 3 days on reuters.com and apnews.com and compare the two."*
- *"What have I saved about heat pumps this month?"*
