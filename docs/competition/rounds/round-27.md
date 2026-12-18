# Round 27

2026-12-18 03:19–03:56 UTC (37 minutes). Go [`02820d3`](https://github.com/rangertaha/gnews/commit/02820d3), Rust `de5c3ed`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 21,002 | 5,803 |
| Sites with articles | 1,446 | 522 |
| Sites crawled | 14,338 | 14,344 |
| Crawls without error | 10,294 | 11,706 |
| Crawls that failed | 4,044 | 2,638 |
| Peak memory (MB) | 3,157 | 3,855 |
| CPU time (s) | 1,962 | – |

```{image} ../../_static/competition/rounds/round-27.svg
:alt: Articles saved by each tool over round 27, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 89% | 88% |
| Dead sites found dead | 80% | 62% |
| Live sites called dead | 17 | 6 |

Of the 14,344 domains both had decided 14,343 and agreed on 12,632. Go called 4,029 dead, Rust 2,638.

- Go's errors: dns 1,155, timeout 1,154, blocked 896, tls 336, refused 152.
- Rust's errors: dns 1,323, timeout 479, refused 210, tls 191, dns_fail 152.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 37 | 38 |
| Title matches | 99% | 98% |
| Body token F1 | 0.95 | 0.95 |
| Body starts right | 78% | 84% |
| Body ends right | 73% | 84% |
| Authors match | 87% | 91% |
| Same publish day | 78% | 97% |
| Junk lines per article | 0.05 | 0.13 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 127,530 | 71,201 |
| Entities per article | 14.7 | 19.5 |
| Articles with an author | 83% | 76% |
| Articles with a publisher | 90% | 72% |
| Duplicate entities | 0.1% | 0.5% |
| People also saved by surname alone | 234 | 390 |
| Junk names in the top 200 | 1 | 2 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 1,512 | 861 |
| LOCATION | 9,854 | 2,589 |
| MISC | 71,073 | 14,505 |
| ORG | 14,798 | 9,833 |
| PERSON | 30,295 | 43,413 |

What the entity figures mean (from each tool's own database, scored by
`entities.py` at :50):

- **Entities**: distinct named entities (people, organisations, places,
  events, other) the tool saved.
- **Entities per article**: entity links per saved article. More is not
  better on its own; it shows how much each article is mined.
- **Articles with an author / a publisher**: the share of saved articles
  linked to a person as their author, or to an organisation as their
  publisher, both taken from the page's byline and metadata.
- **Duplicate entities**: the share of entities whose name, folded to
  lower case without accents, is saved more than once (under any type):
  the same thing split into two records.
- **People also saved by surname alone**: people whose surname is also an
  entity of its own ("Starmer" beside "Keir Starmer"), which should have
  been merged.
- **Junk names in the top 200**: of the 200 entities in most articles,
  the ones that fail simple checks: digits, glued words, over five words,
  boilerplate such as "Read more".
- **Names / types right (Claude review)**: a fresh Claude reviewer reads
  100 entities (the 50 in most articles and 50 at random), each with a
  sentence it came from, and says whether the name is a real entity and
  whether its type is right.

- Go's junk names: UN (LOCATION, short).
- Rust's junk names: Trinity Audio (PERSON, boilerplate), EU (ORG, short).
