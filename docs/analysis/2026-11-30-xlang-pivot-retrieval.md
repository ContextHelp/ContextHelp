# Cross-language retrieval: original chunks vs English pivot layer

**Date:** 2026-11-30
**Harness:** `internal/eval/xlang` (library) and `internal/eval/xlang/cmd/xlang-eval` (runner)
**Status:** done. Verdict: NO-GO on both layers against the bar fixed before the run.

## 1. Question

Does an English pivot layer (derived English text next to each non-English
document, embedded and tagged separately) earn its ingest cost? Three
indexes are compared:

- (a) original text, current embedder (snowflake-arctic-embed2);
- (b) English text only: French documents translated, English documents as is;
- (c) both, merged by reciprocal rank fusion.

## 2. Method

- Corpus: 50 French and 50 English public Wikipedia articles (CC BY-SA 4.0).
  Each is cut to its first 3000 characters on a paragraph boundary. Titles,
  URLs, revision ids and hashes are in `internal/eval/xlang/fixtures/`; the
  text is fetched by `xlang-eval fetch` and never committed. The French and
  English sets cover disjoint topics, so a cross-language query has exactly
  one language to cross into.
- Queries: written by hand, kept in `fixtures/queries.json`, each with known
  relevant documents. Kinds: same language (FR to FR, EN to EN), cross
  language (FR to EN, EN to FR) and exact-term (French names and terms that
  must occur literally in the relevant document; the runner rejects a fixture
  whose term is absent).
- Real code paths: documents are stored through the SQLite driver; the
  embedding input is `projection.EmbeddingText`; vectors come from the
  Ollama embedding provider through the registry and `retrieval.SemanticSource`
  (the semantic leg `find` uses); the FTS leg is `ObjectStore.FTSSearch`
  (bm25, driver quoting); fusion is the service formula
  `weight / (k + rank + 1)` with k=60, weights 0.5/0.5 and a pool of 50
  (the service defaults). Today each object has one vector (chunk 0 of the
  projected text), so a document is one chunk here too.
- Pivot index (b): French documents translated by a local model through
  Ollama on the shared GPU host; one model at a time. A pivot index needs the
  query in English too, so (b) is measured twice: raw query, and query
  translated by the same model (`_qt`).
- Systems: `a_*` original; `b_*_raw` and `b_*_qt` pivot; `c_dualvec` =
  FTS(original) + vector(original) + vector(pivot, translated query), the
  dual-embedding design; `c_all4` = both indexes, both legs each. `_fts`,
  `_vec`, `_hyb`/`_hybrid` = full-text, vector, fused.
- Translation checks (deterministic, against the original text): every
  number and date token (digits, thousands and decimal notation normalised)
  must survive; every proper name (capitalised, not sentence-initial, never
  lower-case elsewhere in the document) must appear, accent-folded, or as a
  listed English exonym. The name figure is an upper bound: a legitimate
  rendering outside the exonym list counts as an error.

## 3. Bar (fixed before running)

Metric of record: recall@10 per query group, percentage points (pp), against
`a_hybrid`, the current production behaviour.

**Dual embeddings (vector layer): GO** only if all hold for `c_dualvec`:

1. cross-language recall@10 at least +10 pp over `a_hybrid`;
2. same-language recall@10 not lower than `a_hybrid` by more than 2 pp;
3. exact-term recall@10 not lower than `a_hybrid` by more than 2 pp (FTS stays
   on the original text, so a drop would mean fusion noise);
4. numbers and dates lost by the translation at most 2% of tokens, with the
   pivot text used only for retrieval, never shown or cited;
5. translation cost at most 60 s per document on the shared host at the
   corpus document size.

**English canonical graph entities and tags: GO** only if all hold:

1. numbers and dates lost at most 2%, and proper names not found at most 10%
   (upper bound, see method);
2. the pivot vector leg alone (`b_vec_qt`) reaches cross-language recall@10
   at least +10 pp over `a_vec`, evidence that English-keyed matching helps
   across languages;
3. same cost limit as above.

**NO-GO** on a layer when any condition fails. With a mixed result (retrieval
gain without an entity error rate inside the limit) the layer is NO-GO as
specified and the finding names the failing condition.

Caveats stated up front: 100 documents and about 60 queries give wide
confidence intervals, so a gain under about 10 pp is not distinguishable from
noise at this size; the reason for a 10 pp bar. Wikipedia leads are cleaner
than the notes, emails and scans dpkms holds, so absolute numbers do not
transfer; the comparison between systems does.

## 4. Run

Runner: `xlang-eval fetch`, `validate`, `translate -model <m>`, `run -model <m>`
(see `internal/eval/xlang/cmd/xlang-eval`). Embedder snowflake-arctic-embed2
(1024 dimensions), translation by `qwen3:4b-instruct-2507-q4_K_M` and
`gemma4:e4b` (temperature 0, one model at a time), 100 documents, 89 queries:
15 FR to FR, 15 EN to EN, 15 FR to EN, 15 EN to FR, 13 exact-term, and 16
"hard" cross-language questions on facts deep in the document.

The hard set was added after the first run showed the 73 original queries
sitting at the ceiling (`a_hybrid` recall@10 = 100% everywhere); it is not part
of the bar. Recall@1 was added for the same reason. The entity check was
tightened once after the first run (ordinals, unit exponents such as km2 and
Roman numerals were counted as losses and are now skipped); the bar values did
not change.

Cell format: recall@1 / recall@5 / recall@10 / MRR, percent. `cross` = FR to EN
plus EN to FR (n=30), `same` = FR to FR plus EN to EN (n=30).

### 4.1 Retrieval, translation by qwen3:4b-instruct

```
| system | fr>fr (n=15) | en>en (n=15) | fr>en (n=15) | en>fr (n=15) | exact (n=13) | hard (n=16) | cross (n=30) | same (n=30) | all (n=89) |
|---|---|---|---|---|---|---|---|---|---|
| a_fts | 0 / 0 / 0 / 0 | 20 / 27 / 27 / 23 | 0 / 0 / 0 / 0 | 0 / 0 / 0 / 0 | 100 / 100 / 100 / 100 | 0 / 0 / 0 / 0 | 0 / 0 / 0 / 0 | 10 / 13 / 13 / 12 | 18 / 19 / 19 / 19 |
| a_vec | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 87 / 100 / 100 / 93 | 31 / 54 / 69 / 42 | 94 / 100 / 100 / 97 | 90 / 100 / 100 / 95 | 93 / 100 / 100 / 97 | 83 / 93 / 96 / 88 |
| a_hybrid | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 87 / 100 / 100 / 93 | 100 / 100 / 100 / 100 | 94 / 100 / 100 / 97 | 90 / 100 / 100 / 95 | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 |
| b_fts_raw | 0 / 0 / 0 / 0 | 20 / 27 / 27 / 23 | 0 / 0 / 0 / 0 | 27 / 27 / 27 / 27 | 92 / 92 / 92 / 92 | 0 / 0 / 0 / 0 | 13 / 13 / 13 / 13 | 10 / 13 / 13 / 12 | 21 / 22 / 22 / 22 |
| b_vec_raw | 87 / 100 / 100 / 93 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 93 / 100 / 100 / 97 | 31 / 54 / 69 / 41 | 94 / 100 / 100 / 97 | 97 / 100 / 100 / 98 | 90 / 100 / 100 / 95 | 84 / 93 / 96 / 89 |
| b_hyb_raw | 87 / 100 / 100 / 93 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 77 / 92 / 100 / 86 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 90 / 100 / 100 / 95 | 92 / 99 / 100 / 96 |
| b_fts_qt | 7 / 7 / 7 / 7 | 20 / 27 / 27 / 23 | 7 / 13 / 13 / 10 | 27 / 27 / 27 / 27 | 92 / 92 / 92 / 92 | 0 / 0 / 0 / 0 | 17 / 20 / 20 / 18 | 13 / 17 / 17 / 15 | 24 / 26 / 26 / 25 |
| b_vec_qt | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 93 / 100 / 100 / 97 | 31 / 54 / 69 / 43 | 94 / 100 / 100 / 97 | 97 / 100 / 100 / 98 | 93 / 100 / 100 / 97 | 85 / 93 / 96 / 89 |
| b_hyb_qt | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 77 / 92 / 100 / 86 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 93 / 100 / 100 / 97 | 93 / 99 / 100 / 96 |
| c_dualvec | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 87 / 100 / 100 / 93 | 85 / 85 / 85 / 85 | 94 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 92 / 98 / 98 / 95 |
| c_all4 | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 93 / 100 / 100 / 97 | 97 / 100 / 100 / 98 |
```

### 4.2 Retrieval, translation by gemma4:e4b

The `a_*` rows do not depend on the translation and are identical to 4.1.

```
| system | fr>fr (n=15) | en>en (n=15) | fr>en (n=15) | en>fr (n=15) | exact (n=13) | hard (n=16) | cross (n=30) | same (n=30) | all (n=89) |
|---|---|---|---|---|---|---|---|---|---|
| b_fts_raw | 0 / 0 / 0 / 0 | 20 / 27 / 27 / 23 | 0 / 0 / 0 / 0 | 27 / 27 / 27 / 27 | 85 / 85 / 85 / 85 | 0 / 0 / 0 / 0 | 13 / 13 / 13 / 13 | 10 / 13 / 13 / 12 | 20 / 21 / 21 / 21 |
| b_vec_raw | 87 / 100 / 100 / 93 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 38 / 46 / 69 / 44 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 90 / 100 / 100 / 95 | 87 / 92 / 96 / 90 |
| b_hyb_raw | 87 / 100 / 100 / 93 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 85 / 92 / 100 / 90 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 90 / 100 / 100 / 95 | 93 / 99 / 100 / 96 |
| b_fts_qt | 13 / 13 / 13 / 13 | 20 / 27 / 27 / 23 | 7 / 7 / 7 / 7 | 27 / 27 / 27 / 27 | 77 / 77 / 77 / 77 | 0 / 0 / 0 / 0 | 17 / 17 / 17 / 17 | 17 / 20 / 20 / 18 | 22 / 24 / 24 / 23 |
| b_vec_qt | 87 / 100 / 100 / 93 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 38 / 46 / 69 / 44 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 90 / 100 / 100 / 95 | 87 / 92 / 96 / 90 |
| b_hyb_qt | 87 / 100 / 100 / 93 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 85 / 85 / 92 / 86 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 90 / 100 / 100 / 95 | 93 / 98 / 99 / 96 |
| c_dualvec | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 93 / 100 / 100 / 97 | 92 / 92 / 92 / 93 | 94 / 100 / 100 / 97 | 97 / 100 / 100 / 98 | 93 / 100 / 100 / 97 | 94 / 99 / 99 / 97 |
| c_all4 | 93 / 100 / 100 / 97 | 93 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | 92 / 92 / 92 / 93 | 94 / 100 / 100 / 97 | 100 / 100 / 100 / 100 | 93 / 100 / 100 / 97 | 96 / 99 / 99 / 97 |
```

### 4.3 Translation cost and entity errors (50 French documents)

| | qwen3:4b-instruct | gemma4:e4b |
|---|---|---|
| time per document, median (p90) | 8.2 s (10.1 s) | 4.4 s (6.9 s) |
| tokens per document, in / out | 834 / 600 | 748 / 579 |
| all 50 documents | 408 s | 231 s |
| numbers and dates lost | 9 of 610 (1.5%), 7 documents | 0 of 610 (0.0%) |
| capitalised names not found verbatim | 233 of 1193 (19.5%) | 225 of 1193 (18.9%) |

The name figure is an upper bound by construction. A script comparing each
flagged name with its nearest token in the translation shows the bulk are
correct English renderings (Padoue to Padua, Galilée to Galileo, Bosnie to
Bosnia, Etats-Unis to United States), inflected forms, and translated
capitalised common words (République, Conseil, Moyen Age). The audit is not
exhaustive; one confirmed loss was found by hand, the canal terminus
Marseillan dropped from the Toulouse translation. A deterministic check cannot
separate a correct rendering from a loss, so the bar's 10% line is judged on
the raw figure.

Lost numbers (qwen3): 500 000 rendered "500,00" (a zero dropped), the years
1792 and 1793, the ages 21 and 51, 1 300 000, and the year 2026 in a
measurement date; gemma4 kept all 610.

## 5. Verdict against the bar

Baseline `a_hybrid` recall@10 is 100% on same-language, cross-language, exact
and hard queries. There is no headroom for a +10 pp gain to appear.

**Dual embeddings: NO-GO.**

| condition | qwen3 | gemma4 | |
|---|---|---|---|
| 1. cross recall@10 at least +10 pp (`c_dualvec` vs `a_hybrid`) | 100 vs 100 (0 pp) | 100 vs 100 (0 pp) | fail |
| 2. same-language recall@10 loss at most 2 pp | 0 pp | 0 pp | pass |
| 3. exact-term recall@10 loss at most 2 pp | 85 vs 100 (-15 pp) | 92 vs 100 (-8 pp) | fail |
| 4. numbers and dates lost at most 2% | 1.5% | 0.0% | pass |
| 5. translation at most 60 s per document | 8.2 s | 4.4 s | pass |

**English canonical graph entities and tags: NO-GO as specified.**

| condition | qwen3 | gemma4 | |
|---|---|---|---|
| 1a. numbers and dates lost at most 2% | 1.5% | 0.0% | pass |
| 1b. names not found at most 10% (upper bound) | 19.5% | 18.9% | fail on the raw figure |
| 2. pivot vector leg cross recall@10 at least +10 pp over `a_vec` (`b_vec_qt`) | 100 vs 100 | 100 vs 100 | fail |
| 3. cost limit | 8.2 s | 4.4 s | pass |

Condition 2 fails for lack of headroom, not because English labels hurt. This
measurement tests retrieval only; it does not test whether FR and EN mentions
of one entity merge into one graph node, which is the actual case for an
English canonical entity layer. If that layer is revisited, its evidence is a
merge test on FR/EN entity pairs, not these retrieval numbers.

## 6. What the numbers say

- The current embedder already crosses the language gap on this corpus. FR to
  EN and EN to FR vector recall@10 is 100% with the original text and no
  translation; recall@1 is 87 to 93%.
- The pivot moves only rank 1. `c_all4` (both indexes, four legs) raises
  cross-language recall@1 from 90% to 100% and MRR from 95 to 100, with either
  translator. That is 3 of 30 queries, inside the noise of a 30-query group,
  and recall@10 does not change.
- The pivot hurts exact French terms when it replaces the original.
  `b_hyb_qt` exact recall@1 is 77% (qwen3) and 85% (gemma4) against 100% for
  `a_hybrid`: translation renders names differently (Arvernes to Arverni) and
  the query translation does not always follow. FTS on the original text must
  stay. `c_dualvec` and `c_all4` keep it, but `c_dualvec` still loses 8 to 15
  pp on exact recall@10 because the pivot vector leg ranks translated
  near-misses above the literal match.
- Vector search alone finds French terms poorly: exact-term recall@10 is 69%
  for `a_vec`, against 100% for FTS on the original (13 of 13, accent-less
  spellings included). The FTS leg is what makes French names findable.
- The FTS leg is blind to question-form queries. The driver joins every query
  token with AND and does no stop-word removal, so a sentence matches only a
  document holding all its words: `a_fts` recall@10 is 0% on French questions
  and 27% on English ones (4 of 15 questions had every word in the target
  document). For natural-language questions the hybrid score is, in practice,
  the vector leg alone. This stands independent of the pivot decision.
- Translating the query does not rescue pivot FTS: with the query translated,
  `b_fts_qt` finds 7 to 13% of FR to EN questions (same AND behaviour).

## 7. Limits

- 100 documents of distinct topics, each cut to 3000 characters: easy for a
  strong multilingual embedder. Absolute numbers do not transfer to an
  instance with many near-duplicate or overlapping notes; a corpus with real
  distractors could open the headroom this one lacks. The harness runs on any
  fixture set of the same shape.
- One chunk per document, as ctxt embeds today (chunk 0 of the projected
  text). Multi-chunk documents were not measured.
- Queries written by hand from knowledge of the articles; entity-centric.
  Group sizes of 13 to 16 mean one query is 6 to 8 pp.
- Translation and query translation use the same model; a different query
  translator was not tried. The reranker boosts (mentions, backlinks) are not
  in the loop; the corpus has no edges.
- Public Wikipedia text only. No private or instance data was used.

## 8. Reproduce

```
go build -tags fts5 -o xlang-eval ./internal/eval/xlang/cmd/xlang-eval
./xlang-eval fetch -work "$WORK" -lock          # public text, 100 articles
./xlang-eval validate -work "$WORK"             # exact terms present in text
./xlang-eval translate -work "$WORK" -model qwen3:4b-instruct-2507-q4_K_M
./xlang-eval run -work "$WORK" -model qwen3:4b-instruct-2507-q4_K_M
```

`-ollama` selects the endpoint (default `http://127.0.0.1:11435`). The runner
checks `/api/version` before each call and waits and retries when the endpoint
drops. Corpus text is cached in `$WORK` and is not committed; the lock file
records URL, revision, character count and SHA-256 per document, license
CC BY-SA 4.0.
