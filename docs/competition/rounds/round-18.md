# Round 18

2026-12-17 17:57–18:56 UTC (59 minutes). Go [`feda912`](https://github.com/rangertaha/gnews/commit/feda912), Rust `59f0c71`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 21,868 | 9,674 |
| Sites with articles | 1,070 | 691 |
| Sites crawled | 10,004 | 14,344 |
| Crawls without error | 7,855 | 11,686 |
| Crawls that failed | 2,149 | 2,658 |
| Peak memory (MB) | 4,020 | 3,489 |
| CPU time (s) | 2,603 | 3,102 |

```{image} ../../_static/competition/rounds/round-18.svg
:alt: Articles saved by each tool over round 18, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 174 | 300 |
| Accuracy | 94% | 88% |
| Dead sites found dead | 37% | 63% |
| Live sites called dead | 2 | 6 |

Of the 14,344 domains both had decided 9,652 and agreed on 8,989. Go called 2,068 dead, Rust 2,657.

- Go's errors: dns 751, blocked 491, timeout 242, tls 225, refused 115.
- Rust's errors: dns 1,323, timeout 480, refused 232, tls 187, dns_fail 154.

## Notes from the run

Final: Go 21,868 articles from 1,070 sites (best yet: 14,167 / 603 in
iteration 17), Rust 9,674 from 691. Go probed 10,000 of 14,344 sites;
Rust all. Go stages: extract 24 ms, save 127 ms, story 148 ms. Go's
memory peaked at 4,003 MB, its cgroup's limit: the save backlog (fixed
in 1cf7883 for iteration 19).

At 10 minutes of iteration 18 (load 28-36), Go's save stage took 215 ms
an article and 1,645 pages waited for it; memory reached 3.5 GB. A live
profile put most of a save in entity linking's co-occurrence query.
Go for iteration 19: 1cf7883 (pages waiting to be saved hold downloads
back too) and 3105bac (co-occurrence over each candidate's latest 200
articles: 66 ms instead of 253 ms on a copy of the live database).
Rust for iteration 19 (77d11aa): the frontier holds at most 8
downloaded pages for each crawl waiting on them, and fetchers wait
rather than download more. In iteration 18 the 128-fetcher default took
Rust to 3.4 GB of its 4 GB in 15 minutes, with pages queued for parsing.
