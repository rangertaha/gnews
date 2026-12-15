# Terminal reader

`newspaper tui` is a reader for saved articles in the terminal. Browse and
search the articles in a database, read them with their keywords, summary and
named entities beside the text, star them and mark them read, and add new
ones without leaving the shell.

```console
$ newspaper tui                      # news.db in the data directory
$ newspaper tui --db ~/news.db
$ newspaper tui --api http://localhost:8080 --token "$NEWSPAPER_API_TOKEN"
```

![The article list](../_static/tui-list.svg)

![Reading an article, with the side panel](../_static/tui-reader.svg)

Without `--db` it opens `news.db` in the data directory, the same database
that [`newspaper serve`](service.md) and the `db` commands use (see
[Files](service.md#files)), and creates it if it is missing. With `--api` it
reads from a running `newspaper serve` over its HTTP API instead, so you can
read on one machine what a server collects on another.

## Screens

**Articles** lists the saved articles, newest first: a mark (`●` unread, `★`
starred), the date, the site, the title and the word count. More load as you
scroll.

**Reader** shows the title, site, date, authors and word count, then the text
wrapped to the terminal. The side panel (`i`) has the summary, keywords and
named entities, grouped by type, and the link. Opening an article marks it
read.

**Sites** lists each site with its number of articles, how many are unread,
and its newest article. `enter` lists that site's articles; `R` collects new
ones from it.

**Summary mode** (`z`) is for skimming: the list shows each article's summary
under its title, and the reader shows only the summary.

## Searching

`/` opens the search line. Words must all appear in the title or text; the
`site:`, `lang:` and `since:` terms filter as `db list` does:

```text
/ heat pumps site:bbc.co.uk lang:en since:2026-12-01
```

`u` lists only unread articles and `*` only starred ones. `esc` clears every
filter.

## Adding articles

| Key | Action |
|---|---|
| `a` | download an article by URL, save it and open it |
| `N` | search Google News and save the first 30 results |
| `R` | build the current article's site (or, in Sites, the selected site) and save the articles not saved yet |

Downloads follow the same rules as the service: robots.txt, retries and the
per-site rate limit. With `--api`, the service does the downloading.

## Keys

| Key | Action |
|---|---|
| `1` `2` | articles / sites |
| `j` `k` `↑` `↓` | move, or scroll in the reader |
| `space` `b` | page down / up |
| `g` `G` | first / last |
| `enter` | read |
| `n` `p` | next / previous article, in the reader |
| `i` `tab` | show or hide the side panel |
| `s` | star or unstar |
| `m` | mark read or unread |
| `o` | open in the browser |
| `y` | copy the link (OSC 52: works over SSH in most terminals) |
| `d` `d` | delete |
| `/` | search |
| `u` `*` | only unread / only starred |
| `r` | reload |
| `z` | summary mode |
| `esc` | back, or clear the filters |
| `?` | help |
| `q` `ctrl+c` | quit |

The mouse wheel scrolls the list and the reader.
