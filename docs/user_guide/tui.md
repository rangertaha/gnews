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

**Servers** (`3`, or `:servers`) lists the servers in `client.yaml` with their address and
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
- Articles added with `a`, `:find` or `R` are saved on the first server in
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

`^w w` (or `tab`) moves between the table and the pane, `l` and `h` into and out of it. With the table focused and the
pane open, moving through the rows previews each article in the pane without
marking it read; `n` and `N` in the pane go to the next or previous article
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
| `:find WORDS` | search the news here, with the provider in `client.yaml`, and send the first 30 results to the server to save |
| `R` | build the current article's site (or, in Sites, the selected site) and save the articles not saved yet |

The search runs in the reader; the server does the downloading, under its own
rules: robots.txt, retries and the per-site rate limit. The sites of the
articles added with `a` and `:find` become the server's news sources, which it
then crawls on its schedule (see [News sources](service.md#news-sources)).

## Keys

The keys follow Vim and Neovim: `hjkl` to move, two-key sequences such as
`gg`, `dd` and `yy`, `ctrl+w` to move between the table and the pane, and a
`:` command line. A pending first key shows at the bottom right, as with
Vim's `showcmd`; an unknown sequence does nothing. `^d` means `ctrl+d`.

| Key | Action |
|---|---|
| `1` `2` `3`, `gt` `gT` | articles / sites / servers; next / previous screen |
| `j` `k` `↓` `↑` | move in the table (the open pane follows), or scroll the pane |
| `^d` `^u` | half a page down / up |
| `^f` `^b`, `space` `b` | a page down / up |
| `^e` `^y` | scroll a line, keeping the selection on screen |
| `gg` `G` | first / last row, or top / bottom of the pane |
| `H` `M` `L` | top / middle / bottom row on the screen |
| `n` `N` | next / previous article (in the pane, read it) |
| `l`, `enter`, click | read in the pane |
| `h` | from the pane back to the table; on Sites and Servers, back to the articles |
| `^w h` `^w l` `^w w`, `^h` `^l` | to the table / to the pane / to the other one |
| `i` | show or hide the summary, keywords and entities in the pane |
| `s` | star or unstar |
| `m` | mark read or unread |
| `o` | open in the browser |
| `yy` | copy the link (OSC 52: works over SSH in most terminals) |
| `dd` | delete |
| `R` | refresh the article's site (on Sites, the selected site) |
| `a` | add an article by URL |
| `/` | search |
| `u` `*` | only unread / only starred |
| `r` | reload |
| `z` | summary mode |
| `esc` | close the pane, then clear the filters |
| `:` | command line (below) |
| `?`, `F1` | help; on a narrow screen it scrolls with `j` `k` `^d` `^u` |
| `q` | close the pane, or quit |
| `^c` | quit |

The mouse wheel scrolls whichever side it is over.

### Commands

| Command | Action |
|---|---|
| `:q`, `:qa`, `:x` | quit |
| `:42` | go to row 42 |
| `:e URL`, `:open URL` | download an article, save it and open it |
| `:find WORDS`, `:f WORDS` | search the news and save the first 30 results |
| `:s WORDS`, `:search WORDS` | search, as `/` |
| `:noh`, `:clear` | clear the search and filters |
| `:unread`, `:starred` | only unread / only starred, toggled |
| `:watch NAME`, `:w NAME` | only the articles a server watch matched; `:watch` alone clears it |
| `:server NAME`, `:server all` | read from a server, or from all of them; `:server` alone opens Servers |
| `:articles`, `:sites`, `:servers` | show a screen |
| `:set summary`, `:set nosummary` | summary mode on / off |
| `:set info`, `:set noinfo` | the pane's summary, keywords and entities on / off |
| `:r`, `:e!` | reload |
| `:h`, `:help` | help |
