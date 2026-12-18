# Round 33

2026-12-18 08:58–09:56 UTC (58 minutes). Go [`4b610ec`](https://github.com/rangertaha/gnews/commit/4b610ec), Rust `989c1b5`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 22,277 | 21,133 |
| Sites with articles | 1,298 | 1,569 |
| Sites crawled | 14,335 | 0 |
| Crawls without error | 9,975 | 0 |
| Crawls that failed | 4,360 | 0 |
| Peak memory (MB) | 3,173 | 3,972 |
| CPU time (s) | 2,854 | 6,594 |

```{image} ../../_static/competition/rounds/round-33.svg
:alt: Articles saved by each tool over round 33, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 0 |
| Accuracy | 87% | 0% |
| Dead sites found dead | 78% | 0% |
| Live sites called dead | 22 | 0 |

Of the 14,344 domains both had decided 1,494 and agreed on 1,336. Go called 4,327 dead, Rust –.

- Go's errors: timeout 1,574, dns 1,144, blocked 804, tls 332, dns_fail 157.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 37 | 39 |
| Title matches | 99% | 96% |
| Body token F1 | 0.88 | 0.94 |
| Body starts right | 78% | 92% |
| Body ends right | 84% | 92% |
| Authors match | 89% | 83% |
| Same publish day | 81% | 85% |
| Junk lines per article | 0.11 | 0.00 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 342,133 | 244,128 |
| Entities per article | 15.8 | 20.3 |
| Articles with an author | 85% | 77% |
| Articles with a publisher | 92% | 78% |
| Duplicate entities | 0.1% | 3.8% |
| People also saved by surname alone | 829 | 903 |
| Junk names in the top 200 | 1 | 2 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 3,931 | 3,011 |
| LOCATION | 23,230 | 9,483 |
| MISC | 196,558 | 131,282 |
| ORG | 37,553 | 29,861 |
| PERSON | 80,869 | 70,491 |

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
- Rust's junk names: EU (ORG, short), Trinity Audio (PERSON, boilerplate).
