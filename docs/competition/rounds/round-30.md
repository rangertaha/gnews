# Round 30

2026-12-18 05:57–06:56 UTC (59 minutes). Go [`5bfa9f9`](https://github.com/rangertaha/gnews/commit/5bfa9f9), Rust `2e3c0d7`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 26,409 | 7,537 |
| Sites with articles | 1,539 | 665 |
| Sites crawled | 14,284 | 14,344 |
| Crawls without error | 10,018 | 11,282 |
| Crawls that failed | 4,266 | 3,062 |
| Peak memory (MB) | 2,863 | 3,573 |
| CPU time (s) | 2,761 | 4,268 |

```{image} ../../_static/competition/rounds/round-30.svg
:alt: Articles saved by each tool over round 30, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 298 | 300 |
| Accuracy | 86% | 85% |
| Dead sites found dead | 79% | 64% |
| Live sites called dead | 24 | 17 |

Of the 14,344 domains both had decided 14,309 and agreed on 12,104. Go called 4,259 dead, Rust 3,061.

- Go's errors: timeout 1,376, dns 1,141, blocked 907, tls 354, refused 152.
- Rust's errors: dns 1,326, timeout 917, refused 208, tls 191, dns_fail 151.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 38 | 38 |
| Title matches | 96% | 96% |
| Body token F1 | 0.83 | 0.95 |
| Body starts right | 68% | 89% |
| Body ends right | 68% | 95% |
| Authors match | 87% | 72% |
| Same publish day | 89% | 89% |
| Junk lines per article | 0.05 | 0.08 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 161,252 | 89,516 |
| Entities per article | 15.5 | 19.4 |
| Articles with an author | 82% | 76% |
| Articles with a publisher | 92% | 74% |
| Duplicate entities | 0.1% | 0.5% |
| People also saved by surname alone | 261 | 247 |
| Junk names in the top 200 | 1 | 4 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 1,894 | 1,054 |
| LOCATION | 11,873 | 3,151 |
| MISC | 89,827 | 55,483 |
| ORG | 18,765 | 12,219 |
| PERSON | 38,942 | 17,609 |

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
- Rust's junk names: Trinity Audio (MISC, boilerplate), EU (ORG, short), App Store (MISC, boilerplate), Google Play (MISC, boilerplate).
