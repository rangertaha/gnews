# Round 02

2026-12-17 00:01–00:56 UTC (55 minutes). Go [`ff34dd1`](https://github.com/rangertaha/gnews/commit/ff34dd1), Rust `64b8b55`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 6,099 | 2,427 |
| Sites with articles | 351 | 147 |
| Sites crawled | 677 | 316 |
| Crawls without error | 486 | 230 |
| Crawls that failed | 191 | 86 |
| Peak memory (MB) | 1,465 | 2,532 |
| CPU time (s) | 1,643 | 981 |

```{image} ../../_static/competition/rounds/round-02.svg
:alt: Articles saved by each tool over round 2, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 13 | 7 |
| Accuracy | 100% | 86% |
| Dead sites found dead | 3.7% | 3.7% |
| Live sites called dead | 0 | 0 |

Of the 14,344 domains both had decided 84 and agreed on 83. Go called 191 dead, Rust 86.

- Go's errors: dns 83, blocked 48, tls 28, timeout 17, refused 6.
- Rust's errors: non_public 31, refused 27, blocked 25, not_found 2, server 1.

## Notes from the run

| | Go | Rust |
|---|---|---|
| Ran for | 56 min, no panics | 56 min |
| Sites crawled (worked / error) | 677 (486 / 191) | 316 (230 / 86) |
| Articles | 6,099 | 2,427 |
| Sites with articles | 351 | 147 |
| Verdicts both made | 84, agree on 83 | |
| Liveness against the 300-site probe | 14 decided, all right | 7 decided, 6 right |
| CPU | 1,644 s | 982 s |
| Peak memory | 1,008 MB | 2,433 MB |

Winner: Go, 2.5x the articles and 2.4x the sites with articles, on less
memory. Both nearly stopped from 00:15: other programs (a cargo build, a
market-data backfill, then the :30-:45 pressure) kept the machine at load
7-11, and both governors read it as their own overload: Go fell to one site
at once and decided 1-14 sites per 5 minutes, against 213 in the first 5.

Neither tool is near the goal: 677 of 14,344 sites decided in an hour.

Go changes for iteration 3 (01f7f95): a proportional governor on the
instant run queue; cgroup memory less reclaimable page cache.
Go change waiting for iteration 4: the CPU factor counts the service's own
CPU apart from other programs', so others' load takes only the CPU a crawl
uses (at least half a core) and not its work.
