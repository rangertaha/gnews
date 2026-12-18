# Round 24

2026-12-18 00:03–00:49 UTC (46 minutes). Go [`2467b59`](https://github.com/rangertaha/gnews/commit/2467b59), Rust `a7cc1d6`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 13,646 | 18,039 |
| Sites with articles | 1,041 | 1,518 |
| Sites crawled | 14,133 | 14,344 |
| Crawls without error | 10,758 | 11,543 |
| Crawls that failed | 3,375 | 2,801 |
| Peak memory (MB) | 3,166 | 3,200 |
| CPU time (s) | 1,431 | 4,677 |

```{image} ../../_static/competition/rounds/round-24.svg
:alt: Articles saved by each tool over round 24, minute by minute.
```

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 38 | 38 |
| Title matches | 96% | 92% |
| Body token F1 | 0.90 | 0.95 |
| Body starts right | 76% | 87% |
| Body ends right | 68% | 89% |
| Authors match | 86% | 91% |
| Same publish day | 97% | 84% |
| Junk lines per article | 0.16 | 0.08 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 112,469 | 1,080 |
| Entities per article | 16.1 | 0.1 |
| Articles with an author | 83% | 0.3% |
| Articles with a publisher | 90% | 0.2% |
| Duplicate entities | 0.1% | 0.2% |
| People also saved by surname alone | 438 | 1 |
| Junk names in the top 200 | 0 | 5 |
| Names right (Claude review) | 77% | 75% |
| Types right (Claude review) | 55% | 60% |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 1,261 | 27 |
| LOCATION | 6,658 | 107 |
| MISC | 17,060 | 188 |
| ORG | 11,250 | 155 |
| PERSON | 76,240 | 603 |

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

- Rust's junk names: Apple Watch Series (EVENT, boilerplate), EU (ORG, short), Apple Watch Ultra (PERSON, boilerplate), Audio Intelligence (PERSON, boilerplate), Series Reviews Click (EVENT, boilerplate).
