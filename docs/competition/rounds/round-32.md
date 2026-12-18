# Round 32

2026-12-18 08:00–08:57 UTC (57 minutes). Go [`409683b`](https://github.com/rangertaha/gnews/commit/409683b), Rust `b6d40b3`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 26,858 | 3,685 |
| Sites with articles | 1,711 | 390 |
| Sites crawled | 14,293 | 14,344 |
| Crawls without error | 10,545 | 11,618 |
| Crawls that failed | 3,748 | 2,726 |
| Peak memory (MB) | 2,722 | 3,535 |
| CPU time (s) | 3,038 | – |

```{image} ../../_static/competition/rounds/round-32.svg
:alt: Articles saved by each tool over round 32, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 299 | 300 |
| Accuracy | 88% | 87% |
| Dead sites found dead | 80% | 64% |
| Live sites called dead | 19 | 9 |

Of the 14,344 domains both had decided 14,315 and agreed on 12,815. Go called 3,738 dead, Rust 2,726.

- Go's errors: dns 1,166, timeout 869, blocked 862, tls 346, refused 153.
- Rust's errors: dns 1,320, timeout 580, refused 211, tls 190, dns_fail 152.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 38 | 39 |
| Title matches | 97% | 94% |
| Body token F1 | 0.95 | 0.93 |
| Body starts right | 92% | 92% |
| Body ends right | 76% | 89% |
| Authors match | 81% | 84% |
| Same publish day | 82% | 95% |
| Junk lines per article | 0.03 | 0.28 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 296,066 | 93,620 |
| Entities per article | 16.1 | 4.1 |
| Articles with an author | 82% | 18% |
| Articles with a publisher | 91% | 16% |
| Duplicate entities | 0.1% | 0.3% |
| People also saved by surname alone | 684 | 281 |
| Junk names in the top 200 | 1 | 1 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 3,386 | 1,130 |
| LOCATION | 20,306 | 3,439 |
| MISC | 169,944 | 56,981 |
| ORG | 32,836 | 12,815 |
| PERSON | 69,616 | 19,255 |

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
- Rust's junk names: EU (ORG, short).
