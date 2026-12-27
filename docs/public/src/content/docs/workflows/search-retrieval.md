---
title: "Workflow: Search and Retrieval"
description: Retrieve high-signal context quickly while keeping a deterministic path for repeatable analysis.
---

## Goal

Retrieve high-signal context quickly while keeping a deterministic path for repeatable analysis.

## Scope

- NLQ and structured query filtering
- Multi-strategy retrieval (metadata, FTS, vector, graph, registry)
- Explanations, saved searches, history, alerts

## Primary stories

- `US-0016` to `US-0021`
- `US-0051` to `US-0055`
- `US-0061`
- `US-0037`, `US-0038`

## Prerequisites

1. Content is ingested and completed in the job queue.
2. You can run both semantic (`ctxt find`) and structured (`ctxt list`) queries.
3. You can inspect object details (`ctxt open`).

## Query modes in current runtime

1. Semantic mode for exploration: `ctxt find "<natural language question>"`
2. Structured mode for deterministic retrieval: `ctxt list --q "<query-expression>"` plus explicit filters

Story-target note: `US-0037`/`US-0038` describe explicit query-schema and RSQL contracts that may be introduced or refined beyond current runtime behavior.

## Procedure

### Step 1: Start with semantic retrieval

```bash
ctxt find "recent decisions about checkout conversion"
ctxt find "authentication incident patterns" --limit 10
```

Apply profile context:

```bash
ctxt find "pricing rollout risks" --profile growth --limit 10
```

### Step 2: Narrow with structured filters

Type/date/tag filters:

```bash
ctxt list --type url --since 2026-02-01 --limit 20
ctxt list --tagged checkout --limit 20
ctxt list --tagged checkout,pricing --since 1w
ctxt list --tagged +checkout,pricing --since 30d
```

`--tagged` takes several tags, requires a tag with a leading `+`, and ranks results matching more of the listed tags first; `--since`/`--until` take `3d`, `1w`, `1M`, `yesterday`, dates and timestamps. See [`tag-and-date-filters.md`](./tag-and-date-filters.md).

Query-language filters:

```bash
ctxt list --q "type==url;tag=in=(checkout,pricing)" --limit 20
ctxt list --mention @project.checkout-redesign --since 2026-02-01 --limit 20
```

### Step 3: Validate top results

Inspect candidate objects:

```bash
ctxt open <object_id>
ctxt open <object_id> --output json
```

Check:

1. Source and timestamp relevance
2. Mention/tag alignment with the query intent
3. Pipeline/source type appropriateness

Result missing or ranked oddly? See every candidate the search considered, with its scores and why it was cut:

```bash
ctxt find "recent decisions about checkout conversion" --graph
```

Details: [`search-graph.md`](./search-graph.md)

### Step 4: Iterate toward a stable query

1. Start broad in semantic mode.
2. Move to structured filters when relevance improves.
3. Keep final structured query string for repeatability.
4. Re-run and compare top results to verify stability.

### Step 5: Prepare retrieval for downstream composition

Use structured filters to produce a bounded input set before running `ctxt compose`.

## How full text reads your query

You can type a question or a few keywords. Question and grammar words ("what", "the", "de", "der") are set aside; the rest are content words. Full-text results come in this order:

1. Objects holding every word of the query.
2. Objects holding every content word.
3. Objects holding any content word.

An object is never returned for sharing only grammar words with your query, and an object from a later step never goes above one from an earlier step. Tags selected with `--tagged` order results within a step. A query made only of grammar words ("what is it") needs all of them.

Which words are set aside:

- Common articles and prepositions of French, Spanish, German, Italian, Portuguese and Arabic (`de`, `du`, `la`, `les`, `der`, `el`, `il`, …), and an elided article (`l'`, `d'`, `qu'`).
- The other grammar words of one language: the one the query is clearly written in, English when unsure (`or`, `our`, `he`, `she`, `his` and `her` among them). A short query may not be clear: "die Miete" keeps "die", while "die Kündigung" reads as German.
- Words typed in capitals (`IT`, `MIT`, the `D` in `vitamin D`) and a letter in brackets (`(a)`) are always content. `I` and `A` alone are not.

In lower case, a word that is also grammar is set aside, even where you meant something else by it: `it` in `it policy`, `un` in `un sanctions`, `du` in `du command`, `des` in `des encryption`, `ein` in `ein number`, `or` in `prix de l'or`. Objects holding every word still come first; after them come those holding only the other words. Type an acronym in capitals (`UN`, `DU`, `DES`, `EIN`) to keep it.

Two things stay exact:

- A code or reference written without spaces (`QX-7731-A`, `4.2(b)`, `refresh-token`) keeps its parts together in steps 2 and 3. In step 1, as typed, the parts may be anywhere in the object.
- A query holding double quotes or `« »` needs every word. It is not a phrase search: the words may appear in any order.

In the default hybrid mode, step 3 applies only when the semantic half can't run. When it runs, full text adds two narrower steps after step 2 instead:

- objects holding a code or reference your query names, when at most ten objects hold it. A code is a word that starts with a letter and has at least three digits (`SUP-4411`, `E4021`, `QX-7731-A`, `v2.14.3`), or a numbered clause (`4.2(b)`). Other words with digits (`2nd`, `3.5`, `24/7`, `Q3`, dates, amounts) are ordinary words. The first five codes of a query are looked up;
- objects holding most content words: three in four, at most two missing. A query of fewer than four content words needs all of them. Of a longer query, the twelve longest words are read.

Two things follow:

- A question that full text alone would answer through a smaller share of its words can be missed, if semantic search ranks it low. A looser step would put objects sharing only a name or a common word above the semantic hits, most of all when your query and your objects are in different languages.
- Objects not embedded yet (during an embedding backfill, for example) are found by full text only when they hold every content word of the query, a rare code it names, or most of its content words.

Words are not stemmed, so "settle" does not match "settled".

`ctxt content --query` selects what to generate from, so it reads step 1 only: every word.

## Outputs to validate

- Result relevance for top results
- Explanation payload correctness
- Stable result order for deterministic queries
- Query and filter set is reusable by other users/agents

## Common failure modes

### `find` prints `notice: semantic search unavailable (...)`

- Results are full-text only. The status in parentheses says why; `no_default_model` means no embedding model is set up yet.
- Set one up: [`semantic-search.md`](./semantic-search.md). All statuses: [Search fallback notice](../operations/embeddings.md#search-fallback-notice).

### Too many irrelevant semantic matches

- Add profile context and reduce limit.
- Switch to structured filters (`--type`, `--tagged`, `--since`, `--q`).

### Structured query returns nothing

- Remove one condition at a time.
- Verify underlying data exists with simpler `ctxt list` filters.
- Inspect a known object with `ctxt open` and adjust fields accordingly.

### Inconsistent repeated results

- Prefer explicit structured filters for high-stakes workflows.
- Avoid relying on broad semantic phrasing for deterministic use cases.

## Related references

- [`tag-and-date-filters.md`](./tag-and-date-filters.md)
- [`semantic-search.md`](./semantic-search.md)
- [`search-graph.md`](./search-graph.md)
- [`../reference/query-language-and-ranking.md`](../reference/query-language-and-ranking.md)
- [`../reference/api-cli-reference.md`](../reference/api-cli-reference.md)
- [`../troubleshooting/faq.md`](../troubleshooting/faq.md)
