# Storing results (SQLite)

Every command that extracts articles can also save them in a SQLite database,
so that a crawl can be searched, exported and analysed later. The store uses
[GORM](https://gorm.io) with a pure-Go SQLite driver: the database is an
ordinary SQLite 3 file that any SQLite tool can open, and no C compiler is
needed.

## Saving

Pass `--db PATH` (or set `NEWSPAPER_DB`) to `article`, `build --download`,
`gnews --download` or `mcp`:

```console
$ export NEWSPAPER_DB=~/news.db
$ newspaper -u https://example.com/2026/12/14/story -of text > /dev/null
$ newspaper build https://www.theguardian.com --download -n 50 -of text > /dev/null
$ newspaper gnews --topic SCIENCE --download > /dev/null
```

The `db` commands read the database given by `--db` or `NEWSPAPER_DB`, or
else `news.db` in the data directory (`~/.local/share/newspaper` on Linux, see
[Files](service.md#files)), which is where `newspaper serve` keeps it.

Articles are keyed by URL: saving one again updates it. `build` also records the
source: its brand, description, feeds and categories.

## Querying

```console
$ newspaper db list                                   # newest 50
$ newspaper db list -q "heat pump" --since 2026-12-01 --site bbc.co.uk
$ newspaper db list -l de --order title -n 0 -of jsonl
$ newspaper db show https://example.com/2026/12/14/story
$ newspaper db show https://example.com/2026/12/14/story --html   # the article HTML
$ newspaper db stats                                  # counts by site and language, date range
$ newspaper db sources
$ newspaper db export -of csv -o articles.csv         # everything, newspaper4k CSV columns
$ newspaper db delete https://example.com/old-story
```

| Filter | Meaning |
|---|---|
| `--site HOST` | articles from this host (with or without `www.`) |
| `-l CODE` | language |
| `--since`, `--until` | publish date, `YYYY-MM-DD` |
| `-q WORDS` | title or text contains every word (case-insensitive) |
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
