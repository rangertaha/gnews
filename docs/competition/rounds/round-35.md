# Round 35

2026-12-18 10:59–11:56 UTC (57 minutes). Go [`4b610ec`](https://github.com/rangertaha/gnews/commit/4b610ec), Rust `989c1b5`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 24,414 | 18,255 |
| Sites with articles | 1,442 | 1,238 |
| Sites crawled | 14,334 | 0 |
| Crawls without error | 9,795 | 0 |
| Crawls that failed | 4,539 | 0 |
| Peak memory (MB) | 3,325 | 3,457 |
| CPU time (s) | 3,263 | – |

```{image} ../../_static/competition/rounds/round-35.svg
:alt: Articles saved by each tool over round 35, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 0 |
| Accuracy | 82% | 0% |
| Dead sites found dead | 79% | 0% |
| Live sites called dead | 38 | 0 |

Of the 14,344 domains both had decided 1,184 and agreed on 1,096. Go called 4,532 dead, Rust –.

- Go's errors: timeout 1,682, dns 1,128, blocked 932, tls 328, refused 148.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 39 | 39 |
| Title matches | 100% | 96% |
| Body token F1 | 0.89 | 0.95 |
| Body starts right | 79% | 92% |
| Body ends right | 72% | 82% |
| Authors match | 78% | 85% |
| Same publish day | 87% | 90% |
| Junk lines per article | 0.05 | 0.21 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 407,041 | 338,034 |
| Entities per article | 16.0 | 21.1 |
| Articles with an author | 84% | 75% |
| Articles with a publisher | 91% | 78% |
| Duplicate entities | 0.1% | 0.7% |
| People also saved by surname alone | 1,027 | 1,287 |
| Junk names in the top 200 | 1 | 2 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 4,636 | 4,300 |
| LOCATION | 27,507 | 12,395 |
| MISC | 235,080 | 180,577 |
| ORG | 43,839 | 40,252 |
| PERSON | 95,982 | 100,510 |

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
