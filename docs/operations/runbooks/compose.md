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
   conflicts, comparison, changes, timeline, decisions, faq, brief (the words
   are in `internal/compose/lexicon.go`); then the set's shape (two or more
   entities of one namespace that the question names: comparison; one short
   factual question: answer); else brief. The result's `selection` says which
   rule fired.
3. **The pool.** The statements about the question first (those of objects that
   mention an entity the question names), then the others. An `answer` reads
   the best 60. A `comparison` reads them interleaved by subject, so a cut
   keeps every subject. The other structures read all of them: up to 60 in one
   call, or by groups when the set is fatter than that or than `input_tokens`.
4. **The writer.** The model gets the numbered statements, their language and
   date, and the entity names in the output language, and returns
   `{section, statement, ids}`. It is told to restate one numbered statement (or
   several that say the same), never to quote, and never to write the numbers.
   Statements that disagree or replace one another open with the document's own
   words ("Sources disagree:", the update marker), in the output language.
5. **The code.** Statements with no valid number are dropped and counted; a
   pointer to a numbered statement ("as stated in source 12", "(32)") is taken
   out of the text. An id whose figures disagree with the sentence that cites
   it is dropped. A statement that only repeats quotes already on the page, or
   says nearly what an earlier one says, is not printed twice. Each remaining
   statement gets, from the stored claims, the quote (verbatim, in its own
   language, at most 300 characters cut at a sentence; a claim that quotes a
   clause is printed as the sentence of the object that holds it), its object,
   offsets, language (by name, in the output language) and date, printed as
   `[ref:object#claim]` under the quote.
6. **The check.** The written statements go through the language detector; a
   statement set not in the output language is asked for once more, then ships
   with the `language_mismatch` warning.

What the model never writes: a quote, an offset, a credit, a date of an entry
(a timeline entry's date is read by code from the passages it states, checked
against the sources: the earliest date its sentence and its passages both
state that is not later than the source's own, else the source's date), a
heading, a marker.

### The form of each structure

| Structure | The form | What code does for it |
|---|---|---|
| `answer` | "Answer" (one or two sentences), then "Supporting evidence" (up to four more), then the threads a statement states a side of, then at most 3 passages under "Also in the sources" | A third answer sentence spills into the evidence; a thread about something else is not shown |
| `brief` | A lead, then one subsection per aspect the writer names (at most 6 aspects, 3 statements each, labels that read alike merged), conflicts, updates | A lead the flat call did not write is asked for in a call of its own; the passages the writer left out are placed under the aspect they share a figure or a word with, else "Also in the sources" |
| `timeline` | Entries in strict chronology, each led by its ISO date (`2025`, `2025-05`, `2025-05-06`), at most 24, the dated passages the writer left out merged in at their date | The date is read from the passages; entries no date can be read for come last under "Undated" |
| `changes` | One heading, "What changed": each update thread as the earlier value then the current one with their dates, sources and quotes, then the writer's statements of change | Quotes of a thread's statements are labelled Earlier or Current by the thread's roles |
| `comparison` | One subsection per aspect (at most 6; aspects every subject has a statement for first), every subject listed under each in the same order, then "What differs" | A subject is read from what the sentence says, the entities it cites, and the document its passages come from; a subject the sources are silent on says so; each aspect's difference is written in a call of its own |
| `faq`, `decisions` | Questions as subsections; decisions in date order | |
| `conflicts` | Every thread with both sides, then the writer's own disagreements, then the open questions | |

### Contradictions and updates

Never resolved. A conflict thread prints under the conflicts heading with the
marker, the line "sources disagree", and each side in date order with its source
count, language, date and quote; a side whose quote the document prints already
prints its credit only. An update chain prints what it replaced, then the current
statement. A thread is shown when a written statement states one of its sides or
a quote of one is on the page; for an `answer` only the first. The claim linker
on a 4-billion-parameter model has modest recall, so every structure but
`conflicts` and `changes` also asks the writer, in a call of its own over the
best 40 statements, which of them disagree or replace one another: what it
answers is kept when two of the statements it cites each hold a figure the other
lacks, and prints under the same headings with both sides quoted. `conflicts`
asks the same of its main call.

### Folded passages

A writer drops facts. The first quote of the statements it was given and did
not state is placed into the document as it is, the quote and its credit and, if
the statement is in the output language, its own words (no model words
otherwise): in the aspect it shares a figure or a word with, at its date in a
chronology, else under "Also in the sources". A passage under 30 characters is
not placed. How many: 3 for an answer, 10 for a brief, 8 for a timeline, a FAQ
or a decision log, 6 for a comparison, none for `changes` and `conflicts`. They
are in `further` in the JSON. `trimmed` counts the written statements the bounds
of a section left out (`statements_trimmed`).

### Fat topics

More than 60 statements, or more than `input_tokens` of prompt, are written by
groups: by entity (by decade for timeline, changes and decisions), at most 8
groups, two at a time, then one call for the lead, then the call for relations;
threads stay whole in one group. Calls are capped at
`knowledge.compose.max_calls` (10), retries included, each bounded by
`call_timeout` (Ollama ignores a reply-token cap, so the clock cuts a model that
does not stop). A group whose call fails prints "section unavailable" and
`failures` says why; the request does not fail unless every group did.
`not_written` counts statements no call had room for. A comparison is never
written by groups: it reads the best 45 statements, balanced by subject.

## Reading what it leaves out

| Field | Meaning |
|---|---|
| `dropped` | written statements that cited nothing valid |
| `not_written` | statements of the set no call had room for (fat topic) |
| `warnings` | `language_mismatch`, `statements_dropped`, `statements_not_written`, `statements_trimmed`, `empty_set`, `call_cap_reached` |
| `unavailable`, `failures` | groups or sections whose call failed, and the reason |
| `withheld` | statements left out because the writer is hosted and their passages are classed |
| `further` | the passages placed as they are (folded) |
| `trimmed` | written statements the bounds of a section left out |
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

[Composition by form](../../analysis/2026-12-01-compose-structure.md) and the
[first measurement](../../analysis/2026-12-01-compose-eval.md): 4-billion-parameter
local writer, 40 requests under each of `en` and `fr`. The form of each
structure took the structure fit from 0.18 to 0.63 on the last judged run
(fact 0.75, overview 0.62, timeline 1.00, comparison 0.67, changed 0.33,
open 0.25); recall is 0.84 (en) and 0.80 (fr), updates surfaced 0.83 and 0.77,
contradictions surfaced 0.67 and 0.63, items quoted and attributed 0.79 and 0.75.
The claim links cover 2 of the 58 expected relations (the prefilter admits 12
of 40 pairs); the writer's relation pass is what surfaces the rest. The judge
is a free tier of 1,000 requests a day for the account: a run of 80 responses
by two judges uses 160.
