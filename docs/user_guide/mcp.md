# MCP server (for AI agents)

`gnews mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io)
server, so that AI agents (Claude Code, Claude Desktop, Cursor, VS Code, and
others) can read the news: extract articles, crawl sites, search the news,
model topics, and search, review and collect articles on your
[newspaper servers](service.md), and manage the news sources they crawl.

## Setup

Claude Code:

```console
$ claude mcp add newspaper -- gnews mcp
```

Claude Desktop, Cursor and other clients take a JSON entry:

```json
{
  "mcpServers": {
    "newspaper": {
      "command": "newspaper",
      "args": ["mcp"]
    }
  }
}
```

Over HTTP (streamable HTTP transport), for remote or shared use:

```console
$ gnews mcp --http localhost:8080          # endpoint http://localhost:8080/
```

| Option | Default | Meaning |
|---|---|---|
| `--http ADDR` | | serve HTTP instead of stdio |
| `--server NAME` | `NEWSPAPER_SERVER` | the default server for saving, collecting and jobs (default: the first in `client.yaml`) |
| `--client-config FILE` | `NEWSPAPER_CLIENT_CONFIG` | client configuration (default: `client.yaml` in the user config directory) |
| `--threads N` | 8 | parallel downloads per call |
| `--allow-file-urls` | off | let tools read `file://` URLs; off so a prompt cannot make the agent read local files |
| network options | | `--proxy`, `-ua`, `--cookies`, `-H`, … as for the CLI |

The extraction tools run in `gnews mcp` itself. The saved-article tools
go to the servers listed in `client.yaml`, the same file
[`gnews tui`](tui.md) reads (created on first use with the service on this
machine). A search covers every server as one list, with each article once
however many servers saved it; servers that do not answer are named in the
result's `servers_left_out` and the others still answer. `gnews server`
offers the same saved-article tools for its own database at `/mcp` (with
`mcp: true` in `service.yaml`), without the server tools.

## Tools

Every tool has a JSON Schema for its input and its output, and is annotated
as read-only or not. Arguments that break the schema are rejected before the
tool runs.

| Tool | Arguments (`?` = optional) | Returns |
|---|---|---|
| `extract_article` | `url`, `html?` (parse this instead of downloading), `language?`, `skip_nlp?`, `max_chars?` (default 20000, -1 for no limit), `include_html?`, `read_more_xpath?`, `extractor?` (`learned`, `density` or `hmm`), `max_keywords?` | title, authors, date, text, top image, keywords, summary, entities, word count, and whether it looks like a full article |
| `extract_articles` | `urls` (1–50), and the options above except `url` and `html` | one result per URL; failures are reported per URL |
| `discover_source` | `url`, `only_homepage?`, `only_in_path?`, `limit?` (default 200) | brand, description, categories, feeds, article URLs |
| `fulltext` | `html`, `language?` | body text of HTML you already have; no network |
| `find_topics` | `urls` (2–50), `topics?`, `words?` | LDA topics across the articles |
| `list_languages` | | supported language codes |
| `search_saved_articles` | `search?`, `site?`, `language?`, `since?`, `until?`, `unread_only?`, `starred_only?`, `watch?`, `entity?` (a name, an alias or `TYPE:name`), `limit?` (default 20), `server?` | saved articles, newest first, with read/starred state, the watches that matched each and the servers that have each; `servers_left_out` |
| `get_saved_article` | `url`, `max_chars?` | a saved article, without downloading it again |
| `review_article` | `url`, `read?`, `starred?` | marks it read or unread and stars or unstars it, on every server that has it |
| `search_stories` | `search?`, `entity?`, `topic?` (IPTC code; topics under it count), `watch?` (`*` for any), `since?`, `min_sources?`, `min_sites?`, `order?` (`recent`, `sources`, `rate`, `sites`), `limit?` (default 20), `server?` | stories (groups of articles about one event) with their metrics, IPTC topics and AI summary if written; `left_out` |
| `get_story` | `id`, `server?` | one story with its source articles, topics and the entities its articles mention most |
| `find_entities` | `search?` (part of a name or alias; `TYPE:part` narrows), `type?`, `since?`, `limit?` (default 20), `review?` (instead, the entities most worth checking), `server?` | named entities with their type, title, description, aliases, meta and article and mention counts; pass one as `entity` to the two search tools |
| `entities_to_review` | `type?`, `limit?` (default 20), `server?` | the same as `find_entities` with `review: true`: the entities most worth checking, with their review reasons |
| `get_entity` | `id`, `server?` | one named entity |
| `update_entity` | `id`, `name?` (the old one stays an alias), `type?`, `title?`, `description?`, `add_aliases?`, `remove_aliases?`, `meta?` (keys to set; `null` removes one), `server?` | the corrected entity; refused if another entity has the new name and type (merge them) |
| `delete_entity` | `id`, `server?` | deletes an entity that is not one and its links to articles; the articles stay |
| `merge_entities` | `keep_id`, `drop_id`, `server?` | folds a duplicate into the entity that stays: its mentions, names and aliases move over; refused when their Wikidata ids differ |
| `update_story` | `id`, `title?`, `body?` (a summary written by hand), `flagged?`, `server?` | the edited story |
| `delete_story` | `id`, `server?` | deletes a story; its articles stay and can form new stories |
| `update_article` | `url`, `read?`, `starred?`, `server?` | marks one saved article on one server |
| `delete_article` | `url`, `server?` | deletes a saved article with its text, entity links and topics |
| `list_sites` | `server?` | sites with saved articles: how many, unread, newest |
| `list_runs` | `job?`, `limit?` (default 20), `server?` | recent job runs and what each found and saved |
| `db_stats` | `server?` | counts: articles, stories, entities, sites, sources, feeds, crawl runs, failures, watches, and training pages pending, reviewed and rejected |
| `news_sites` | `url?`, `country?` (ISO code), `text?`, `limit?` (default 50, at most 500) | the known news sites (14,000+ domains, built in) with country and home page; with `url`, whether its host is one (`listed`) |
| `related_entities` | `id`, `role?` (`author`, `publisher`), `limit?` (default 20, at most 100), `server?` | the entities named with it more often than chance in its latest 500 articles: `together` (articles naming both) and `score` (together × pointwise mutual information); with `author`, the writers covering it |
| `quality_report` | `server?` | how well the saved data is extracted, without gold labels: `articles` (fields present, future dates, duplicate texts, banners), `urls` (share of downloaded links that were articles, duplicates), `entities` (names found in their article's text, junk names), `topics` (coverage, agreement with the URL's section); each figure is `{value, about}` |
| `review_queue` | `limit?` (default 10), `server?` | pages kept from crawls that wait for review, the least certain first (where the extractors disagreed) |
| `site_profile` | `site` (domain or URL), `server?` | what the server learned about a site: source record and ranking, its articles' field shares, failures by cause, feeds |
| `list_failures` | `limit?` (default 100), `server?` | URLs that could not be saved, why, and when they are retried |
| `list_servers`† | | each server's name and URL, which is the default, and whether it answers |
| `save_article`† | `url`, `skip_nlp?`, `max_chars?`, `server?` | the server downloads and saves the article and returns it |
| `collect_articles`† | `site`, `limit?`, `only_homepage?`, `server?` | the server crawls the site once and saves the new articles; waits and returns the counts |
| `list_sources`† | `status?`, `server?` | the server's news sources: status, origin, articles sent and saved, last crawl |
| `add_source`† | `url`, `name?`, `schedule?` (cron; default the server's sources schedule), `server?` | the server crawls the site from now on |
| `set_source_status`† | `domain`, `status?` (`active`, `paused`, `rejected`, `candidate`), `schedule?` (`""` for the shared one), `server?` | approves, pauses, rejects or reschedules a source |
| `remove_source`† | `domain`, `server?` | forgets a source; its saved articles stay |
| `list_feeds`† | `site?`, `status?`, `server?` | the server's feeds (RSS, Atom, JSON Feed, news sitemaps): kind, status, schedule, next check, items found |
| `add_feed`† | `url`, `schedule?` (cron; default adaptive), `server?` | the server checks the feed for new articles from now on |
| `set_feed`† | `feed` (URL or id), `status?` (`active`, `paused`), `schedule?` (`""` for the adaptive one), `server?` | pauses, resumes or reschedules a feed |
| `check_feeds`† | `server?` | the server checks the due feeds now; returns feeds checked, new items, articles saved |
| `remove_feed`† | `feed`, `server?` | forgets a feed; its saved articles stay |
| `training_status`† | `server?` | labelled and waiting pages, the body and link models' state |
| `list_training_pages`† | `labeled?`, `limit?`, `server?` | pages kept from crawls for labelling |
| `get_training_page`† | `id`, `server?` | a kept page's text blocks with the body model's scores |
| `train_body_model`† | `server?` | retrains the body model from the labels now; used only if it beats the shipped and current models on held-out labelled pages |
| `label_training_page`† | `id`, `blocks?` or `not_article?`, `labeled_by?`, `server?` | labels a page; labels train the body model |
| `list_watches`† | `server?` | the server's watches: keywords or regex, and how many articles each matched |
| `list_jobs`† | `server?` | the server's scheduled jobs, next and last run |
| `get_config`† | `server?` | the server's configuration: the file (defaults), the settings clients changed, and the result |
| `update_config`† | `set?` (path: YAML value), `reset?` (paths), `server?` | changes settings of the running server, on top of its file; checked whole first; `restart` lists those waiting for the next start |
| `run_job`† | `name`, `server?` | starts a job now |

† only in `gnews mcp`, not at the service's `/mcp`: searching is the
client's job, and the server only crawls. `server` is one of the
names in `client.yaml` (the schema lists them); without it, a search covers
every server and the other tools use the default server.

Every tool publishes a JSON Schema for its input and for its output. The input
schemas carry the constraints as well as the types: enums for `extractor`,
`provider`, `topic` and `status`, URL and date formats, the `period` pattern, list sizes and minimums.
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
| `newspaper://saved` | JSON | the 50 newest saved articles, on every server |
| `newspaper://saved/{+url}` | Markdown | a saved article, without downloading it again |

## Prompts

Prompts are ready-made tasks; clients usually offer them as slash commands.

| Prompt | Arguments | What it does |
|---|---|---|
| `summarize_article` | `url`, `length?` (sentences, default 5) | downloads the article and attaches it to the prompt, so the agent can summarize without a tool call |
| `site_digest` | `url`, `articles?` (default 8) | what a site or section is publishing now, grouped by theme |
| `research_saved` | `question` | answers from saved articles only, with citations |
| `review_entities` | `limit?` (default 20), `type?` | goes through the entities most likely to be wrong and fixes, merges, deletes or confirms those the agent can tell |
| `review_stories` | `limit?` (default 10) | checks the newest stories group one event each and have fitting titles; flags or retitles the rest |

Agents are invited, never required, to help keep entities and stories
clean. The server's instructions say so, and `find_entities` and `get_story`
results carry `next_steps` when something may need a look. Each entity in
a result has `review`: why it may be wrong (`two_types`: the name is also
saved under another type; `misc`; `short_person`: one word; `one_article`).
`find_entities` with `review: true` lists the ones most worth checking. An
entity edited by hand gets `meta.checked` and is not listed again; a type
correction also keeps the old type in `meta.type_was`.
| `catch_up` | `limit?` (default 20), `search?` | briefs the unread saved articles by theme, then marks them read and stars the ones worth coming back to |

## Example prompts

- *"What are today's top science stories? Summarise the three most important."*
- *"Read https://… and list every person quoted, with their role."*
- *"Find coverage of the port strike from the last 3 days on reuters.com and apnews.com and compare the two."*
- *"What have I saved about heat pumps this month?"*
- *"Catch me up on my unread articles."*
- *"Find today's science stories and save them on the home server."*
- *"Which news sources is the home server crawling, and which are waiting for approval?"*
