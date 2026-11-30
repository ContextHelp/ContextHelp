# Cross-language retrieval: original chunks vs English pivot layer

**Date:** 2026-11-30
**Harness:** `internal/eval/xlang` (library) and `internal/eval/xlang/cmd/xlang-eval` (runner)
**Status:** bar fixed before the first run; results below the bar section.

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
