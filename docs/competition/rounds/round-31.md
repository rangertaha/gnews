# Round 31

2026-12-18 07:00–07:57 UTC (57 minutes). Go [`fd7b08f`](https://github.com/rangertaha/gnews/commit/fd7b08f), Rust `2e3c0d7`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 25,861 | 6,112 |
| Sites with articles | 1,620 | 571 |
| Sites crawled | 14,332 | 14,344 |
| Crawls without error | 10,592 | 11,634 |
| Crawls that failed | 3,740 | 2,710 |
| Peak memory (MB) | 2,786 | 3,569 |
| CPU time (s) | 2,913 | – |

```{image} ../../_static/competition/rounds/round-31.svg
:alt: Articles saved by each tool over round 31, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 89% | 87% |
| Dead sites found dead | 79% | 64% |
| Live sites called dead | 15 | 10 |

Of the 14,344 domains both had decided 14,342 and agreed on 12,865. Go called 3,739 dead, Rust 2,694.

- Go's errors: dns 1,156, blocked 903, timeout 829, tls 339, refused 153.
- Rust's errors: dns 1,315, timeout 577, refused 208, tls 194, dns_fail 152.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 37 | 39 |
| Title matches | 96% | 94% |
| Body token F1 | 0.88 | 0.96 |
| Body starts right | 81% | 95% |
| Body ends right | 81% | 90% |
| Authors match | 85% | 88% |
| Same publish day | 84% | 95% |
| Junk lines per article | 0.05 | 0.21 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 235,743 | 92,762 |
| Entities per article | 15.9 | 6.7 |
| Articles with an author | 83% | 32% |
| Articles with a publisher | 91% | 29% |
| Duplicate entities | 0.1% | 0.6% |
| People also saved by surname alone | 507 | 269 |
| Junk names in the top 200 | 1 | 6 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 2,729 | 1,102 |
| LOCATION | 16,346 | 3,221 |
| MISC | 134,762 | 57,606 |
| ORG | 26,420 | 12,610 |
| PERSON | 55,525 | 18,223 |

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
- Rust's junk names: Trinity Audio (MISC, boilerplate), App Store (MISC, boilerplate), EU (ORG, short), Google Play (MISC, boilerplate), Privacy Policy (MISC, boilerplate), Continue Reading Subscribe (MISC, boilerplate).
