# Composed documents

`ctxt compose <structure> --about "<question>"`, `POST /api/v1/compose` and
the MCP `compose` tool write what the knowledge says about a question as a
structured document in the instance's language: every related object in every
language, each statement credited to its original passage, quoted verbatim in
the language it was written in. This runbook is how a document is built, what
the instance needs to write one, how to read what it leaves out, and how to
measure it. The design is
[ADR-087](../../decisions/ADR-087-consolidated-cross-language-knowledge.md)
section 5; the request and response are in the
[REST reference](../../api/api-rest.md#post-compose); the knowledge set it
writes from is [consolidate](consolidate.md).

## What it needs

| Need | Without it |
|---|---|
| A language model: `providers.llm` | `ctxt compose --about` exits 70 and says how to configure one; `--dry-run` still plans and prints why a real run is refused |
| Claims and claim links ([claims](claims.md)) | The set is `objects_only`, or conflicts are not detected (`link_coverage`); the document says how many claims were not checked for conflicts |
| The instance's `language` (default `en`) | The document is written in English; `--language` overrides per request |

A local model (a server on this machine or its private network) is always
allowed. A hosted model is used only for the owner (or with
`knowledge.compose.allow_hosted_for_shared`), only when the model catalog has a
price for it, and stops at the budget (`--budget`, default
`knowledge.compose.budget_usd`); passages of classed objects are never sent to
one, and `knowledge.compose.local_only` forbids it outright. `--dry-run` shows
the model, where it runs and the estimated cost before anything is sent.

## How a document is built

1. **The set.** `consolidate` runs for up to `knowledge.compose.pages` pages
   (5 of 60 statements by default), merged.
2. **The structure.** `--structure` wins. Otherwise the question is matched
   against the marker lists of every supported language, in this order:
   conflicts, comparison, timeline, decisions, faq, brief (the words are in
   `internal/compose/lexicon.go`); then the set's shape (two or more entities of
   one namespace that the question names: comparison; one short factual
   question: answer); else brief. The result's `selection` says which rule
   fired.
3. **The pool.** The statements about the question first (those of objects that
   mention an entity the question names), then the others. An `answer` reads the
   best 40. The other structures read all of them: up to 60 in one call, or by
   groups when the set is fatter than that or than `input_tokens`.
4. **The writer.** The model gets the numbered statements, their language and
   date, and the entity names in the output language, and returns
   `{section, statement, ids}`. It is told to restate one numbered statement (or
   several that say the same), never to quote, and never to write the numbers.
5. **The code.** Statements with no valid number are dropped and counted. An
   id whose figures disagree with the sentence that cites it is dropped. Each
   remaining statement gets, from the stored claims, the quote (verbatim, in its
   own language, at most 300 characters cut at a sentence; a claim that quotes a
   clause is printed as the sentence of the object that holds it), its object,
   offsets, language (by name, in the output language) and date, printed as
   `[ref:object#claim]` under the quote.
6. **The check.** The written statements go through the language detector; a
   statement set not in the output language is asked for once more, then ships
   with the `language_mismatch` warning.

What the model never writes: a quote, an offset, a credit, a date of an entry
(a timeline entry's date is the claim's `as_of`), a heading, a marker.

### Contradictions and updates

Never resolved. A conflict thread prints under the conflicts heading with the
marker, the line "sources disagree", and each side in date order with its source
count, language, date and quote. A side the writer did not restate prints its
quotes only. An update chain prints the current statement and what it replaced.
`conflicts` also asks the writer for disagreements the links did not find (the
claim linker on a 4-billion-parameter model has modest recall): they print as
conflicts with both sides quoted.

### Other passages

A writer drops facts. The passages of the statements it was given and did not
state print after the sections under "Other passages": the quote and its
credit, the ones about the question first and figures first, no model words (6
for an answer, 80 for the other structures; none for `conflicts`). They are in `further` in the JSON.

### Fat topics

More than 60 statements, or more than `input_tokens` of prompt, are written by
groups: by entity (by decade for timeline and decisions), at most 8 groups, two
at a time, then one call for the lead; threads stay whole in one group. Calls
are capped at `knowledge.compose.max_calls` (10), retries included, each bounded
by `call_timeout` (Ollama ignores a reply-token cap, so the clock cuts a model
that does not stop). A group whose call fails prints "section unavailable" and
`failures` says why; the request does not fail unless every group did.
`not_written` counts statements no call had room for.

## Reading what it leaves out

| Field | Meaning |
|---|---|
| `dropped` | written statements that cited nothing valid |
| `not_written` | statements of the set no call had room for (fat topic) |
| `warnings` | `language_mismatch`, `statements_dropped`, `statements_not_written`, `empty_set`, `call_cap_reached` |
| `unavailable`, `failures` | groups or sections whose call failed, and the reason |
| `withheld` | statements left out because the writer is hosted and their passages are classed |
| `further` | the passages printed under "Other passages" |
| `coverage` | the knowledge set's: `link_coverage`, `truncated_by`, `objects_only` |

## Measuring it

The consolidation eval ([baseline](../../analysis/2026-11-30-consolidation-eval-baseline.md))
asks the same 40 requests of every surface. The instance language is set per
run, so the language line is measured:

```sh
go build -tags fts5 -o /tmp/ceval ./internal/eval/consolidation/cmd/consolidation-eval
/tmp/ceval run -work $W -label p4b -ctxt ./bin/ctxt -dpkms ./bin/dpkms \
  -ollama http://127.0.0.1:11435 \
  -llm-model qwen3:4b-instruct-2507-q4_K_M -embed-model snowflake-arctic-embed2 \
  -surfaces find \
  -surface 'consolidate=find --consolidate {query} --server {server}' \
  -surface 'compose=compose --about {query} --server {server}' \
  -instance-config 'language={lang}'
JUDGE=1 aps run judge-cloud --quiet --no-redact -- /tmp/ceval score -work $W -label p4b \
  -judge-endpoint https://openrouter.ai/api/v1 -judge-key-env OPENROUTER_API_KEY \
  -judge-model nvidia/nemotron-3.5-super-vl:free \
  -judge-model2 nvidia/nemotron-3-ultra-550b-a55b:free
```

`-instance-config` restarts the scratch instance for `en` and then `fr`, so
every request is asked under each instance language. `-skip-ingest` reuses an
ingested instance; `-instance-label <label>` lets another run label ask it (the
instance lives under the label it was ingested with). `{structure}` in a
surface template is the structure of the request's intent (answer, brief,
timeline, comparison, conflicts), for a surface that names it instead of letting
the rules choose. A cloud judge sees only the public corpus and the responses;
score `find` and `consolidate` with the judge too, since the structure line
needs it.

## Measured

[Composition eval](../../analysis/2026-12-01-compose-eval.md): 4-billion-parameter
local writer, 40 requests under each of `en` and `fr`. Recall 0.86 (consolidate
0.90), precision 0.81, language 0.95, statements credited 0.93, items quoted and
attributed 0.85, fat topics 0.96; contradictions surfaced 0.57 and updates 0.78
(under the 0.80 bar, as consolidate's from the same links); structure fit by the
judge 0.18 (bar 0.80), which the larger local writer does not change. Mean 26 s
a request (fact lookup 2 to 12 s, fat brief 30 to 70 s); the 27-billion-parameter
writer takes 3 to 17 minutes.
