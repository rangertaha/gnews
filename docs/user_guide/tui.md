# Terminal reader

`newspaper tui` is a reader for saved articles in the terminal. The articles
are a table that keeps loading as you scroll; selecting a row slides a reading
pane in from the right, with the text, summary, keywords and named entities.
Star articles, mark them read, and add new ones without leaving the shell.

```console
$ newspaper tui                      # the running service, else news.db in the data directory
$ newspaper tui --db ~/news.db       # a database, without the service
$ newspaper tui --server home         # a server named in client.yaml
```

![The article table](../_static/tui-table.svg)

![Reading an article in the pane beside the table](../_static/tui-pane.svg)

The reader reads from the servers listed in `client.yaml` in your config
directory (`~/.config/newspaper/client.yaml`), through the
[Go client](service.md#go-client). The file is created on first run with one
server, `local`: the [`newspaper serve`](service.md) on this machine, over
its socket. Add others, on other machines, by URL:

```yaml
servers:
  - name: local
    url: local
  - name: home
    url: http://nas.lan:8080
```

The first server is the default; `--server NAME` (or `$NEWSPAPER_SERVER`)
picks another, and also takes a URL or `unix:PATH`. When the default server
does not answer, or with `--db`, the reader opens the database itself:
`news.db` in the data directory (see [Files](service.md#files)). The status
bar shows which.

## Screens

**Articles** is a table of the saved articles, newest first: a mark (`●`
unread, `★` starred), the date, the site, the title and the word count. It
loads a hundred rows at a time and fetches the next hundred before you reach
the end, so scrolling does not stop. The line above the columns shows the
selected row and the total, e.g. `3/1250`.

**The reading pane** slides in from the right when you press `enter` or click
a row. It shows the title, site, date, authors and word count, then the text
wrapped to the pane, then the summary, keywords, named entities and the link
(`i` hides them). On a terminal at least 100 columns wide the pane takes three
fifths of the screen and the table stays beside it with fewer columns; on a
narrower one the pane covers the table. Opening an article marks it read.

`tab` moves between the table and the pane. With the table focused and the
pane open, moving through the rows previews each article in the pane without
marking it read; `n` and `p` in the pane go to the next or previous article
and mark it read. `esc` slides the pane away.

**Sites** lists each site with its number of articles, how many are unread,
and its newest article. `enter` lists that site's articles; `R` collects new
ones from it.

**Summary mode** (`z`) is for skimming: the table shows each article's summary
under its title, and the pane shows only the summary.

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
per-site rate limit. Connected to the service, the service does the
downloading.

## Keys

| Key | Action |
|---|---|
| `1` `2` | articles / sites |
| `j` `k` `↑` `↓` | move in the table (the open pane follows), or scroll the pane |
| `space` `b` | page down / up |
| `g` `G` | first / last |
| `enter`, click | read in the pane |
| `tab` | between the table and the pane |
| `n` `p` | next / previous article, in the pane |
| `i` | show or hide the summary, keywords and entities in the pane |
| `s` | star or unstar |
| `m` | mark read or unread |
| `o` | open in the browser |
| `y` | copy the link (OSC 52: works over SSH in most terminals) |
| `d` `d` | delete |
| `/` | search |
| `u` `*` | only unread / only starred |
| `r` | reload |
| `z` | summary mode |
| `esc` | close the pane, then clear the filters |
| `?` | help |
| `q` | close the pane, or quit |
| `ctrl+c` | quit |

The mouse wheel scrolls whichever side it is over.
