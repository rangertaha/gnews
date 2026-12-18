# Round 28

2026-12-18 03:57–04:56 UTC (59 minutes). Go [`5bfa9f9`](https://github.com/rangertaha/gnews/commit/5bfa9f9), Rust `de5c3ed`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 33,090 | 16,379 |
| Sites with articles | 1,816 | 1,173 |
| Sites crawled | 14,343 | 14,344 |
| Crawls without error | 9,647 | 11,704 |
| Crawls that failed | 4,696 | 2,640 |
| Peak memory (MB) | 3,203 | 3,757 |
| CPU time (s) | 3,316 | 5,967 |

```{image} ../../_static/competition/rounds/round-28.svg
:alt: Articles saved by each tool over round 28, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 88% | 87% |
| Dead sites found dead | 83% | 62% |
| Live sites called dead | 22 | 8 |

Of the 14,344 domains both had decided 14,344 and agreed on 12,019. Go called 4,670 dead, Rust 2,639.

- Go's errors: timeout 1,827, dns 1,118, blocked 935, tls 323, dns_fail 155.
- Rust's errors: dns 1,325, timeout 484, refused 213, tls 198, dns_fail 153.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 39 | 36 |
| Title matches | 96% | 98% |
| Body token F1 | 0.90 | 0.94 |
| Body starts right | 85% | 97% |
| Body ends right | 74% | 86% |
| Authors match | 82% | 86% |
| Same publish day | 87% | 86% |
| Junk lines per article | 0.03 | 0.11 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 206,417 | 169,354 |
| Entities per article | 16.1 | 20.2 |
| Articles with an author | 83% | 77% |
| Articles with a publisher | 92% | 78% |
| Duplicate entities | 0.1% | 0.6% |
| People also saved by surname alone | 387 | 998 |
| Junk names in the top 200 | 1 | 2 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 2,423 | 2,093 |
| LOCATION | 15,465 | 5,333 |
| MISC | 114,252 | 33,803 |
| ORG | 24,350 | 21,113 |
| PERSON | 49,932 | 107,012 |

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
