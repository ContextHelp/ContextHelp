# Consolidated retrieval

`ctxt find "<query>" --consolidate`, `POST /api/v1/consolidate` and the MCP
`consolidate` tool answer "what do we know about this?" as one bounded set of
statements instead of a list of objects: every related object in every
language, duplicates merged, conflicts kept together, each statement with the
passages that state it, verbatim and in the language they were written in.
This runbook is how the set is built, how to read its coverage, which knobs
bound it, and how to measure it. The design is
[ADR-087](../../decisions/ADR-087-consolidated-cross-language-knowledge.md)
section 4; the request and response are in the
[REST reference](../../api/api-rest.md#post-consolidate).

## What it reads

| Source | Used for | When it is missing |
|---|---|---|
| Hybrid search, top 20 objects | the seed: what the query is about | the vector leg may be off (no embedding model); the seed is then full-text only and `semantic` says why |
| `entity_labels` (every language) | linking the query's words to entities; the labels that widen the full-text leg | no entity is linked; the set expands from the entities the seed objects mention |
| `claim_index` and the claim nodes | the statements, with quote and offsets | the object contributes passages of its text instead (`basis: objects_only`) |
| Claim links (`duplicates`, `complements`, `supersedes`, `contradicts`) | merging duplicates, threads of conflicts and updates | `link_coverage: none`; every claim stays its own statement and no conflict is shown |

Everything is read through the caller's viewer. A restricted viewer gets the
claims of the objects it sees, as they are rendered for it, the labels whose
source object it sees, and a link only when it sees both claims. A viewer
without the entities capability links no entity and gets passages of the seed
objects only (`basis: objects_only`).

## How the set is built

1. **Seed.** The hybrid search, 20 objects. The full-text leg reads the
   query's content words (function and question words of the query's language
   removed) plus every language's labels of the entities the query names, and
   matches any of them, ranked by bm25. `ctxt find` without `--consolidate`
   still requires every token.
2. **Entities.** At most 5 entities from the query: word n-grams matched on
   the folded label, longest name first, never two names over the same words.
   Then the entities the seed objects mention, by seed frequency and rarity,
   to 8 in all. An entity mentioned by more than 20% of the objects (and at
   least 5) is a hub: listed in `hub_skipped`, never expanded.
3. **Claims.** Each entity's claims in every language (a merged entity answers
   for the names merged into it), then one hop over claim links. At most 400
   candidates; a conflict partner joins over the cap.
4. **Statements and threads.** Duplicates (linked, or the same quote) become
   one statement with several evidence entries. `supersedes` and
   `contradicts` link statements into a thread. A thread is returned whole
   or not at all, whatever the bounds.
5. **Rank and bound.** A statement scores on its object's seed score, how
   many of the query's and the entities' words it holds, the weight of its
   entity, and the number of independent objects. A page holds 60 statements,
   3 evidence entries each, 5 statements of one object that the query is not
   about (an object that mentions an entity the query names, or both search legs
   returned and holds its label, is on topic and is not cut by that bound). What
   does not fit is on the next page (`next`); the CLI follows `next` for 5 pages
   by default (`--pages`).

## Reading the coverage

| Field | Meaning |
|---|---|
| `basis` | `claims`, `objects_only` (no claim stored, or the viewer sees no entity), `mixed` |
| `link_coverage` | `none`: no link touches the set, so duplicates across sources and conflicts are not detected. `partial`: links exist but not every object's claims are marked fully linked. `full`: every object is marked |
| `truncated`, `truncated_by` | `candidates` (400 cap), `statements` (page bound), `per_object`, `evidence` (3 per statement) |
| `thread_overflow` | statements a page carries beyond its bound only to keep a thread whole |
| `claims_truncated_objects` | objects whose claim layer an extraction cap cut: their tail is not in the set as claims |
| `objects_only` | objects that contribute passages, not claims |
| `hub_skipped` | entities too common to expand |

Objects without claims come from before `claim_extractor` or from pipelines
without it; `ctxt upgrade rederive` makes their claims. Links come from the
claim linker; until it has run over an object the set is `partial` or `none`
for it.

## Bounds

`knowledge.consolidate.*` in the [configuration
reference](../../ctxt/configuration.md#consolidated-retrieval): `seed`,
`max_query_entities`, `max_entities`, `hub_fraction`, `max_candidates`,
`max_statements`, `max_evidence`, `max_per_object`. A request's `limit`
overrides `max_statements` for its page.

## Translation

`--translate` (`"translate": true`) adds `text_main` to each statement not in
the output language: the instance's language model writes it, one call per 20
statements, at most `knowledge.compose.max_calls` calls, under the same local
and hosted rules as [compose](compose.md). `translation.status` is `ok`,
`partial` (the notice counts what a failed batch, the call cap or a classed
passage left out) or `unavailable` (no model, hosted denied, budget). The
quote of a statement is never translated.

## Measuring it

Composing on top of the set is in [compose](compose.md). The consolidation eval ([baseline](../../analysis/2026-11-30-consolidation-eval-baseline.md))
asks the same 40 requests of any surface. For this one:

```sh
go build -tags fts5 -o /tmp/ceval ./internal/eval/consolidation/cmd/consolidation-eval
/tmp/ceval run -work $W -label p4a -ctxt ./bin/ctxt -dpkms ./bin/dpkms \
  -ollama http://127.0.0.1:11435 \
  -llm-model qwen3:4b-instruct-2507-q4_K_M -embed-model snowflake-arctic-embed2 \
  -surfaces '' -surface 'consolidate=find --consolidate {query} --server {server}'
/tmp/ceval score -work $W -label p4a -no-judge
```

`-skip-ingest` reuses the scratch instance of the label (ingestion of the 63
documents takes about 40 minutes on a 4-billion-parameter local model). The
language, credit and structure lines belong to the writer (compose), not to
this surface.

## Measured (consolidation eval, 63 documents, 40 requests, local 4B model)

Fresh instance with the current pipeline (entity_extractor v4, claim_extractor,
claim_link jobs run at ingest, then `ctxt entity merge --auto --semantic --yes`:
25 merges). Deterministic lines only (`-no-judge`). `find --consolidate` reads
up to 5 pages of 60 statements (`--pages`); no request reached the budget (most
statements returned: 214).

| surface | item recall | en / fr | document precision | contradictions | updates |
|---|---|---|---|---|---|
| `find` | 0.98 | 1.00 / 0.94 | 0.48 | 0.00 | 0.00 |
| `compose` | 0.36 | 0.41 / 0.38 | 0.94 | 0.00 | 0.00 |
| `find --consolidate` | 0.91 | 0.91 / 0.86 | 0.73 | 0.56 | 0.67 |
| same, instance without the entity merge | 0.87 | 0.91 / 0.78 | 0.72 | 0.56 | 0.60 |

Per intent (recall / precision): fact 0.92 / 0.66, overview 0.95 / 0.81,
timeline 0.75 / 0.75, comparison 0.93 / 0.66, changed 0.88 / 0.65, open 1.00 /
0.85. Link coverage was `full` for 29 of 40 requests and `none` for 11 (no link
or marker touched the set). Language, credit and structure lines belong to
compose.
