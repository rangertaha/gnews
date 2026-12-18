# Round 19

2026-12-17 18:58–19:56 UTC (58 minutes). Go [`3105bac`](https://github.com/rangertaha/gnews/commit/3105bac), Rust `77d11aa`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 19,081 | 10,017 |
| Sites with articles | 1,086 | 683 |
| Sites crawled | 8,592 | 14,344 |
| Crawls without error | 6,703 | 11,691 |
| Crawls that failed | 1,889 | 2,653 |
| Peak memory (MB) | 4,009 | 3,212 |
| CPU time (s) | 2,094 | 3,020 |

```{image} ../../_static/competition/rounds/round-19.svg
:alt: Articles saved by each tool over round 19, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 178 | 300 |
| Accuracy | 93% | 87% |
| Dead sites found dead | 38% | 64% |
| Live sites called dead | 3 | 10 |

Of the 14,344 domains both had decided 8,669 and agreed on 8,067. Go called 1,887 dead, Rust 2,653.

- Go's errors: dns 663, blocked 462, timeout 225, tls 208, refused 97.
- Rust's errors: dns 1,320, timeout 491, refused 206, tls 198, dns_fail 154.

## Notes from the run

Final: Go 19,081 articles from 1,086 sites, Rust 10,017 from 683. Go
probed 8,390 of 14,344 (back-pressure held it to one download for much
of the hour); Rust all. Go stages: extract 25 ms, save 157 ms, story
195 ms. Peak memory: Go 3,758 MB, Rust 3,154 MB.
At 17 minutes of iteration 19: Go 6,424 articles / 411 sites, Rust
7,470 / 615; Go had probed 3,468 sites. Back-pressure (1cf7883) had
held Go to one download (the CPU share at load 16-21 was 0.01), shared
by probes. The story stage waited 192 ms an article on the database
connection, behind saves that spent most of their time in entity
linking. Go for iteration 20: c586e94 (exact-name and surname rules
before the candidate context queries) and 8517028 (back-pressure holds
downloads to 8, then 2, and counts the story queue).
