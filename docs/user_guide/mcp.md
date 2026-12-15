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

Every tool publishes a JSON Schema for its input and for its output. The input
schemas carry the constraints as well as the types: enums for `extractor` and
`topic`, URL and date formats, the `period` pattern, list sizes and minimums.
The server checks arguments against them before running a tool, and a bad call
returns a tool error that starts with `validating "arguments"` and names the
problem, so the agent can correct itself.

Results are structured (`structuredContent`, matching the output schema) and
also returned as JSON text for clients that do not read structured content.
Long article texts are cut at `max_chars` and flagged with `text_truncated: true`,
to keep agents within their context budget.

## Resources

Resources are context an agent or its user can attach without a tool call.

| URI | Type | Content |
|---|---|---|
| `newspaper://languages` | JSON | supported language codes |
| `newspaper://article/{+url}` | Markdown | the article at `url`, downloaded and extracted: title, site, byline, date, summary, keywords and text, e.g. `newspaper://article/https://example.com/story` |
| `newspaper://saved`* | JSON | the 50 most recently saved articles |
| `newspaper://saved/{+url}`* | Markdown | a saved article, without downloading it again |

\* only with `--db`.

## Prompts

Prompts are ready-made tasks; clients usually offer them as slash commands.

| Prompt | Arguments | What it does |
|---|---|---|
| `summarize_article` | `url`, `length?` (sentences, default 5) | downloads the article and attaches it to the prompt, so the agent can summarize without a tool call |
| `news_briefing` | `subject` (keywords or a topic such as `TECHNOLOGY`), `articles?` (default 5), `period?` (default `7d`) | searches Google News, reads the articles and writes a briefing with sources |
| `compare_coverage` | `story`, `publishers?` (default 4) | compares how different publishers report the same story |
| `site_digest` | `url`, `articles?` (default 8) | what a site or section is publishing now, grouped by theme |
| `research_saved`* | `question` | answers from saved articles only, with citations |

\* only with `--db`.

## Example prompts

- *"What are today's top science stories? Summarise the three most important."*
- *"Read https://… and list every person quoted, with their role."*
- *"Find coverage of the port strike from the last 3 days on reuters.com and apnews.com and compare the two."*
- *"What have I saved about heat pumps this month?"*
