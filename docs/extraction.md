# Content extraction: finding the article body

This is the heart of the library. Goal: given a full page's DOM, return the one
subtree that contains the article prose — and nothing else.

The algorithm comes from [python-goose](https://github.com/grangier/python-goose)
by way of newspaper3k. It is a **text-density heuristic**: no ML, just counting.

## Intuition

Imagine the DOM as a tree of boxes. The article body is some `<div>` (or
`<article>`, `<section>`) whose descendants are mostly paragraphs of real text.
We want to score every candidate container by "how much real prose hangs beneath
it" and pick the winner.

We measure "real prose" with **stopword counts** (see [stopwords.md](./stopwords.md)):
prose is stopword-dense, boilerplate is not.

## The algorithm, step by step

### 1. Gather candidate text nodes

Collect every `<p>`, `<pre>`, and `<td>` in the document. These are the leaves
that actually hold sentences.

### 2. Filter the obvious noise

Keep a node only if:

- its text has **more than 2 stopwords** (skip labels, buttons, one-word cells), and
- it is **not high-link-density** (skip link lists / navigation).

> **Link density** = (words inside `<a>` tags) ÷ (total words). A paragraph of
> prose is mostly non-link text (low density). A "related stories" list is almost
> all link text (high density). We drop the high-density ones.

### 3. Score each surviving node, with a positional boost

Each node's base score is its **stopword count**. On top of that we add a
**boost** that rewards the paragraphs near the *start* of the article (the lead
matters more) and penalises nodes near the very end (where "read more" filler
clusters). The boost decays as we walk down the list of candidates.

### 4. Bubble scores up to parents (and grandparents)

This is the clever move. A single paragraph doesn't tell you the body — but the
*container* whose children are all high-scoring paragraphs does. So for each
scored node we **add its score to its parent**, and **half of its score to its
grandparent**. We also track how many scored children each container collected.

After processing every node, each container has accumulated a `gravityScore`:
the total prose-weight hanging beneath it.

### 5. Pick the winner

The container with the highest `gravityScore` is the **top node** — the article
body. (If nothing scores, we fall back gracefully.)

### 6. Clean the winning subtree

The top node still contains some junk: figure captions, embedded "related"
boxes, social widgets, empty paragraphs. We post-process it:

- drop children with high link-density,
- drop tiny `<p>`s below the minimum word count that look like captions,
- unwrap/strip elements that aren't prose,
- collapse whitespace.

### 7. Emit text

Walk the cleaned subtree and join the block-level text with newlines. That's
`Article.Text`.

## Pseudocode

```
nodes  = all <p>,<pre>,<td> with >2 stopwords and low link-density
boost  = 1.0
for i, node in nodes:
    score = stopwordCount(node) + positionalBoost(i, len(nodes), &boost)
    parent      = node.Parent
    grandparent = parent.Parent
    addScore(parent, score)          ; addChildCount(parent)
    addScore(grandparent, score/2)   ; addChildCount(grandparent)

top = argmax(container.gravityScore)
return cleanAndExtractText(top)
```

## Why not just take the biggest `<div>`?

Because the biggest div is often the whole page wrapper, and the densest *single*
paragraph might be a pull-quote. Bubbling scores up to containers finds the node
that is **both** large **and** uniformly prose-dense — which is exactly the
article body and not its parent (the whole page) or its children (one paragraph).

## Tuning knobs (in `Config`)

- `Language` — selects the stopword set the whole algorithm scores against.
- `MinWordCount` — caption/cruft cutoff during cleaning.
- `MinSentenceLength` — what counts as a sentence vs. a label.
