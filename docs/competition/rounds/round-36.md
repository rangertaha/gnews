# Round 36

2026-12-18 11:58–12:56 UTC (58 minutes). Go [`4b610ec`](https://github.com/rangertaha/gnews/commit/4b610ec), Rust `989c1b5`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 12,987 | 15,438 |
| Sites with articles | 958 | 1,117 |
| Sites crawled | 14,325 | 0 |
| Crawls without error | 9,729 | 0 |
| Crawls that failed | 4,596 | 0 |
| Peak memory (MB) | 2,942 | 3,761 |
| CPU time (s) | 2,152 | 4,849 |

```{image} ../../_static/competition/rounds/round-36.svg
:alt: Articles saved by each tool over round 36, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 0 |
| Accuracy | 84% | 0% |
| Dead sites found dead | 78% | 0% |
| Live sites called dead | 31 | 0 |

Of the 14,344 domains both had decided 1,041 and agreed on 946. Go called 4,583 dead, Rust –.

- Go's errors: timeout 1,780, dns 1,122, blocked 901, tls 323, dns_fail 146.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 37 | 39 |
| Title matches | 99% | 92% |
| Body token F1 | 0.90 | 0.90 |
| Body starts right | 86% | 90% |
| Body ends right | 76% | 85% |
| Authors match | 75% | 80% |
| Same publish day | 92% | 87% |
| Junk lines per article | 0.05 | 0.03 |

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 427,416 | 348,427 |
| Entities per article | 15.0 | 19.7 |
| Articles with an author | 83% | 77% |
| Articles with a publisher | 91% | 78% |
| Duplicate entities | 0.1% | 0.8% |
| People also saved by surname alone | 1,062 | 1,337 |
| Junk names in the top 200 | 1 | 4 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 4,861 | 4,404 |
| LOCATION | 28,545 | 12,660 |
| MISC | 248,016 | 186,684 |
| ORG | 45,631 | 41,200 |
| PERSON | 100,372 | 103,479 |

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
- Rust's junk names: Trinity Audio (PERSON, boilerplate), EU (ORG, short), App Store (MISC, boilerplate), Privacy Policy (MISC, boilerplate).
