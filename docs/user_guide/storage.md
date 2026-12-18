# Storing results (SQLite)

Every command that extracts articles can also save them in a SQLite database,
so that a crawl can be searched, exported and analysed later. The store uses
[GORM](https://gorm.io) with a pure-Go SQLite driver: the database is an
ordinary SQLite 3 file that any SQLite tool can open, and no C compiler is
needed.

## Saving

Pass `--db PATH` (or set `GNEWS_DB`) to `article` or `build --download`:

```console
$ export GNEWS_DB=~/news.db
$ gnews -u https://example.com/2026/12/14/story -of text > /dev/null
$ gnews build https://www.theguardian.com --download -n 50 -of text > /dev/null
```

The `db` commands read the database given by `--db` or `GNEWS_DB`, or
else `news.db` in the data directory (`~/.local/share/gnews` on Linux, see
[Files](service.md#files)), which is where `gnews server` keeps it.

Articles are keyed by URL: saving one again updates it. `build` also records the
source: its brand, description, feeds and categories.

The database holds an article's metadata only: URL, site, title,
description, authors, dates, keywords, and links to its entities, topics
and story. Its text is kept beside it as one gzipped JSON file per
article, named by the SHA-256 of its URL, in the data directory (a
database given by path keeps them in a folder beside it: `news.db` in
`news-articles`):

```text
~/.local/share/gnews/articles/<first 2 hex digits>/<other 62>.json.gz
{"url", "title", "text", "authors", "publish_date", "description",
 "language", "top_image", "keywords", "saved_at"}
```

That folder is for the default database. Any other database keeps its
texts in a folder beside it named after it (`news.db` keeps them in
`news-articles/`), so deleting an article from one database never
removes a text another database still uses.

newspaper-rs keeps the same files, so either tool's scripts can read
them. The article's HTML is not kept; with the HTTP cache on, the page
itself stays in the cache.

## Querying

```console
$ gnews db list                                   # newest 50
$ gnews db list -q "heat pump" --since 2026-12-01 --site bbc.co.uk
$ gnews db list -l de --order title -n 0 -of jsonl
$ gnews db show https://example.com/2026/12/14/story
$ gnews db stats                                  # counts by site and language, date range
$ gnews db sources
$ gnews db entities thune                         # entities whose name or alias contains "thune"
$ gnews db entities --type ORG                    # the most mentioned organisations this week
$ gnews db list --entity "PERSON:John Thune"      # articles mentioning him
$ gnews db export -of csv -o articles.csv         # everything, newspaper4k CSV columns
$ gnews db delete https://example.com/old-story
```

| Filter | Meaning |
|---|---|
| `--site HOST` | articles from this host (with or without `www.`) |
| `-l CODE` | language |
| `--since`, `--until` | publish date, `YYYY-MM-DD` |
| `-q WORDS` | title, description or keywords contain every word (case-insensitive) |
| `-e`, `--entity NAME` | mentions this named entity: a name, an alias, or `TYPE:name` (`PERSON`, `ORG`, `LOCATION`, `EVENT`, `MISC`), case and punctuation ignored |
| `-n`, `--offset` | page through results |
| `--order` | `published` (default), `saved` or `title` |

`list` prints a table by default; `export` writes `json`, `jsonl`, `csv` or
`text`, the same shapes as the article command.

## Schema

Every table and column name is one word, shared with
[newspaper-rs](https://github.com/rangertaha/gnews-rs). Databases made
before this naming are renamed in place the first time they are opened, with
their data kept. JSON output keeps the newspaper4k field names
(`canonical_link`, `meta_description`, …); only the database names are short.

`articles`: `id`, `url` (unique), `canonical`, `origin` (the page it was
found on), `site`, `title`, `authors` (JSON), `publisher`, `brand`
(`og:site_name`), `published`, `language`, `declared` (the language the page
declares), `description`, `favicon`, `image`, `thumbnail`, `more` (read-more
link), `images`, `movies`, `tags`, `keys` (meta keywords), `keywords`,
`weights` (keyword scores), `entities` (JSON, as extracted), `summary`,
`text`, `html`, `words`, `fingerprint`, `paywalled`, `read`, `starred`,
`created`, `updated`.

`publisher` is who published the article: the JSON-LD `publisher.name`, else
`og:site_name`, else the domain.

`entities`, one row per distinct named entity: `id`, `type` (`PERSON`, `ORG`,
`LOCATION`, `EVENT`, `MISC`), `key`, `name`, `title` (role or position),
`description`, `aliases` (JSON array), `meta` (JSON object, e.g.
`{"wikidata": "Q1340034"}`), `articles`, `mentions`, `first`, `last`; unique
on `(type, key)`. `key` is the name lower-cased with dots dropped and every
run of other punctuation or spacing made one space, so `U.S.` and `US` are one
entity and `Jean-Luc Picard` is `jean luc picard`. Times are RFC 3339 UTC
text. Names are cleaned before saving: leading sentence words (`But`, `And`,
`The`…), words of links and buttons (`Get`, `Logoff`), a sentence's first
word when the text writes the rest of the name on its own (`However Trump`
is `Trump`), a title inside the name (`G20 Mr Trump`) and possessive `'s`
are stripped; placeholders, lower-case names, lone `MISC` words, unknown
two-letter capitals and page furniture (`Getty Images`, `Independent
Membership`, newsletter and subscription promotions) are dropped. A byline
naming a masthead (`The Straits Times`, `DER SPIEGEL`, `Fox News Digital`) or
the article's publisher is an organisation, whatever the text made of it.
Summits, games, cups, wars, elections, festivals and awards are `EVENT`s.

`mentions`: `article`, `entity`, `count`, `role`; one row per entity an
article names. `role` is `author` for its byline (a person, or an
organisation such as a wire agency), `publisher` for who published it, and
empty for a name its text mentions.

`names`: `name`, `entity`, `type`, `weight`, `articles`; every written form
of an entity, used to resolve names to entities (below).

`topics`: `kind` (`article`, `story`, `entity`), `owner` (its id), `code`
(IPTC Media Topic), `rank`, `score`, `model`, `tagged`.

`vectors`: `kind` (`article`, `entity`, `topic`), `owner`, `code` (for a
topic), `model`, `vector` (little-endian float32s), `count`, `tagged`,
`updated`. An entity's vector is the mean of its articles' embeddings.

Other tables: `stories`, `members` (a story's articles), `feeds`, `sites`
(the news sites a server crawls), `domains` (sites `build` has discovered),
`watches`, `matches`, `runs`, `failures`, `blocks`, `hits`, `samples`,
`models`, `settings`.

### Resolving names to entities

Each name an article writes is mapped to one entity, the same way in Go and
Rust:

1. Within the article, short forms join the full name they stand for:
   "Biden" and "President Biden" join "Joe Biden", "WHO" joins "World Health
   Organization". A short form that fits two names ("Smith" with "Anna
   Smith" and "John Smith") stays apart. Titles are dropped and accents
   folded for matching.
2. The candidates are the entities that any of its forms has been used for
   (`names`), with a compatible type.
3. Each candidate scores *name weight × type factor × (0.5 + 0.5 × context)
   + 0.05 × popularity*. The name weight is 1 for a name written in full and
   0.7 for a short form. Context is the mean of what is known: how close the
   article's embedding is to the entity's, how alike their topics are, and
   how many of the article's other entities have appeared with it.
4. A lone surname ("Trump"), a person or untyped, links to the one person
   among the candidates whose full name ends in it ("Donald Trump"); with
   two such people ("Johnson") it goes on to scoring.
5. The article's name links to the best candidate when it scores at least
   0.6 and leads the next by 0.1, or when it is the same full name with the
   same type. Otherwise a new entity is made, with its surname, initials or
   acronym recorded as short forms.

Later, a short-name entity ("Starmer") is merged into the one full name it
fits ("Keir Starmer") when that is the better known; with several, once
embeddings exist, into the one whose vector is clearly its own.
Entities with different Wikidata ids never merge.

List fields are stored as JSON text, so SQLite's JSON functions work on them:

```console
$ sqlite3 ~/news.db "SELECT title FROM articles, json_each(articles.keywords) WHERE json_each.value = 'climate'"
```

## From Go

```go
import "github.com/rangertaha/gnews/store"

st, err := store.Open("news.db")
if err != nil {
	log.Fatal(err)
}
defer st.Close()

a, _ := newspaper.FetchArticle(url, nil)
if _, err := st.SaveArticle(a); err != nil {
	log.Fatal(err)
}

rows, _ := st.ListArticles(store.Query{Search: "election", Since: time.Now().AddDate(0, 0, -7), Limit: 20})
for _, r := range rows {
	fmt.Println(r.PublishDate, r.Title)
	art := r.Newspaper() // back to a *newspaper.Article
	_ = art
}

stats, _ := st.Stats()
```

`store.DB()` exposes the `*gorm.DB` for anything else.
