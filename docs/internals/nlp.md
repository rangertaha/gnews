# NLP: keywords and summary

Once we have clean article text, the optional NLP stage derives two things:
**keywords** (the most significant terms) and a **summary** (the few most
representative sentences). Both are classic frequency methods: no neural model,
no external service. This matches newspaper3k's `nlp.py`.

## Keywords

Goal: the words that characterise *this* article.

1. Tokenize the title and body into words.
2. Remove stopwords (the common words; see [stopwords.md](./stopwords.md)).
   Whatever survives is content-bearing.
3. Count term frequencies.
4. Give title words a bonus, since a word in the headline is a strong topic signal.
5. Return the top `Config.MaxKeywords` by score. The scores, normalised to sum
   to one, are in `Article.KeywordScores`.

In Chinese and Japanese, runs of characters between stopwords become
overlapping two-character terms before counting (see
[stopwords.md](./stopwords.md#languages-without-spaces)).

```
keywords = top_k( freq(word) * (1 + titleBonus(word))  for word in body \ stopwords )
```

## Summary (extractive)

"Extractive" means we **select existing sentences**, never generate new text.
The method scores each sentence and keeps the best handful in original order.

A sentence scores high when it:

- **contains frequent keywords**: sentences about the article's main terms are
  central to it (this is the classic Luhn method);
- **appears early**: news is written inverted-pyramid style, so the lead
  sentences carry the most information;
- **overlaps the title**: sentences echoing the headline are on-topic;
- **is a sensible length**: neither a fragment nor a run-on.

Steps:

1. Split text into sentences.
2. Build a frequency table of non-stopwords across the whole article.
3. Score each sentence by summing the frequencies of its words, then apply the
   title-overlap and position bonuses.
4. Take the top `Config.SummarySentences` sentences.
5. **Re-order them to their original document order** so the summary reads
   naturally.

## Why frequency works

In a focused article, the important concepts simply recur. Frequency of
content words is a remarkably strong proxy for importance, and it needs no
training data, only the per-language stopword list to strip the noise. The
limitation is that it is *surface-level*: it cannot paraphrase or understand, so
the summary is only ever a selection of the article's own best sentences. For
this library that is a feature: it is fast, deterministic, and explainable.
