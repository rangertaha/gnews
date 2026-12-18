# Round 25

2026-12-18 02:48–02:56 UTC (8 minutes). Go [`b3f2436`](https://github.com/rangertaha/gnews/commit/b3f2436), Rust `a7cc1d6`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 1,493 | 2,993 |
| Sites with articles | 286 | 315 |
| Sites crawled | 7,442 | 10,559 |
| Crawls without error | 5,327 | 8,623 |
| Crawls that failed | 2,115 | 1,936 |
| Peak memory (MB) | 3,347 | 2,408 |
| CPU time (s) | 392 | 765 |

```{image} ../../_static/competition/rounds/round-25.svg
:alt: Articles saved by each tool over round 25, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 1 | 14 |
| Accuracy | 100% | 93% |
| Dead sites found dead | 0% | 3.7% |
| Live sites called dead | 0 | 0 |

Of the 14,344 domains both had decided 5,792 and agreed on 4,998. Go called 1,689 dead, Rust 1,661.

- Go's errors: blocked 500, dns 439, timeout 392, tls 134, dns_fail 82.
- Rust's errors: dns 809, timeout 319, refused 140, tls 117, dns_fail 98.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 6 | 39 |
| Title matches | 100% | 99% |
| Body token F1 | 0.85 | 0.97 |
| Body starts right | 83% | 100% |
| Body ends right | 50% | 90% |
| Authors match | 100% | 84% |
| Same publish day | 83% | 90% |
| Junk lines per article | 0.50 | 0.38 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 1,286 | 702 |
| Entities per article | 13.8 | 0.8 |
| Articles with an author | 80% | 3.6% |
| Articles with a publisher | 83% | 2.6% |
| Duplicate entities | 0% | 0% |
| People also saved by surname alone | 2 | 1 |
| Junk names in the top 200 | 2 | 1 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 24 | 13 |
| LOCATION | 156 | 73 |
| MISC | 566 | 106 |
| ORG | 194 | 131 |
| PERSON | 346 | 379 |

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

- Go's junk names: All Rights Reserved (MISC, boilerplate), Online Privacy Protection Rule (MISC, boilerplate).
- Rust's junk names: EU (ORG, short).
