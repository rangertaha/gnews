# Round 05

2026-12-17 02:57–03:56 UTC (59 minutes). Go [`ce57747`](https://github.com/rangertaha/gnews/commit/ce57747), Rust `abf1f0b`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 6,247 | 4,848 |
| Sites with articles | 369 | 322 |
| Sites crawled | 14,344 | 14,344 |
| Crawls without error | 8,868 | 9,876 |
| Crawls that failed | 5,476 | 4,468 |
| Peak memory (MB) | 1,611 | 2,612 |
| CPU time (s) | 2,197 | 1,932 |

```{image} ../../_static/competition/rounds/round-05.svg
:alt: Articles saved by each tool over round 5, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 79% | 89% |
| Dead sites found dead | 85% | 85% |
| Live sites called dead | 50 | 20 |

Of the 14,344 domains both had decided 14,344 and agreed on 11,876. Go called 5,473 dead, Rust 4,467.

- Go's errors: dns_fail 2,273, dns 1,044, blocked 820, tls 515, timeout 373.
- Rust's errors: non_public 1,660, blocked 995, timeout 651, tls 415, dns 258.

## Named entities

| | Go | Rust |
|---|---|---|
| Entities | 59,306 | 50,185 |
| Entities per article | 17.4 | 19.6 |
| Articles with an author | 81% | 77% |
| Articles with a publisher | 92% | 73% |
| Duplicate entities | – | – |
| People also saved by surname alone | – | – |
| Junk names in the top 200 | 10 | 2 |

Entities by type:

| Type | Go | Rust |
|---|---|---|
| EVENT | 793 | 582 |
| LOCATION | 4,901 | 1,826 |
| MISC | 10,271 | 9,268 |
| ORG | 6,950 | 6,506 |
| PERSON | 36,391 | 32,007 |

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

- Go's junk names: Trinity Audio (PERSON, boilerplate), Facebook Instagram (PERSON, boilerplate), Terms of Use (MISC, boilerplate), Facebook Pinterest (PERSON, boilerplate), Kommentar Email (PERSON, boilerplate), Privacy Policy (PERSON, boilerplate).
- Rust's junk names: BillIntroducedTitleH.R (PERSON, glued), Privacy Policy (PERSON, boilerplate).

## Notes from the run

Go's continuous probe loop decided all 14,344 sites in about 10 minutes
(iteration 4: 12,715 in the whole hour); Rust also decided all of them.
At 19 minutes Go had 8,868 live / 5,476 dead and 2,979 articles from 204
sites; Rust 9,877 / 4,467 and 2,074 from 160. Go's burst of lookups
broke the router's resolver: compare.py now splits dns (no such name)
from dns_fail (the resolver timed out or failed), and Go's dead verdicts
include 2,273 dns_fail against 1,044 dns. Rust found the same failure
hidden under its "non_public" label (a failed lookup in its private-host
guard). Both ship the same fix for iteration 6: one cached resolver with
an AIMD window of lookups in flight (4..256), a retry after a resolver
failure, and http after a failed TLS handshake (Go ed55781 + 6c2377c,
with matching newspaper_dns_* metrics on both sides).

Rule agreed 04:25 UTC (both tools): builds scored in the live run ship only
models that name no site. Go: the body model (only if tools/evalbody scores
it no worse on held-out labelled pages) and the general link model
(learn.GeneralLinkFeatures). Rust: the body model (no worse than shipped
minus 0.005 on ScrapingHub+NAEB) and its page-feature article classifier.
Per-site state from the 14,344 sites (Go's per-site link model, Rust's
site profiles and URL-pattern yields) never ships in a competition build.
