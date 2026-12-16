# Storing results (SQLite)

Every command that extracts articles can also save them in a SQLite database,
so that a crawl can be searched, exported and analysed later. The store uses
[GORM](https://gorm.io) with a pure-Go SQLite driver: the database is an
ordinary SQLite 3 file that any SQLite tool can open, and no C compiler is
needed.

## Saving

Pass `--db PATH` (or set `NEWSPAPER_DB`) to `article`, `build --download`,
or `search --download`:

```console
$ export NEWSPAPER_DB=~/news.db
$ news -u https://example.com/2026/12/14/story -of text > /dev/null
$ news build https://www.theguardian.com --download -n 50 -of text > /dev/null
$ news search --topic SCIENCE --download > /dev/null
```

The `db` commands read the database given by `--db` or `NEWSPAPER_DB`, or
else `news.db` in the data directory (`~/.local/share/newspaper` on Linux, see
[Files](service.md#files)), which is where `news serve` keeps it.

Articles are keyed by URL: saving one again updates it. `build` also records the
source: its brand, description, feeds and categories.

## Querying

```console
$ news db list                                   # newest 50
$ news db list -q "heat pump" --since 2026-12-01 --site bbc.co.uk
$ news db list -l de --order title -n 0 -of jsonl
$ news db show https://example.com/2026/12/14/story
$ news db show https://example.com/2026/12/14/story --html   # the article HTML
$ news db stats                                  # counts by site and language, date range
$ news db sources
$ news db entities thune                         # entities whose name or alias contains "thune"
$ news db entities --type ORG                    # the most mentioned organisations this week
$ news db list --entity "PERSON:John Thune"      # articles mentioning him
$ news db export -of csv -o articles.csv         # everything, newspaper4k CSV columns
$ news db delete https://example.com/old-story
```

| Filter | Meaning |
|---|---|
| `--site HOST` | articles from this host (with or without `www.`) |
| `-l CODE` | language |
| `--since`, `--until` | publish date, `YYYY-MM-DD` |
| `-q WORDS` | title or text contains every word (case-insensitive) |
| `-e`, `--entity NAME` | mentions this named entity: a name, an alias, or `TYPE:name` (`PERSON`, `ORG`, `LOCATION`, `MISC`), case and punctuation ignored |
| `-n`, `--offset` | page through results |
| `--order` | `published` (default), `saved` or `title` |

`list` prints a table by default; `export` writes `json`, `jsonl`, `csv` or
`text`, the same shapes as the article command.

## Schema

`articles`: `id`, `url` (unique), `canonical_url`, `source_url`, `title`,
`authors` (JSON), `publish_date`, `language`, `meta_description`,
`meta_keywords`, `tags`, `site_name`, `favicon`, `top_image`, `meta_img`,
`images`, `movies`, `text`, `article_html`, `keywords`, `keyword_scores`,
`summary`, `entities`, `word_count`, `fingerprint`, `created_at`, `updated_at`.

`sources`: `id`, `url` (unique), `domain`, `brand`, `description`, `favicon`,
`logo_url`, `categories`, `feeds`, `article_count`, timestamps.

`entities` (one row per distinct named entity, the same schema
[newspaper-rs](https://github.com/rangertaha/newspaper-rs) uses): `id`, `type`
(`PERSON`, `ORG`, `LOCATION`, `MISC`), `key`, `name`, `title` (role or
position), `description`, `aliases` (JSON array), `meta` (JSON object),
`articles`, `mentions`, `first_seen`, `last_seen`; unique on `(type, key)`.
`key` is the name lower-cased with dots dropped and every run of other
punctuation or spacing made one space, so `U.S.` and `US` are one entity and
`Jean-Luc Picard` is `jean luc picard`. Times are RFC 3339 UTC text, e.g.
`2026-12-16T05:40:12Z`. Names are cleaned before saving: leading sentence
words (`But`, `And`, `The`…) and possessive `'s` are stripped; placeholders,
lower-case names and lone `MISC` words are dropped.

`article_entities`: `article_id`, `entity_id`, `mentions`; one row per
entity an article mentions.

List fields are stored as JSON text, so SQLite's JSON functions work on them:

```console
$ sqlite3 ~/news.db "SELECT title FROM articles, json_each(articles.keywords) WHERE json_each.value = 'climate'"
```

## From Go

```go
import "github.com/rangertaha/newspaper/store"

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
