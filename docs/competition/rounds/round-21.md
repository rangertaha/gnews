# Round 21

2026-12-17 21:00–21:57 UTC (57 minutes). Go [`4bd4358`](https://github.com/rangertaha/gnews/commit/4bd4358), Rust `d6acb63`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 12,432 | 17,496 |
| Sites with articles | 1,009 | 1,484 |
| Sites crawled | 14,126 | 14,344 |
| Crawls without error | 10,842 | 11,607 |
| Crawls that failed | 3,284 | 2,737 |
| Peak memory (MB) | 3,182 | 3,308 |
| CPU time (s) | 1,396 | 4,889 |

```{image} ../../_static/competition/rounds/round-21.svg
:alt: Articles saved by each tool over round 21, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 295 | 300 |
| Accuracy | 93% | 87% |
| Dead sites found dead | 79% | 65% |
| Live sites called dead | 3 | 10 |

Of the 14,344 domains both had decided 14,232 and agreed on 13,155. Go called 3,282 dead, Rust 2,726.

- Go's errors: dns 1,183, blocked 842, timeout 380, tls 340, dns_fail 160.
- Rust's errors: dns 1,336, timeout 533, tls 211, refused 207, dns_fail 152.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 39 | 38 |
| Title matches | 100% | 86% |
| Body token F1 | 0.81 | 0.96 |
| Body starts right | 82% | 89% |
| Body ends right | 69% | 79% |
| Authors match | 82% | 94% |
| Same publish day | 90% | 92% |
| Junk lines per article | 0.03 | 0.11 |

## Notes from the run

Final: Rust 17,496 articles from 1,484 sites, Go 12,432 from 1,009 -
Rust's best hour and its first win since iteration 17. Go probed 13,724
(538 in iteration 20). The machine was thrashing for much of the hour
(two compilers beside the daemons): Go's saves took 260 ms, story 285
ms. Peak memory: Go 3,082 MB, Rust 3,128 MB.
Quality at 21:48: Go title 1.00, body 0.81, starts 0.82, ends 0.69,
authors 0.82, date 0.90, junk 0.03; Rust title 0.86, body 0.96, starts
0.89, ends 0.79, authors 0.94, date 0.92, junk 0.11. Go's low body
score was not the edge changes (the builds before and after give the
same bodies on its 10 worst pages); it was pages cut short. BLOX CMS
sends the full story hidden in div.subscriber-only display:none, and Go
skipped hidden boxes: fixed for iteration 23.
Rust plan (from the Rust agent, 21:0x): iteration 22 runs rs-a7cc1d6
(author clean-up, future dates dropped, slug numbers not read as days);
after that Rust's live build is frozen until its "graph" refactor lands
(four layers of node DAGs: per-page collection, associations and
recommendations, learned per-site/CMS extraction rules, entity
profiles). Go keeps iterating against that fixed Rust build.
At 21:24 (iteration 21): Go 4,311 articles / 560 sites, Rust 9,392 /
844; Go had probed 4,438 sites (538 in all of iteration 20), so probes
outside the frontier work. But the machine was thrashing: load 29-36,
7.7 GB of swap in use and swapping 2-5 MB/s, from an imux release build
(rustc 3.0 GB) and the Rust agent's compile (1.2 GB) beside both
daemons. Go's CPU use fell to 0.04 cores; saves took 342 ms and story
grouping 375 ms, waiting on swapped pages, and back-pressure held Go
to 2 downloads. Iteration 21's numbers are skewed by this load.
Go for iteration 22: 8554be6 (network share also shrinks under PSI memory stall past 5%).
Go for iteration 23: 2467b59 (BLOX subscriber-only text kept).
