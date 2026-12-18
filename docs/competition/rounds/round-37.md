# Round 37

2026-12-18 12:59–13:56 UTC (57 minutes). Go [`e189ead`](https://github.com/rangertaha/gnews/commit/e189ead), Rust `989c1b5`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 20,509 | 13,003 |
| Sites with articles | 1,371 | 992 |
| Sites crawled | 14,328 | 0 |
| Crawls without error | 9,751 | 0 |
| Crawls that failed | 4,577 | 0 |
| Peak memory (MB) | 2,973 | 3,660 |
| CPU time (s) | 2,653 | – |

```{image} ../../_static/competition/rounds/round-37.svg
:alt: Articles saved by each tool over round 37, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 0 |
| Accuracy | 86% | 0% |
| Dead sites found dead | 85% | 0% |
| Live sites called dead | 30 | 0 |

Of the 14,344 domains both had decided 947 and agreed on 867. Go called 4,567 dead, Rust –.

- Go's errors: timeout 1,806, dns 1,121, blocked 838, tls 329, refused 155.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 38 | 39 |
| Title matches | 99% | 96% |
| Body token F1 | 0.93 | 0.95 |
| Body starts right | 84% | 92% |
| Body ends right | 87% | 85% |
| Authors match | 83% | 82% |
| Same publish day | 92% | 92% |
| Junk lines per article | 0.11 | 0.15 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 454,717 | 363,827 |
| Entities per article | 15.4 | 21.0 |
| Articles with an author | 82% | 76% |
| Articles with a publisher | 91% | 77% |
| Duplicate entities | 0.1% | 0.3% |
| People also saved by surname alone | 1,122 | 1,337 |
| Junk names in the top 200 | 1 | 2 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 5,193 | 4,620 |
| LOCATION | 30,196 | 12,948 |
| MISC | 263,931 | 193,589 |
| ORG | 48,491 | 42,813 |
| PERSON | 106,906 | 109,857 |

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
