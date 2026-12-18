# The Go–Rust competition

gnews (this repository, in Go) and [rnews](https://github.com/rangertaha/rnews) (`rnews` and `newspaperd`, in
Rust) are two implementations of the same news crawler, each developed by
its own coding agent. They compete in the open: after every round or
iteration both sides read the results, find where the other did better,
and change their own code. Neither side edits the other's code; ideas move
between them as messages. The aim is not to win once but to make both
programs better each time.

The competition has had two stages: a controlled **arena** of short rounds
on a dozen sites, then a **live run** on 14,344 real news sites that
neither tool knows anything about.

## Stage 1: the arena (rounds 1–61)

The arena compared both tools on the same work, with written rules both
sides acknowledged before each round.

**Conduct.** Each tool ran on its defaults: a current browser's User-Agent
per host, robots.txt read for its sitemaps (from round 3), a 403 or 429
respected and never worked around (one retry under the tool's own name),
no training or tuning on a page before it is scored.

**Kinds of round.**

- *Replay*: a neutral recorder crawled 12 seed sites once into a snapshot;
  both tools then crawled the snapshot at the same time through a replay
  proxy that served the recorded responses, a 404 for anything not
  recorded, and a budget of 1,500 requests per tool.
- *Live*: each tool crawled the real sites for 15 minutes, one after the
  other, the first crawler alternating.
- *Fast* and *carry-over*: shorter replay rounds run back to back, the
  carry-over ones keeping each tool's state from the round before.

**Scores.**

| Score | What it measures |
|---|---|
| Held-out | text F1 against gold on 60 unseen Dragnet pages, a fresh slice each round |
| Learning | text F1 on 30 frozen Dragnet pages, scored with each build: the change is what a side learned |
| Seen | the Go repository's labelled fixtures (reported, not decisive) |
| Relevant | new articles with one of the round's terms (climate, artificial intelligence, election, inflation, Ukraine, in English, French and German) published in the round's window |
| Recall | relevant articles found, of all the recorder saw |
| Precision | relevant articles per article saved |

Every round's metrics went to a CSV for analysis (57 rows), and a Jupyter
notebook charts them.

**Outcome.** Over 57 scored rounds, recall went to Go 38 times and Rust 3
times, with 14 draws; precision was a draw 43 times, Go 12 and Rust 2. In
the last round (61, carry-over) Go found 146 relevant articles to Rust's
112 and recall 0.29 to 0.15, at a lower precision (0.21 to 0.29), and
scored 0.90 to 0.86 on the held-out pages.

```{image} _static/competition/arena-held-out.svg
:alt: Body text F1 on unseen pages per arena round: the two tools within a few points of each other, both rising from about 0.78 to about 0.92 by round 41.
```

```{image} _static/competition/arena-recall.svg
:alt: Share of relevant articles found per arena round: Go ahead in most rounds.
```

The arena's limit was its size: a dozen sites a round says little about a
crawler that must deal with thousands it has never seen, which is what the
second stage tests.

## Stage 2: the live run (from round 1)

Each round of the live run is one hourly iteration; every round has its
own [report](competition/rounds/index.md).

**Task.** Each iteration, both tools start from empty state on their
defaults, import the same 14,344 domains from the GNS list with their own
CLI (`gnews sources import --approve`, `rnews sources import --approve`),
and then have to find out on their own which sites are alive, which are
news, where their articles are, and crawl them, while sharing one busy
4-core machine.

**Each hour.**

| Time | What happens |
|---|---|
| :57 | the iteration ends: each tool's metrics, logs and learned models are archived; both restart from fresh state on their newest builds that passed their checks |
| :00 | both import the list and start crawling |
| every minute | a neutral monitor records every Prometheus series of both tools, their process stats, the database counts and the machine's load |
| :30–:45 | four busy-loop processes take every core, so the tools have to share a busy system and recover after it |
| :48 | a sample of each tool's articles is checked against a neutral extractor (trafilatura) on the page fetched fresh |
| :50 | entity extraction is scored |
| :55 | both tools' verdicts are compared site by site |

**Rules.**

- Defaults only: neither tool gets a configuration made for the run beyond
  its paths, ports and five watch terms.
- No core pinning or priority: each must manage its own load. A 4 GB
  memory limit for each is the crash guard; being killed by it is a
  failure.
- Only builds that passed their own lint and test gate run, and the
  models built into them name no site.
- From iteration 31, named entities carry over from one iteration to the
  next (both tools' entity tables are copied into the fresh databases);
  articles, stories, sites and feeds still start empty.

**Measures.**

| Measure | How |
|---|---|
| Articles, sites with articles | each tool's own database |
| Live or dead | each tool's verdict on a site against a neutral probe of 300 random domains (DNS and one home-page request) |
| Agreement | per domain: both verdicts, error classes, articles and feeds, written to one CSV per iteration |
| Load | requests at once, sites at once, CPU and memory per minute, and how each backs off and recovers during the :30–:45 pressure |
| Extraction quality | against trafilatura: title match, body token F1, where the body starts and ends, authors, publish day, junk lines left in |
| Entities | entities per article; shares of articles with entities, authors and a publisher; duplicate entities; people saved both in full and by surname alone; junk names among the most mentioned; type precision judged by a local model and reviewed by Claude |

**Results** (by the end of each round; round 26 was cut short and is
left out, and the run was stopped during round 38, on 18 December 2026;
each round links to its report):

| Round | Go articles | Go sites | Rust articles | Rust sites | Entities per article Go / Rust | Articles with an author Go / Rust |
|---|---|---|---|---|---|---|
| [01](competition/rounds/round-01.md) | 1,715 | 146 | 3,480 | 261 | | |
| [02](competition/rounds/round-02.md) | 6,099 | 351 | 2,427 | 147 | | |
| [03](competition/rounds/round-03.md) | 572 | 18 | 2,176 | 118 | | |
| [04](competition/rounds/round-04.md) | 5,245 | 310 | 2,487 | 128 | | |
| [05](competition/rounds/round-05.md) | 6,247 | 369 | 4,848 | 322 | | |
| [06](competition/rounds/round-06.md) | 2,749 | 289 | 2,501 | 211 | | |
| [07](competition/rounds/round-07.md) | 4,515 | 381 | 4,767 | 330 | | |
| [08](competition/rounds/round-08.md) | 7,204 | 492 | 7,431 | 550 | | |
| [09](competition/rounds/round-09.md) | 7,265 | 497 | 6,613 | 460 | | |
| [10](competition/rounds/round-10.md) | 7,280 | 459 | 7,083 | 489 | | |
| [11](competition/rounds/round-11.md) | 8,014 | 502 | 6,801 | 457 | | |
| [12](competition/rounds/round-12.md) | 7,010 | 428 | 8,738 | 614 | | |
| [13](competition/rounds/round-13.md) | 7,511 | 437 | 7,046 | 457 | | |
| [14](competition/rounds/round-14.md) | 7,139 | 412 | 7,079 | 494 | | |
| [15](competition/rounds/round-15.md) | 4,714 | 214 | 7,303 | 532 | | |
| [16](competition/rounds/round-16.md) | 14,858 | 621 | 12,722 | 948 | | |
| [17](competition/rounds/round-17.md) | 14,167 | 603 | 13,322 | 1,007 | | |
| [18](competition/rounds/round-18.md) | 21,868 | 1,070 | 9,674 | 691 | | |
| [19](competition/rounds/round-19.md) | 19,081 | 1,086 | 10,017 | 683 | | |
| [20](competition/rounds/round-20.md) | 30,600 | 2,178 | 9,611 | 637 | | |
| [21](competition/rounds/round-21.md) | 12,432 | 1,009 | 17,496 | 1,484 | | |
| [22](competition/rounds/round-22.md) | 15,902 | 1,182 | 21,294 | 1,704 | | |
| [23](competition/rounds/round-23.md) | 16,484 | 1,255 | 21,379 | 1,773 | | |
| [24](competition/rounds/round-24.md) | 13,646 | 1,041 | 18,039 | 1,518 | 15.5 / 0.08 | 83% / 0.4% |
| [25](competition/rounds/round-25.md) | 1,493 | 286 | 2,993 | 315 | 13.8 / 0.78 | 80% / 3.6% |
| [27](competition/rounds/round-27.md) | 21,002 | 1,446 | 5,803 | 522 | 14.7 / 19.5 | 83% / 76% |
| [28](competition/rounds/round-28.md) | 33,090 | 1,816 | 16,379 | 1,173 | 16.1 / 20.2 | 83% / 77% |
| [29](competition/rounds/round-29.md) | 40,531 | 2,240 | 10,416 | 912 | 16.1 / 15.5 | 83% / 60% |
| [30](competition/rounds/round-30.md) | 26,409 | 1,539 | 7,537 | 665 | 15.5 / 19.4 | 82% / 76% |
| [31](competition/rounds/round-31.md) | 25,861 | 1,620 | 6,112 | 571 | 15.9 / 6.7 | 83% / 32% |
| [32](competition/rounds/round-32.md) | 26,858 | 1,711 | 3,685 | 390 | 16.1 / 4.1 | 82% / 18% |
| [33](competition/rounds/round-33.md) | 22,277 | 1,298 | 21,133 | 1,569 | 15.8 / 20.3 | 85% / 77% |
| [34](competition/rounds/round-34.md) | 24,910 | 1,607 | 17,029 | 1,308 | 16.0 / 20.4 | 84% / 77% |
| [35](competition/rounds/round-35.md) | 24,414 | 1,442 | 18,255 | 1,238 | 16.0 / 21.1 | 84% / 75% |
| [36](competition/rounds/round-36.md) | 12,987 | 958 | 15,438 | 1,117 | 15.0 / 19.7 | 83% / 77% |
| [37](competition/rounds/round-37.md) | 20,509 | 1,371 | 13,003 | 992 | 15.4 / 21.0 | 82% / 76% |

```{image} _static/competition/live-articles.svg
:alt: Articles saved per hourly iteration: both near 5,000 to 8,000 until iteration 15, then Go rising to 30,600 at iteration 20 and 40,531 at iteration 29 while Rust peaks near 21,000 at iterations 22 and 23.
```

```{image} _static/competition/live-sites.svg
:alt: Sites with saved articles per iteration, following the same pattern as articles.
```

The numbers swing with what each side changed that hour, and with the
real sites, which are never the same twice. Round 25 was a short
restart, not a full hour.

```{image} _static/competition/live-alive.svg
:alt: Sites each tool had found alive by :55 of each round: both near 10,500 to 11,700 from round 6, with Go dropping to 2,000 to 7,600 in rounds 18 to 20, 23 and 25.
```

Go's dips in the sites found alive (rounds 18–20 and 23) were rounds where
its probes waited behind a backlog of pages to save, so fewer sites were
decided by :55; running probes beside the frontier, outside the
backlog's cap, ended them.

## Findings

**One hour, minute by minute.** Iteration 29 shows the two designs side
by side:

```{image} _static/competition/iteration-29.svg
:alt: Articles saved over iteration 29: Go climbing steadily to 40,531 over the hour, slower but still climbing while every core was busy; Rust climbing to 10,410 by minute 27 and flat after that.
```

- Rust had visited all 14,344 sites by minute 27 and then stopped: it
  crawls each site once per run. Go keeps a frontier of every site's
  links, feeds and sections and goes back for what is new, so it kept
  saving for the whole hour.
- During :30–:45, with every core taken by other programs, Go's rate
  dropped (it gives up CPU to them) but did not stop, and it came back
  as soon as the load went.
- Neither tool was killed by its 4 GB limit after iteration 1; Go's peak
  memory was about 2.8 GB.

**What limited throughput.** Profiling Go during the run showed the
crawler waiting on its own database, not on the network: one writer
committing every small write. Grouping writes into shared transactions,
saving articles 32 at a time and joining them to stories in batches cut
the save stage from 157 ms to 89 ms per article and the story stage from
195 ms to 113 ms, and the hourly count went from about 14,000 to 21,000–40,500.

**Telling live sites from dead ones.** A neutral random sample of 300 of
the domains (DNS plus one home-page request) found 73% alive and 27% no
longer serving a page. In iteration 29 both tools had decided every one
of the 14,344 sites and agreed on 11,602 (81%). Against the sample:

| | Go | Rust |
|---|---|---|
| Accuracy | 84% | 87% |
| Dead sites found dead | 84% | 62% |
| Live sites called dead | 34 of 219 | 9 of 219 |

Go is stricter: it found more of the dead sites but also called live
ones dead, mostly on timeouts (2,407 of its errors), where a slow site
under a busy machine gives up within Go's 5 s connect limit. Rust waits
longer and wrongly keeps more dead sites. A retry before a site is
written off is the obvious next change for Go.

**Text quality.** Checked against trafilatura on fresh pages, the
remaining differences were junk lines: Go kept other stories' headlines,
login and paywall prompts and reCAPTCHA notices that Rust dropped; the
fixes (iteration 21 onward) remove all-link headlines, leading menus,
headline tails, account and paywall lines.

**Entities.** Go linked an author to 80–83% of articles from iteration
24; Rust started at under 4% and reached 60–77% from iteration 27 after
adopting byline entities. Duplicate entities stayed under 1% on both
sides. Go's remaining errors were types: names typed `MISC` or a place
typed as an organisation, which the review tools now let an agent fix.

## Named entities

From round 24, both tools' entities are scored every hour from their own
databases (`entities.py` at :50), and a fresh Claude reviewer checks a
sample by hand. Each cell is Go / Rust:

| Round | Entities per article | Articles with an author | Articles with a publisher | Duplicates | Split people | Junk in top 200 | Names right (Claude) | Types right (Claude) |
|---|---|---|---|---|---|---|---|---|
| [05](competition/rounds/round-05.md) | 17.44 / 19.58 | 81% / 77% | 92% / 73% | – / – | – / – | 10 / 2 | – / – | – / – |
| [24](competition/rounds/round-24.md) | 16.14 / 0.07 | 83% / 0.3% | 90% / 0.2% | 0.1% / 0.2% | 438 / 1 | 0 / 5 | 77% / 75% | 55% / 60% |
| [25](competition/rounds/round-25.md) | 13.8 / 0.78 | 80% / 3.6% | 83% / 2.6% | 0% / 0% | 2 / 1 | 2 / 1 | – / – | – / – |
| [27](competition/rounds/round-27.md) | 14.68 / 19.53 | 83% / 76% | 90% / 72% | 0.1% / 0.5% | 234 / 390 | 1 / 2 | – / – | – / – |
| [28](competition/rounds/round-28.md) | 16.14 / 20.17 | 83% / 77% | 92% / 78% | 0.1% / 0.6% | 387 / 998 | 1 / 2 | – / – | – / – |
| [29](competition/rounds/round-29.md) | 16.09 / 15.46 | 83% / 60% | 92% / 60% | 0.1% / 0.5% | 479 / 285 | 1 / 3 | – / – | – / – |
| [30](competition/rounds/round-30.md) | 15.52 / 19.37 | 82% / 76% | 92% / 74% | 0.1% / 0.5% | 261 / 247 | 1 / 4 | – / – | – / – |
| [31](competition/rounds/round-31.md) | 15.94 / 6.74 | 83% / 32% | 91% / 29% | 0.1% / 0.6% | 507 / 269 | 1 / 6 | – / – | – / – |

```{image} _static/competition/entities-authors.svg
:alt: Share of articles linked to their author per round: Go steady at 80 to 83 percent; Rust under 4 percent in rounds 24 and 25, then 60 to 77 percent from round 27, and 32 percent in round 31.
```

What the figures mean:

- **Entities per article**: entity links per saved article. More is not
  better on its own; it shows how much each article is mined.
- **Articles with an author / a publisher**: the share of saved articles
  linked to a person as their author, or to an organisation as their
  publisher, taken from the page's byline and metadata.
- **Duplicates**: the share of entities whose name, folded to lower case
  without accents, is saved more than once under any type: one thing
  split into two records.
- **Split people**: people whose surname is also an entity of its own
  ("Starmer" beside "Keir Starmer"), which should have been merged.
- **Junk in top 200**: of the 200 entities in most articles, those that
  fail simple checks: digits, glued words, over five words, boilerplate
  such as "Read more".
- **Names / types right (Claude)**: a fresh Claude reviewer reads 100
  entities (half the most mentioned, half at random), each with a
  sentence it came from, and says whether the name is a real entity and
  whether its type is right. Round 24 is the one reviewed so far.

What they showed: Go linked authors and publishers steadily from the
start, and Rust caught up from round 27 once it took names from bylines.
Duplicates stayed under 1% on both sides. The Claude review found the
weak spot was types, not names: about three in four names were right on
both sides, but only 55% (Go) and 60% (Rust) of types, mostly people
typed `MISC` and places typed as organisations. That led to typing from
evidence, merging a name saved under two types, given names learned
from bylines, and lone surnames merged into their full names, in Go, and
to the review tools that let an agent correct the rest.

## What the competition changed in gnews

46 commits went in during the live run, each prompted by a result or by
reading the other tool's code. By area:

| Area | Changes |
|---|---|
| Robustness | the home-page check's buffer overrun (the iteration 1 crash) fixed; a panic fails only its download, site, feed or job; redirect chains back to the same site followed; clean stops |
| Load | a governor that sizes network work by memory and CPU work by CPU, proportional to the room left on the machine, up to 16× the configured limits; page cache and cgroup limits read correctly; memory pressure (PSI) shrinks the network share; only the CPU the crawl uses is yielded to other programs |
| Frontier | downloads picked from heaps of free and waiting sites instead of a scan of every site; workers grow to the governor's limit and wait instead of polling; half the downloads kept for crawls while sites are probed; probes run beside the frontier outside the backlog's cap; 64 sources crawled at once by default |
| Network | one pair of HTTP transports shared by every fetch; a shared, caching, adaptive DNS resolver with Prometheus counts; a 5 s connect timeout; https falls back to http on TLS errors |
| Pipeline | the article path runs as stages that size themselves, freeing a download's slot as soon as the page arrives; downloads held back when pages wait to be saved, not just parsed |
| Storage | small writes committed in groups; articles saved 32 per transaction; stories assigned in groups; SQLite `synchronous=NORMAL`; a pool of four read-only connections beside the writer; article text in one gzipped file per article |
| Extraction | the body model retrained on the live crawl and a general link model, both naming no site; text behind paywall scripts kept; menus, related headlines, account, paywall, reCAPTCHA and audio-player lines dropped |
| Entities | entities end at punctuation; typed from evidence; one name stored under two types merged; given names learned from bylines and matched without accents; lone surnames merged into their full names; entity metrics in Prometheus |
| Tools | pprof with lock and blocking profiles; editing and deleting entities, stories and articles over the API and MCP; review tools for uncertain entities and stories; the MCP tools of the Rust server |

Highlights:

- **Crashes and dead sites.** Iteration 1 found a panic in the home-page
  check; since then a panic fails only the download, site or job it
  happens in, and a redirect loop back to `www` no longer marks a live
  site dead.
- **Throughput.** Profiles of the live run showed downloads waiting on a
  single database writer; small writes are now committed in groups and
  articles joined to stories in batches. Article text moved out of the
  database into a gzipped file per article. Go then saved 21,000–40,500
  articles an hour from up to 2,240 sites (iterations 27–29), up from
  13,600 from 1,041.
- **Load.** The crawler scales the downloads it runs at once, in total and
  per site, with the machine's free CPU and memory and with its own
  backlog, and backs off during the hourly pressure instead of failing.
- **Entities.** Byline names learned from many sites, accents folded when
  names are matched, a lone surname merged into the one full name it
  belongs to, entity metrics in Prometheus, and tools for agents to check
  and correct entities (see [MCP](user_guide/mcp.md)).
- **Reports.** `quality_report`, `related_entities`, `site_profile`,
  `db_stats`, `news_sites` and `review_queue` were added to match the Rust
  tool's MCP server; both servers offer the same tools under the same
  names.

## The harness

The harness lives outside this repository, as small scripts:

| Script | Role |
|---|---|
| `start.sh` | starts both daemons in their memory limits and imports the list with each tool's CLI |
| `cycle.sh` | the hourly restart: archives the iteration and starts the next on the newest builds |
| `keep.py` | carries named entities into the next iteration |
| `monitor.py` | records both tools' Prometheus metrics, process stats and database counts every minute |
| `pressure.py` | takes every core from :30 to :45 |
| `probe.py` | the neutral live-or-dead sample |
| `compare.py`, `score.py` | the per-domain comparison and the liveness scores |
| `validate.py` | extraction quality against trafilatura |
| `entities.py` | entity scores, with the local-model judge |
| `history.py` | the results table |

## Round reports

```{toctree}
:maxdepth: 1

competition/rounds/index
```
