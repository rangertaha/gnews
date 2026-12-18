# Round 16

2026-12-17 15:57–16:56 UTC (59 minutes). Go [`b768014`](https://github.com/rangertaha/gnews/commit/b768014), Rust `680998b`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 14,858 | 12,722 |
| Sites with articles | 621 | 948 |
| Sites crawled | 14,344 | 14,344 |
| Crawls without error | 11,159 | 10,553 |
| Crawls that failed | 3,185 | 3,791 |
| Peak memory (MB) | 2,019 | 2,195 |
| CPU time (s) | 2,058 | 3,484 |

```{image} ../../_static/competition/rounds/round-16.svg
:alt: Articles saved by each tool over round 16, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 92% | 88% |
| Dead sites found dead | 74% | 80% |
| Live sites called dead | 3 | 20 |

Of the 14,344 domains both had decided 14,344 and agreed on 13,511. Go called 3,184 dead, Rust 3,789.

- Go's errors: dns 1,184, blocked 791, timeout 381, tls 311, refused 155.
- Rust's errors: dns 1,324, blocked 1,143, timeout 503, refused 202, tls 199.

## Notes from the run

Final (59 min): Go 14,858 articles from 621 sites, Rust 12,722 from 948
sites. At 51 minutes: Go 12,601 articles from 575 sites (761 fetches/min), Rust
10,833 from 823 sites (790 fetches/min); both decided all 14,344 sites.
Both more than 1.5x their best earlier hour (Go 8,014, Rust 8,738). The
machine ran at load 8-22; Go's governor held downloads at ~19 at once.
Go's stages: extract 27 ms, save 156 ms, story 151 ms an article, no
backlog at the end. Both tools' next limit is their one SQLite
connection (Go save 128-156 ms, Rust row save 190 ms p50).

Rust for iteration 17 (5ea8bd2): a short CPU share goes to the node with
the most work per replica (73e7bba); the crawl graph is parse -> enrich ->
store, with store writing up to 32 rows per transaction.

Go for iteration 17 (1ebd7c4): saves are batched, up to 32 articles per
transaction (newspaper_save_batch_articles).
