# Round 34

2026-12-18 09:58–10:56 UTC (58 minutes). Go [`4b610ec`](https://github.com/rangertaha/gnews/commit/4b610ec), Rust `989c1b5`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 24,910 | 17,029 |
| Sites with articles | 1,607 | 1,308 |
| Sites crawled | 14,331 | 0 |
| Crawls without error | 10,169 | 0 |
| Crawls that failed | 4,162 | 0 |
| Peak memory (MB) | 3,038 | 3,947 |
| CPU time (s) | 3,172 | – |

```{image} ../../_static/competition/rounds/round-34.svg
:alt: Articles saved by each tool over round 34, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 0 |
| Accuracy | 86% | 0% |
| Dead sites found dead | 80% | 0% |
| Live sites called dead | 25 | 0 |

Of the 14,344 domains both had decided 1,263 and agreed on 1,217. Go called 4,159 dead, Rust –.

- Go's errors: timeout 1,270, dns 1,141, blocked 930, tls 343, refused 154.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 38 | 39 |
| Title matches | 97% | 91% |
| Body token F1 | 0.92 | 0.94 |
| Body starts right | 79% | 92% |
| Body ends right | 79% | 90% |
| Authors match | 92% | 81% |
| Same publish day | 86% | 87% |
| Junk lines per article | 0.00 | 0.00 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 365,494 | 293,213 |
| Entities per article | 16.0 | 20.4 |
| Articles with an author | 84% | 77% |
| Articles with a publisher | 93% | 77% |
| Duplicate entities | 0.1% | 0.3% |
| People also saved by surname alone | 893 | 1,056 |
| Junk names in the top 200 | 1 | 3 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 4,209 | 3,690 |
| LOCATION | 24,510 | 11,089 |
| MISC | 210,939 | 154,929 |
| ORG | 39,726 | 36,151 |
| PERSON | 86,110 | 87,354 |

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
- Rust's junk names: EU (ORG, short), Trinity Audio (PERSON, boilerplate), App Store (MISC, boilerplate).
