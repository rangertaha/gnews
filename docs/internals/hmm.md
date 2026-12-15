# The HMM content extractor

The default body extractor (see [extraction.md](./extraction.md)) scores each DOM
block *independently* by stopword density. Its blind spot: it has no notion that
**article content is contiguous**. A lone stopword-dense paragraph buried in a
sidebar can score well; a short transitional sentence inside the real article can
score poorly and get dropped.

The HMM extractor fixes this by modelling the page as a **sequence**.

## The model

Walk the page's text blocks in document order: `b₀, b₁, b₂, …, bₙ`. Each block is
either part of the article or not. That hidden label is the **state**:

```
states   S = { Content (C), Boilerplate (B) }
```

We never observe the state directly. We observe each block's **features** (its
emission): stopword density, link density, word count, tag type. An HMM ties
these together with three probability tables:

| Table          | Meaning                                              |
|----------------|------------------------------------------------------|
| **Initial** π  | how likely the *first* block is C vs B               |
| **Transition** A | how likely C→C, C→B, B→C, B→B between adjacent blocks |
| **Emission** B(o,s) | how likely a block with features `o` is, given state `s` |

The transition table is where the magic is: we set `P(C→C)` high (staying in the
article is cheap) and `P(C→B)` / `P(B→C)` low (switching is expensive). That
single assumption encodes "content comes in one contiguous run", which is exactly what
the per-block heuristic lacks.

## Train-free parameters

A classic HMM is *trained* from labeled data. We deliberately **do not** train:
it would break this project's zero-data philosophy and require per-language model
files. Instead we **hand-set** the parameters from domain knowledge:

```
π  = { C: 0.20, B: 0.80 }          # pages open with nav/boilerplate
A  = { C→C: 0.92, C→B: 0.08,
       B→C: 0.15, B→B: 0.85 }      # content is sticky
```

Emissions are derived on the fly from each block's features via a "contentness"
score `x ∈ [0,1]` (high stopword density and length push up; high link density
pushes down), then:

```
P(obs | C) = x          P(obs | B) = 1 − x
```

All parameters live in a `Params` struct, so a future version could *learn* them
(or swap to a CRF) without touching the decoder.

## Decoding: Viterbi

Given the three tables, **Viterbi** finds the single most likely *state sequence*
for the whole page in `O(n·|S|²)` time. Working in log-space (to avoid floating
underflow) the recurrence is:

```
δ₀(s)   = log π(s) + log B(o₀, s)
δₜ(s)   = log B(oₜ, s) + maxₚ [ δₜ₋₁(p) + log A(p→s) ]
ψₜ(s)   = argmaxₚ [ δₜ₋₁(p) + log A(p→s) ]      # backpointer
```

Backtrack from the best final state through `ψ` to recover the label of every
block. The blocks labeled **Content** (almost always one clean contiguous run,
thanks to the transition penalties) are joined into the article text.

## Why this beats independent scoring

```
density heuristic:   . ▓ . . ▓ ▓ . ▓ .     ← noisy, picks scattered blocks
HMM (Viterbi):       . . ▓ ▓ ▓ ▓ ▓ . .     ← one clean run; fills gaps, trims strays
                      (▓ = chosen as content)
```

A short non-dense sentence *inside* the article is kept (its neighbours pull it
in). A dense paragraph *outside* the article is dropped (its neighbours push it
out). That is the contiguity prior doing its job.

## Choosing a strategy

Both extractors implement the same `Strategy` interface, so they are swappable:

```go
cfg := newspaper.DefaultConfig()
cfg.Extractor = newspaper.ExtractorHMM      // or ExtractorDensity (default)
```

The seam also leaves room for a trained CRF strategy later, with no change to the
calling code.
