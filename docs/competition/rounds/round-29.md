# Round 29

2026-12-18 04:57–05:56 UTC (59 minutes). Go [`5bfa9f9`](https://github.com/rangertaha/gnews/commit/5bfa9f9), Rust `2e3c0d7`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 40,531 | 10,416 |
| Sites with articles | 2,240 | 912 |
| Sites crawled | 14,341 | 14,344 |
| Crawls without error | 9,256 | 11,635 |
| Crawls that failed | 5,085 | 2,709 |
| Peak memory (MB) | 2,999 | 3,635 |
| CPU time (s) | 4,014 | – |

```{image} ../../_static/competition/rounds/round-29.svg
:alt: Articles saved by each tool over round 29, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 84% | 87% |
| Dead sites found dead | 84% | 62% |
| Live sites called dead | 34 | 9 |

Of the 14,344 domains both had decided 14,344 and agreed on 11,602. Go called 5,063 dead, Rust 2,709.

- Go's errors: timeout 2,407, dns 1,073, blocked 834, tls 334, refused 143.
- Rust's errors: dns 1,328, timeout 539, tls 206, refused 204, dns_fail 153.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 38 | 39 |
| Title matches | 96% | 91% |
| Body token F1 | 0.87 | 0.95 |
| Body starts right | 84% | 92% |
| Body ends right | 68% | 90% |
| Authors match | 94% | 75% |
| Same publish day | 87% | 92% |
| Junk lines per article | 0.03 | 0.03 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 238,821 | 99,316 |
| Entities per article | 16.1 | 15.5 |
| Articles with an author | 83% | 60% |
| Articles with a publisher | 92% | 60% |
| Duplicate entities | 0.1% | 0.5% |
| People also saved by surname alone | 479 | 285 |
| Junk names in the top 200 | 1 | 3 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 2,817 | 1,204 |
| LOCATION | 17,433 | 3,629 |
| MISC | 132,715 | 61,425 |
| ORG | 28,911 | 13,366 |
| PERSON | 56,952 | 19,692 |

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
- Rust's junk names: Trinity Audio (MISC, boilerplate), EU (ORG, short), App Store (MISC, boilerplate).
