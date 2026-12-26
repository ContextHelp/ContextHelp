# Retrieval eval baseline, 2026-12-06

Baseline of the per-failure-class retrieval eval at `786f073f`.
Re-run on 2026-12-26 at `194cc6900`: every row of the scorecard was unchanged.
[After the search fixes](#after-the-search-fixes) gives the current numbers;
the scorecard and findings below describe the retriever before them.

## What it measures

The eval drives the real find path: `Service.Find` over a SQLite driver with
the sqlite-vec index, in three modes. `fts` is the full-text leg, `vector` is
the semantic leg, `hybrid` is what a default find returns. Vector and hybrid
modes run with `fallback_to_fts` off, so a leg that cannot run fails the eval
instead of being scored as full text.

Objects are ingested the way the product picks a pipeline: the content
selects `text.long` or `text.short`, and only `text.long` runs the sectioner.
Every corpus object has a heading, so all of them take `text.long`. The eval
runs only the sectioner and the embedding step of that pipeline. The tagger,
entity and metadata steps are not run, so tags and mentions are absent.

Embeddings are the 1024-dimension vectors of `snowflake-arctic-embed2`,
recorded once into xrr cassettes and replayed. The tests need no network.

- Corpus: `internal/eval/classes/fixtures/corpus.yaml`, 37 synthetic
  contract-like and inventory-like objects.
- Queries: `internal/eval/classes/fixtures/queries.yaml`, 25 queries in five
  classes plus 3 control queries (verbatim sentences every leg must answer).
  A test checks that no paraphrase query shares a content word with its
  target.
- Run: `make eval-retrieval` (`EVAL_DETAIL=1` lists each query's ranking).

Metrics: recall@5 is the mean share of expected objects in the first 5.
MRR is the mean of 1/rank of the first expected object (ranking depth 10).
A false match is a must-not-outrank object that scores strictly better than
the right object (ranks above it, on legs that report no score), or sits in
the first 5 when the right object is missing. A tie is a must-not-outrank
object with exactly the right object's fused score and leg contributions (in
the baseline below, fused score alone). Ties are neither credited
nor blamed, and tied objects share the midpoint of their ranks in MRR. `empty`
counts queries a leg answered with no results.

This eval measures search only. It does not measure generation: the 6,000
character cap on packed answer text (`maxObjectChars`) clips what the model
reads, not what search indexes.

## Scorecard

| class | leg | queries | recall@5 | MRR | false matches | ties | empty |
|---|---|---|---|---|---|---|---|
| paraphrase | fts | 5 | 0.00 | 0.00 | - | - | 5 |
| paraphrase | vector | 5 | 0.80 | 0.73 | - | - | 0 |
| paraphrase | hybrid | 5 | 0.80 | 0.73 | - | - | 0 |
| identifier | fts | 7 | 1.00 | 0.93 | 1 | 0 | 0 |
| identifier | vector | 7 | 0.86 | 0.49 | 8 | 0 | 0 |
| identifier | hybrid | 7 | 1.00 | 0.79 | 1 | 3 | 0 |
| table cell | fts | 6 | 0.83 | 0.83 | 0 | 0 | 1 |
| table cell | vector | 6 | 1.00 | 0.92 | 1 | 0 | 0 |
| table cell | hybrid | 6 | 1.00 | 1.00 | 0 | 0 | 0 |
| multi-section | fts | 3 | 0.00 | 0.00 | 0 | 0 | 3 |
| multi-section | vector | 3 | 1.00 | 1.00 | 0 | 0 | 0 |
| multi-section | hybrid | 3 | 1.00 | 1.00 | 0 | 0 | 0 |
| long document | fts | 4 | 0.50 | 0.50 | 0 | 0 | 2 |
| long document | vector | 4 | 0.50 | 0.46 | 2 | 0 | 0 |
| long document | hybrid | 4 | 0.75 | 0.67 | 1 | 0 | 0 |
| control | fts / vector / hybrid | 3 | 1.00 | 1.00 | - | - | 0 |

## Findings

1. **The FTS leg returns nothing for any natural-language question.** It
   ANDs every query token with no stopword handling. All 5 paraphrase
   queries, the natural table question, all 3 multi-section questions and
   both natural long-document questions came back empty on `fts`. Keyword
   queries work.
2. **The vector leg does not embed the query as typed.** Both the vector and
   the hybrid leg embed `search.DecomposeQuery(query, 2)`, which drops tokens
   under 3 characters and stopwords. Measured: `NT-ERR-GAP` is embedded as
   `ERR GAP` (the `NT` is gone); `Section 4.2(b) suspend deliveries` as
   `Section 4.2 suspend deliveries` (the `b` that tells 4.2(b) from 4.2(a) is
   gone); `Northline heavy zone 27` as `Northline heavy zone` (the zone is
   gone); `Tamarack-9 manifests kept` as `Tamarack manifests kept`. Short
   identifier parts never reach the embedding model.
3. **Identifiers: with equal leg weights, an exact tie between the legs is
   broken by object id.** For `4.2(b)`, `NT-ERR-GAP` and `QX-7731-A` the two
   legs rank the right object and the decoy in swapped order (1 and 2, 2 and
   1). The default weights are equal, so both get the same fused score, and
   the reranker breaks the tie by ascending id
   (`internal/ranking/reranker.go`, `sortResults`). With real ids the winner
   is arbitrary. The scorecard reports these as ties (3 on hybrid) rather
   than crediting or blaming the id order. One real hybrid false match
   remains: for `QX-7731-B` the stock note outranks the part on the FTS leg
   and on the vector leg, so hybrid ranks it first. Vector alone has 8 false
   matches over 7 queries and misses `4.1`.
4. **Long documents: past the embedding cut only full text finds the fact,
   and inside it the vector leg often misses.** The embedding model takes
   the first 8,184 bytes; the cassette request for the long object ends
   before `Tamarack-9`. The FTS leg finds that fact with keywords. The
   vector leg also ranks the object first for the keyword query, but that is
   topical similarity, not the fact (it is not in the embedded text). The
   fact at 6,600 characters is inside the embedded text, yet the vector leg
   misses it for both queries and ranks the short datasheet first; the long
   object is mostly filler. Hybrid recovers it only when the FTS leg also
   matches (keywords).
5. **Paraphrase is carried by the vector leg alone, and one miss remains.**
   "How long does the buyer have to settle a bill from the supplier?" ranks
   the payment clause 7th on `vector` and `hybrid`.
6. **Table cells and multi-section answers are fine at object level.**
   Every vector and hybrid query finds the right object. Queries that give
   only a cell value and its column (`heavy rates 41.70`,
   `standard rates 20.50`) are answered by full text through the number; the
   vector leg alone ranks the wrong carrier first for the standard-rate one.
   This eval is object-level: it does not show whether the right row or
   section surfaced.

## After the search fixes

2026-12-26, same corpus, queries and recorded embeddings. Three changes:

- Full text reads a query four ways, in order: every word, every content
  word, any content word, any typed word. A word of several parts keeps all
  of them; a quoted query is not relaxed. In hybrid mode the any-word
  readings run only when the vector leg cannot. Content words are what is
  left after the grammar words of one language (English when unsure);
  capitals and bracketed letters stay.
- Equal hybrid scores go to the better full-text contribution, then the
  vector one, then the id.
- Content generation's scope query still requires every word.

| class | leg | recall@5 before | after | MRR before | after | false matches before | after |
|---|---|---|---|---|---|---|---|
| paraphrase | fts | 0.00 | 0.40 | 0.00 | 0.25 | - | - |
| paraphrase | vector | 0.80 | 0.80 | 0.73 | 0.73 | - | - |
| paraphrase | hybrid | 0.80 | 0.80 | 0.73 | 0.73 | - | - |
| identifier | fts | 1.00 | 1.00 | 0.93 | 0.93 | 1 | 1 |
| identifier | vector | 0.86 | 0.86 | 0.49 | 0.49 | 8 | 8 |
| identifier | hybrid | 1.00 | 1.00 | 0.79 | 0.93 | 1 | 1 |
| table cell | fts | 0.83 | 1.00 | 0.83 | 1.00 | 0 | 0 |
| table cell | vector | 1.00 | 1.00 | 0.92 | 0.92 | 1 | 1 |
| table cell | hybrid | 1.00 | 1.00 | 1.00 | 1.00 | 0 | 0 |
| multi-section | fts | 0.00 | 1.00 | 0.00 | 1.00 | 0 | 0 |
| multi-section | vector | 1.00 | 1.00 | 1.00 | 1.00 | 0 | 0 |
| multi-section | hybrid | 1.00 | 1.00 | 1.00 | 1.00 | 0 | 0 |
| long document | fts | 0.50 | 1.00 | 0.50 | 0.88 | 0 | 1 |
| long document | vector | 0.50 | 0.50 | 0.46 | 0.46 | 2 | 2 |
| long document | hybrid | 0.75 | 0.75 | 0.67 | 0.67 | 1 | 1 |
| control | all | 1.00 | 1.00 | 1.00 | 1.00 | - | - |

Identifier hybrid has 0 ties (3 before). The long-document `fts` false match
is new: the question about the Halvorsen gasket used to return nothing and
now ranks the coupling datasheet above the handbook. The scorecard test holds
these numbers as floors.

The text-short ben suite (`make ben`) moves from recall@5 0.71 (6 of 23
queries finding nothing) to 0.99, against its floor of 0.85.

Still open:

- Paraphrase queries share no content word with their targets: the two
  `fts` now answers, it answers through grammar words, which is chance, not
  meaning. Stemming is absent, so "settle" misses "settled".
- Objects not embedded yet get no any-word matching in hybrid mode.
- A question whose answer lies past the embedding cut is found in `fts` mode
  but not by hybrid when the vector leg runs. Letting one-word and two-word
  matches into the fused ranking lifts that and lowers paraphrase and other
  natural-question rows, since rank fusion puts any object both legs return
  above the vector leg's best hit.
- The embedded query still drops short identifier parts (finding 2).
- The sectioned-object double indexing below is unchanged.

## Observation: a sectioned object is indexed twice

The sectioner writes a root summary node holding the whole raw text and one
section node per heading holding the same text again. The index projection
joins every distinct node text, and only identical text is merged, so a
sectioned object appears twice in the FTS body and in the embedding input.
Measured on the cassettes: `handbook-yard` is 4,603 bytes raw and 9,180
bytes of embedding input (cut to 8,184 by the provider); `handbook-ops` is
12,181 raw and 24,315 embedded. The raw text comes first, so the duplicate does
not move the cut earlier; it doubles the embedding input and the term
counts in the FTS body.

## Limits

- Object-level scoring only; no node or chunk level.
- Corpus is small (37 objects), so recall@5 saturates easily. The MRR,
  false-match and tie columns carry the signal.
- SQLite only. A Postgres run needs a Postgres-backed driver in the rig in
  place of `storageutil.NewTestDriver`, the `integration` build tag and the
  `POSTGRES_*` environment. The Postgres full-text leg uses the same token
  set (`ftsq.ForPostgres`), so the full-text rows should agree; that is
  unverified.
- The cassettes hold the corpus and query embeddings. Changing a corpus
  text or a query needs a re-recording against an Ollama serving the same
  model, then replacing the `/api/show` response (`http-2d96a388.resp.yaml`)
  with the scrubbed copy under `internal/jobs/testdata`, because the
  recorder does not scrub the recording host's paths:

      XRR_MODE=record XRR_OLLAMA_UPSTREAM=http://<host>:11434 \
        go test -tags fts5 -count=1 -run TestScorecard ./internal/eval/classes/

## CI

The eval is an ordinary `go test` under the `fts5` tag: it needs no ben, no
network and no database server. `TestRealRetrieverPassesControls` fails when
the retriever returns nothing and `TestScorecardHoldsItsFloors` when a class
and leg drops. In `.github/workflows/ben.yml` the vector suite runs only when
an endpoint is configured; the ben suites still need ben. `make ben` now runs only the hermetic text-short
suite; `make ben-vector` is manual and needs
`CTXT_RECALL_EMBEDDING_ENDPOINT`.
