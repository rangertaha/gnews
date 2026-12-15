# Terminal reader

`newspaper tui` is a reader for saved articles in the terminal. The articles
are a table that keeps loading as you scroll; selecting a row slides a reading
pane in from the right, with the text, summary, keywords and named entities.
Star articles, mark them read, and add new ones without leaving the shell.

```console
$ newspaper tui                      # the first server in client.yaml
$ newspaper tui --server home         # a server named in client.yaml
$ newspaper tui --server '*'          # every server, as one list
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
does not answer, the reader moves to the first one that does and says so; when
none answers it exits with each server's error. The reader always goes
through a server: to read a database file, run `newspaper serve --db FILE`.
The top right corner shows the server in use.

## Servers

**Servers** (`3`) lists the servers in `client.yaml` with their address and
whether they answer, and how fast. `enter` (or a click) reads from the
selected one. The first row, **All servers**, reads them all as one list:

- The articles are merged in the table's order, loading each server's pages
  as you scroll. A server that does not answer is left out, and the others
  carry on.
- An article saved on more than one server is listed once. Two copies are
  the same article when their canonical URLs match, ignoring the scheme,
  `www.`, the fragment, a trailing slash and tracking parameters such as
  `utm_source`; or when their headlines match, ignoring case and punctuation,
  and they were published within two days of each other. Headlines shorter
  than four words are not compared. The fullest copy, the one with the most
  words, is the one shown.
- Starring, marking read and deleting act on every copy. An article is
  shown read, or starred, when any copy is.
- Articles added with `a`, `N` or `R` are saved on the first server in
  `client.yaml`.
- Totals are estimates (the servers' totals less the duplicates found so
  far) until the end of the list has loaded.

The same view is in the [Go client](service.md#go-client) as `client.Pool`.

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

The server does the downloading, under its own rules: robots.txt, retries
and the per-site rate limit.

## Keys

| Key | Action |
|---|---|
| `1` `2` `3` | articles / sites / servers |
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
