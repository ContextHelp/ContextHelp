# ADR-087 – Consolidated Cross-Language Knowledge: Language-Neutral Entities, Claim Links and Intent-Aware Composition

> **Status:** Proposed
> **Date:** 2026-11-30
> **Author:** jadb
> **Applies to:** dPKMS (pipeline, storage, jobs, HTTP/MCP API), ctxt (CLI)
> **Supersedes:** None
> **Amends:** ADR-025 (answers are translated at answer time; no stored translations), ADR-029 (entity labels and merge by redirect)
> **References:** ADR-013, ADR-025, ADR-029, ADR-049, ADR-063, ADR-068, ADR-070, ADR-071, ADR-077, ADR-080, ADR-085, ADR-086, `docs/analysis/2026-11-30-xlang-pivot-retrieval.md`, `docs/dpkms-or-ctxt.md`

---

## Context

One topic's knowledge is often split across languages: a French source can complete, update or contradict an English one. A person asking about the topic wants the consolidated knowledge: every related node in every language, structured for what they asked, written in the instance's main language (configurable, default English), each statement credited to its original passage quoted in its original language. For a fat topic spread over many documents no single document is the answer.

What the code does today:

| Area | Today | Where |
|---|---|---|
| Document language | Detected on the fly from function words, 7 languages, `unknown` on short or tied text; never stored. Used to make ingest derivations (section summaries, tags, graph text) follow the document language, and by rederive to count stale objects per language | `internal/doclang/doclang.go:32-36,66`; `internal/pipeline/steps/graph_extractor.go:35`, `tagger.go:205`, `sectioner.go:103`; `internal/rederive/backfill.go:42-52` |
| Entities | One row per slug (`@namespace.slug`, the primary key); `Title`, flat `Aliases`. Resolution is exact string match on slug, then exact match on an alias via a full `json_each` scan. An unresolved mention gets a thin placeholder titled from the slug. The slug is written by the model in the document's language | `internal/storage/types.go` (`Entity`); `internal/storage/sqlite/entities.go:199-226`; `internal/storage/mention_entities.go:20-44`; `internal/pipeline/steps/entity_extractor.go:97-100` |
| Extraction window | Entity extraction reads the first 2000 characters, graph extraction the first 4000 bytes: a fat document is mostly unread | `entity_extractor.go:92-96`; `graph_extractor.go:112-115` |
| Graph | Intra-object `ObjectGraph` (JSON, nodes `summary`, `tag`, `decision`, `open_question`, `artifact`, `section`, `entity_mention`) owned by the object; inter-object `edges` table. Node ID is `<objectID>/<type>/<ordinal>`. Steps stamp what they add (`produced_by`) | `internal/storage/node_identity.go:17-47`; `internal/storage/graph_provenance.go:9`; ADR-049, ADR-063 |
| Claims | No claim concept. `claim` in the code means a worker claiming a job. The nearest things are `decision` and `open_question` nodes (text only, no passage, no offsets) and a section's text | `internal/storage/jobs`; `graph_extractor.go:157-216` |
| Typed links | Object-to-object only, created by hand (`ctxt link create`): `extends`, `contradicts`, `supersedes`, `supports`, `related-to`, `derived-from` with inverses | `internal/graph/linktypes.go:9-48`; `cmd/ctxt/cmd/link.go` |
| Retrieval | Hybrid: FTS pool 50 plus vector pool 50, RRF `weight/(k+rank+1)`, k=60, then additive reranker (mention count, direct and 2-hop backlinks, word overlap). One vector per object (chunk 0 of the projected text) | `internal/service/service.go:2299-2380`; `internal/ranking/reranker.go:97-188`; `internal/projection/projection.go:109` |
| Query expansion | FTS query is expanded with object aliases only; there is no entity-label expansion. Query-mode detection and stop-word stripping are English only | `internal/search/alias_expand.go:11-66`; `query_decompose.go:11-17`; `query_mode.go:27-35` |
| Progressive retrieval | `retrieval.Workflow` (category, item, resource tiers) and its HTTP handler exist but are not routed or called | `internal/retrieval/workflow.go:43`; `internal/server/http/handlers_retrieve.go:30` |
| Compose | `ctxt compose brief|plan|summary|draft` is client-side formatting: it lists the 100 most recent objects the filters select, concatenates one snippet per object under its ID, adds `[ref:ID]` citations. No query, no model, no language | `cmd/ctxt/cmd/compose.go:137,188`; `internal/composition/composition.go:34-122`; `internal/citation/citation.go:41,102` |
| Answer surface | None. MCP exposes `search` and `schema` only | `internal/mcp/server.go:80-83`; `docs/dpkms-or-ctxt.md` |
| i18n config (before this change) | `i18n.preferred_languages` (default `["en"]`), `enabled`, `auto_translate`, `translate_tags` existed and were only printed by `config show`; nothing read them | `internal/config/config.go:1292-1297,1756-1760`; `cmd/ctxt/cmd/config.go:308-311` |
| Rederive | A pipeline signature (ordered `step@version` plus models) marks stale objects; the daemon re-derives them on stored content when the pipeline calls only local models, defers hosted ones; counts by step and language; originals untouched | ADR-070, ADR-086; `internal/rederive/decide.go:76-130`, `backfill.go:23-100` |

Measured on the previous track (`docs/analysis/2026-11-30-xlang-pivot-retrieval.md`): the current multilingual embedder already crosses the language gap at the object level (FR to EN and EN to FR vector recall@10 = 100% with no translation); an English pivot layer is NO-GO (no headroom; it hurts exact French terms); FTS must stay on the original text; the FTS leg is blind to question-form queries because the driver joins tokens with AND (§6); the entity result is explicitly "revisit with a merge test on FR/EN entity pairs, not retrieval numbers" (§5). Retrieval of objects is therefore not the gap. The gaps are: identity (the same entity is two rows), statements (nothing is addressable below the object), relations between statements, and a surface that assembles and writes the result.

## Decision

Add four things, none of which stores a translation or changes how originals are stored or embedded:

1. **Instance main language**, a validated setting (default `en`) with a per-request override, used only by the surfaces that write for a person.
2. **Language-neutral entities**: the slug stays the opaque, never-rewritten identity; labels per language live in a new table; cross-language merge is a reversible redirect decided by deterministic rules, embeddings and bounded model adjudication.
3. **Claims**: atomic, quote-anchored statements held as graph nodes of their object, indexed by entity; typed links between claims (`duplicates`, `complements`, `updates`, `contradicts`) in the `edges` table, detected at ingest by a job, never on the read path.
4. **Consolidation and composition**: a deterministic, bounded knowledge-set builder (`consolidate`) and a writer (`compose`) that picks one of eight structures from the intent, writes in the main language, and gets every quote and credit from stored data by code, not from the model.

### 1. Instance main language

| Rule | Detail |
|---|---|
| Key | `language`, top level, an ISO 639-1 code. Default `en`. Env `CTXT_LANGUAGE`, `-c language=fr`; the config cascade applies as for every key. Every instance has a main language, so it is a top-level setting; `i18n` is the optional multi-language block (`languages`: the other languages the instance handles, never the main one; `translate`, `tags`: reserved switches with no effect yet). innoprofit sets `fr`; a personal instance keeps `en` |
| Validation | Must be one of `doclang.Codes()` (`en fr es de it ar pt`). Anything else is a usage error (exit 2) listing the supported codes. Reason: the output language is checked with `doclang.Detect` (tests and runtime check, §5), so a language the detector cannot name cannot be verified |
| Authority | The dpkms instance: the writer and the translator run where dpkms runs (`docs/dpkms-or-ctxt.md`: "does it call an AI provider? dpkms"). dpkms exposes the value in its instance info; ctxt shows it and sends an override only when asked |
| Resolution | request `language` (flag `--language`, MCP argument) over `language` over `en` |
| Used by | `consolidate` (entity labels, optional claim translation), `compose` (body language, fixed headings and markers), the MCP tools built on them |
| Not used by | Ingest derivations (they keep following the document language: `doclang.Instruction(doclang.Detect(content), ...)` at the call sites above), embeddings, FTS, stored claims and quotes, `find` result lists, entity slugs |
| Fixed strings | Section headings and markers ("Conflicts", "Sources", "not checked") come from a small bundled table for the supported codes, so they are deterministic and testable; the model writes statements only |

Alternatives rejected:

| Alternative | Why not |
|---|---|
| Reuse `i18n.preferred_languages[0]` | The key was dead config tied to ADR-025's stored-translations design, which was never built; it was a priority list, not one language; `i18n.enabled` defaulted to false and would gate a setting that has nothing to do with translation storage. The block is reshaped instead: `preferred_languages` becomes `languages`, `auto_translate` `translate`, `translate_tags` `tags`, `enabled` is dropped, and the old keys fail validation naming the replacement |
| `server.language` or per-profile language | A profile (focus lens) is not a language; the setting describes the instance's audience, and per-request override covers a bilingual household. Per-profile default can come later without changing the key |
| Detect the language of the query and answer in it | Wrong for the stated requirement (the instance main language, whatever the query language) and fails on short queries (`doclang` returns `unknown` below 4 function-word hits, `doclang.go:34`) |
| Free-form language names or BCP-47 regions | Unverifiable output; no benefit for the 7 supported languages |

### 2. Language-neutral entities

**Identity.** The slug stays the entity ID: the primary key, the `@ns.slug` mention syntax, the `ctxt://entity/<slug>` target of mention edges (`internal/storage/mention_edges.go:35-40`), the registry and federation key (ADR-029). The first-minted slug is canonical and is never rewritten; its language is irrelevant because no surface prints a slug when a label exists. Display always uses a label.

| Alternative | Why not |
|---|---|
| English-canonical slugs | Needs translation at ingest; the pivot layer was measured NO-GO and the entity condition failed on names (18.9% to 19.5% of capitalised names not found verbatim, analysis §4.3, §5) |
| New opaque IDs (UUID/typeid) | Replaces the primary key referenced by every mention edge, registry row and federation peer; no migration is justified when the slug can stay opaque |
| External IDs (Wikidata) | Offline-first (ADR-001) and private entities have none. An optional `same_as` metadata entry may carry one; it is evidence for merge, not identity |

**Labels.** New table `entity_labels(id, entity_slug, lang, label, norm, kind, source_object_id, created_at)`:

- `lang` is an ISO 639-1 code, or `mul` for names that are language-neutral (people, brands).
- `kind` is `pref` (display label for that language), `alt` or `former`.
- `norm` is the match key: NFKC, case-folded, accents and punctuation folded, whitespace collapsed; for Arabic also harakat, tatweel and alef variants folded. Indexed. This replaces the full-scan alias lookup for label matching (`entities.go:218-224`).
- `source_object_id` is the object whose text carried the label. A label is visible to a viewer only if its source object is, using the same predicate shape as `entityScope` (`internal/storage/sqlite/scope.go:130-138`), so a title cannot leak from an object the viewer cannot read (ADR-080 §6).
- `Entity.Title` and `Entity.Aliases` stay and stay in sync (`Title` = the `pref` label in the main language when one exists at write time, else the first; `Aliases` = every other label), so existing readers and registries see no change. `Resolve` also matches `norm`.

**Extraction.** `entity_extractor` (version bump) asks for structured items `{ns, name as written, type}` instead of a bare `@ns.slug` list. The code derives the slug (existing slug rules), records the surface form as a label in the language of the passage (`doclang.Detect` on the passage, falling back to the document language when the passage is too short), and keeps the literal `@mention` heuristic and caller-asserted mentions as they are (`entity_extractor.go:61-88`).

**Document language is stored.** A deterministic step `doc_language` writes `metadata.doc_language` (a doclang code, absent when unknown). It is the single source for entity labels, claim language and rederive counts; the key differs from the existing `metadata.language`, which names a programming language (`language_detector.go`).

**Cross-language merge.** Candidates are generated cheap to expensive and only a candidate can reach a model; a model can confirm a pair, never invent one, so cost is bounded by the candidate count.

| Stage | Rule | Outcome |
|---|---|---|
| 0 Exact | Same namespace, same `norm` | Attach to the existing entity (today's behaviour, now accent- and case-insensitive). Same-language exact matches stay as today: no new homonym guard for them |
| 1 Candidates | Same namespace only (cross-namespace never merges). Any of: translit/diacritic-folded token match; token-set Jaro-Winkler on `norm` at or above 0.92; cosine of label embeddings (default embedding model, entity-label vectors) at or above the review threshold | Pair enters the candidate table |
| 2 Corroboration | Count independent signals: shared co-mentioned entities across the objects that carry each label; same `same_as`/registry URL; shared dates or numbers in the label's contexts; same source thread or session | 0..n |
| 3 Adjudication | One batched call (up to 8 pairs) to the configured LLM with both labels, namespaces and two short original-language contexts per side; answer `same`, `different` or `unsure` | model verdict |
| Decision | Auto-merge needs: (cosine at or above the auto threshold OR a stage-1 lexical match) AND at least one corroboration signal AND verdict `same`. A cross-language pair between person names also needs two signals. `unsure`, `different`, no model available or a deferred hosted provider: no merge, pair stays `pending`, listed by `ctxt entity candidates` | merge, or pending, or `distinct_from` |

Starting thresholds, configuration keys under `knowledge.entities.merge`: `auto_threshold` 0.90, `review_threshold` 0.80. They are starting points; the consolidation eval baseline fixes the shipped values, and shipping requires auto-merge precision of at least 0.98 on the fixture pairs (recall is reported, not gated).

**False friends and homonyms.** Namespace gate (an `org.orange` company never meets a `concept.orange` fruit); corroboration gate (a similar label is not evidence by itself); context description in the embedded text (`<label> (<namespace>): <first context sentence>`), so "Mercure" the god, the planet and the element embed apart; two signals for cross-language person names; a rejected or adjudicated-different pair is stored as `distinct_from` and never re-proposed; every merge is reversible. Fixture families for tests: true cross-language pairs (Allemagne/Germany, Londres/London, Universite de Montreal/University of Montreal), false friends (Orange company vs orange fruit, Paris France vs Paris Texas), same name different person across languages, same entity with transliteration variants (Mohamed/Muhammad).

**Merge is a redirect, not a rewrite.** The losing row stays with `merged_into=<winner slug>` and its labels re-homed with provenance; readers canonicalise through the pointer (one hop, compressed on write). Mention edges are not rewritten (they remain valid and ADR-049's source of truth stays append-only). Cycles and chains follow ADR-029's alias rules. Unmerge clears the pointer and restores label ownership. The reranker counts backlinks by object (`reranker.go:126`) and is unaffected; entity-level counts in consolidation canonicalise first.

**Addendum: one real-world entity, one namespace (decided at extraction).** The namespace gate is only as good as the namespace the extractor picks. Measured on the 65-text consolidation corpus (`qwen3:4b-instruct-2507-q4_K_M`), v3 put the same place in `org`, `concept`, `project` or `product` from one document to the next (Paris, the Seine, France, the Eiffel Tower), so those entities never met, and `concept` held 41% of the slugs. Two fixes were weighed.

| Option | Verdict |
|---|---|
| Merge-time reconciliation of listed namespace confusions | Rejected. The confusions that matter are `org` against `concept`, the same pair as the false friend the gate exists for (Orange the company, orange the fruit). A reconciliation list cannot allow one and refuse the other by namespace; it would need the type evidence, which is what extraction already has. It would also leave every document wrong at rest |
| Extraction fix | Chosen. The model gets a taxonomy of eight namespaces (`person`, `org`, `place`, `event`, `work`, `product`, `project`, `concept`) with one line each, and `place`, `event` and `work` are new. After the model answers, the code settles the confusions a small model repeats from the type the model itself gave (a city, river or country is `place` whatever namespace came with it; a war or ceremony is `event`; a document or law is `work`; a company or agency is `org`), in English and French. The name is never consulted: the same name with two different types (Orange, company; orange, fruit) stays in two namespaces. Dates, years, centuries and amounts are dropped as no entity |

Measured on the 65 texts with `qwen3:4b-instruct-2507-q4_K_M` (extractor alone, then ingested into a scratch instance and merged with `ctxt entity merge --auto --semantic`):

| Measure | v3 | v4 |
|---|---|---|
| Unique slugs, extractor over 65 texts | 888 | 589 |
| `concept` share of unique slugs | 41% | 3% |
| Names in two or more documents that keep one namespace | 75% (73 of 97) | 91% (101 of 111) |
| Texts with no entity | 3 | 1 (the model answered `[]` for a one-line site note) |
| Entities in the scratch instance | 820 | 543 |
| Gold real-world entities named in both languages (hand list, 24 present in all three runs) held by one entity after the semantic merge | 11 | 12 |
| Of the gold entities left split, split across namespaces | 13 of 17 | 8 of 14 |
| Semantic merge: merges, pairs left pending, model calls | 27, 190, 17 | 26, 150, 12 |
| Semantic merges judged wrong by hand | 5 of 27 | 1 of 26 |

The three texts with no entity under v3 were not the model's choice: it named entities, then a stray token broke the JSON list and the whole list was dropped. v4 reads the list item by item. The headline recall moves little because the cosine and verdict gates, not the namespace, hold most of the remaining pairs (Louvre, ESA, IOC, the Eiffel Tower in two languages); the namespace splits are about halved, and the wrong merges fall because most came from `concept` noise (`individual-liberty` into `democracy`).

The gate itself is unchanged: no pair of different namespaces is ever a candidate, and the homonym guard, corroboration gate and verdict still separate two places of one name (Paris, France and Paris, Texas share `place` and are told apart by qualifier, `same_as`, context and the model). The remaining split is real ambiguity the type cannot settle (Notre-Dame de Paris the cathedral is a `place`, the novel a `work`). `entity_extractor` goes to v4, `reingest_selective` (ADR-086); entities stored under the old namespaces stay as they are and are not merged into the new ones, so a rederived corpus gains `place/paris` beside the old `org/paris`.

**Migration of existing entities.** No slug or edge changes. A schema migration adds `entity_labels`; a deterministic backfill (no model) fills labels from `Title`, `Aliases` and the slug title and assigns `lang` from `doc_language` of the objects whose text contains the label literally, else `und`. Classification: `reindex_auto` (ADR-070 §1). The merge pass then runs per namespace over the entity set (E entities, not N objects) as a resumable job.

### 3. Claims

**Definition.** A claim is one atomic, self-contained proposition about one or more entities, extracted from one passage of one object. It is a graph node `claim` in that object's `ObjectGraph` (ADR-063: intra-object structure belongs to the object), ID `<objectID>/claim/<n>`, stamped `produced_by: claim_extractor`:

| Field | Content |
|---|---|
| `Label` | the proposition in the passage's language (not translated) |
| `Content` | the verbatim quote from the source text |
| `Metadata.quote_start`, `quote_end` | character offsets of the quote in the source text; computed by code by locating the quote, never taken from the model. A claim whose quote is not found is dropped |
| `Metadata.lang` | `doclang.Detect` on the passage, else the document language |
| `Metadata.kind` | `fact`, `event`, `decision`, `open_question`, `commitment` |
| `Metadata.as_of`, `as_of_basis` | date the statement holds: explicit date in the text, else the object's date; basis `explicit`, `object` or `capture` |
| `Metadata.stable_key` | hash of the normalised quote; keeps links valid across re-derivation |
| `Metadata.confidence` | extractor's, informational |

Edges inside the graph: `references` from the claim node to each entity target, as `entity_mention` nodes do (`entity_extractor.go:153-158`). Subject entities are resolved through the same `EnsureMentionEntity` path.

A derived, rebuildable table `claim_index(claim_id, object_id, entity_slug, lang, as_of, quote_hash)` is written by the store with the object, as the `edges` table is for mentions (the layer boundary at `entity_resolver.go:80-85`). It holds no claim text, so PostgreSQL column-encryption settings (ADR-085 §4) are unaffected; it is rebuilt by `reindex_auto` from `ObjectGraph` and registered with `internal/storage/indexsig`.

Why a node plus an index and not a table alone: a table makes a second source of truth that visibility (ADR-080), encryption, deletion, federation and rederive must all learn; a node inherits all of them, and the index makes it queryable across objects. Why not reuse `decision`/`open_question` nodes: they have no passage, offsets or language, and cover only 10 items per object from the first 4000 bytes. They stay as they are; claims of kind `decision` and `open_question` are the consolidation source for the decision-log and conflicts structures. Whether to retire the older nodes is out of scope.

**Extraction.** New step `claim_extractor` after `sectioner` and `entity_resolver` in `text.long` and `text.short` (`internal/pipeline/builtins/text_long.go:29`, `text_short.go:13`); other text pipelines may adopt it later. It works section by section in windows of about 3000 characters, so a fat document is read in full up to the caps below, not truncated to its head. Caps (config `knowledge.claims.*`): 8 windows and 40 claims per object; when the cap cuts, the object records `claims_truncated` and consolidation reports it. Without an LLM the step is a no-op, like its siblings (`canGenerate`).

**Typed links.** Edges in the `edges` table (ADR-049: inter-object relations live there), `from_type`/`to_type` = `claim`, IDs are the claim node IDs (parseable to the object by `ParseNodeID`, `node_identity.go:43`, which makes visibility and deletion computable). Vocabulary extends `internal/graph/linktypes.go`, so `ctxt link list`, the search graph and the inverse table keep working:

| Type | Meaning | Direction |
|---|---|---|
| `duplicates` (new, symmetric) | same proposition stated in two places or languages | none |
| `complements` (new, symmetric) | adds detail or scope to the other without conflict | none |
| `supersedes` (existing) with `superseded-by` | `updates` in user words: the newer claim replaces the older | newer to older, only with ordered `as_of` |
| `contradicts` (existing) | incompatible; the existing inverse `contradicted-by` stays | none implied |

Link edge metadata: `detected_by: claim_linker@<version>`, `model`, `confidence`, `detected_at`, `reason` (one sentence, in the language of the first claim), and the two object IDs and languages for fast joins. The passages are not repeated: they are on the claim nodes.

Order rule enforced by code, not the model: `supersedes` requires both `as_of` known and strictly ordered; otherwise the verdict is stored as `contradicts` with `order_unknown: true`. The system never decides which side is true.

**Detection: at ingest, by job, incremental.** A `claim_link` job is enqueued (outbox, ADR-007) when an object's pipeline completes or its claims change. For each of its claims:

1. Candidates: claims that share at least one canonical entity, from `claim_index`, in any other object, any language.
2. Rank by cosine of claim-text embeddings (multilingual embedder, same default model) and keep the top 8 of at most 200 candidates.
3. Drop pairs below the prefilter cosine (starting value 0.5).
4. Classify in batches of 8 pairs with the configured LLM: `duplicates | complements | supersedes | contradicts | unrelated`. A deterministic number check (reuse the FR/EN number normaliser from `internal/eval/xlang/entities.go`, moved to a shared package) flags pairs whose numbers differ for the same entity as contradiction candidates.

Each pair is judged once, when the later of its two objects arrives. Bounds per object (`knowledge.claims.link.*`): 120 pairs, 12 model calls; the cut is recorded as `link_truncated` and the job can be resumed. Within-language and cross-language pairs go through the same path; `knowledge.claims.link.cross_language_only` (default false) narrows it.

| Alternative | Why not |
|---|---|
| Detect on demand only | O(n squared) over a fat topic on the read path: latency, non-determinism and cost on every query, the reasons ADR-025 rejected query-time translation; the answer to the same question would change between runs |
| Detect only inside the pipeline step | A step sees one draft, not the corpus |
| Link objects, not claims | Cannot say which statement contradicts which, nor quote the passages; object-level `ctxt link` stays for hand-made links |
| Full pairwise per topic at ingest | Unbounded for hub entities; the entity-sharing, top-8, 200 pool bounds it |

**On-demand gap filling.** If the knowledge set contains claims the job has not covered (hosted model deferred, budget, truncation), `consolidate` reports `link_coverage: partial` and `compose` prints "not checked for conflicts: N claims". Read paths write nothing and never adjudicate (ADR-068: the MCP surface is read-only, `internal/mcp/server.go:17`).

**Re-derivation.** A changed object regenerates claims; links whose `stable_key` still exists are re-pointed to the new node ID, the rest are deleted (`EdgeStore.DeleteByObject` is extended to claim edges by node-ID prefix, `storage.go:331`), and a `claim_link` job re-runs for the object.

### 4. Consolidated retrieval

`consolidate(query, language?, structure?, filter, limits)` returns a `KnowledgeSet`, built without a model except the query embedding (already part of `find`). Everything runs through the viewer-scoped stores; a viewer sees a claim only if its object is visible, and a link only if both endpoints are (ADR-080). A viewer without the `entities` capability gets `coverage: objects_only` (no entity can be seen, `storage/scope.go` `Scope.Entities`).

1. **Seed.** The existing hybrid search (`service.go:2299`), top 20 objects. Added: **query entity linking**: n-grams of the query matched on `entity_labels.norm` (all languages), and query-embedding nearest entity labels; at most 5 query-linked entities. The FTS leg is expanded with every language's labels of the linked entities through the existing `AliasResolver` seam (`alias_expand.go:11-16`), so a French query reaches an English document by name, and exact names keep their FTS path (analysis §6). Language-aware stop-word removal for the FTS leg uses the `doclang` function-word profiles (the current stripper is English only, `query_decompose.go:11-17`); the analysis shows the AND-joined FTS leg returns nothing for questions, so without this the seed is the vector leg alone.
2. **Entity set.** Query-linked entities first, then entities mentioned by the seed objects ordered by seed frequency and inverse corpus frequency; hub entities (mentioned by more than 20% of objects) are never expanded. At most 8 entities (`knowledge.consolidate.max_entities`).
3. **Cross-language expansion.** For each entity (canonicalised through `merged_into`): all its claims from `claim_index` in every language, then one hop over claim links (`duplicates`, `complements`, `supersedes`, `contradicts`), capped at 400 candidate claims. Objects mentioning the entity (`RelatedObjectIDs`, `storage.go:339`) supply passages as fallback evidence when an object has no claims (older objects before backfill, unsupported pipelines): `coverage: objects_only` for those.
4. **Dedupe and cluster.** Connected components over `duplicates` become one *statement* with several evidence entries (one per source, each with its language). Components over `supersedes`/`contradicts` become *threads*. Statements group by entity.
5. **Rank.** Per statement: best of object rerank score of its sources, claim-text cosine to the query and query-link weight; plus a log-bonus for the number of independent objects; the head of a `supersedes` chain outranks its tail. Invariant: a conflict thread is never returned partially (if one side is in, both are), and each thread keeps its dates.
6. **Bounds for fat topics.** All numbers in this section are starting values under `knowledge.consolidate.*`, fixed after the eval baseline. 60 statements, at most 3 evidence entries each (the rest counted), at most 5 statements from one object, facets by entity, language and year, and a `next` cursor. The set reports `{objects, claims, statements, languages{fr:n,en:m}, truncated, link_coverage: full|partial|none, claims_truncated_objects}`; truncation is never silent.

`translate: true` adds `text_main` to each statement (one batched call per 20 claims, local model preferred) and a `TranslationReport{status, notice}` in the style of `retrieval.SemanticReport` (`internal/retrieval/semantic.go:13-55`): a skipped translation (no model, hosted denied, budget) is reported, never silent.

Not built on `retrieval.Workflow`: its category/item/resource tiers do not map to entities and claims, and it has no caller. It should be deleted in a separate change.

### 5. Intent-aware composition

`compose(query, structure?, language?, ...)` = `consolidate` + writer. dpkms exposes it because it calls an AI provider; ctxt stays the client (`docs/dpkms-or-ctxt.md`, ADR-077 §5).

**Structures.** Seven, each a data spec (sections, ordering key, per-section budget, required elements), not prose in the code:

| Structure | Intent | Shape |
|---|---|---|
| `answer` | fact lookup | 1 to 3 sentences, then sources |
| `brief` | overview of a topic | lead, key facts by entity, conflicts, sources |
| `timeline` | evolution, "what changed" | dated entries ascending; a `supersedes` chain shows the current state and what it replaced |
| `comparison` | A vs B | entity by aspect table; aspect = grouped claim subjects |
| `faq` | recurring questions | question, answer, sources |
| `decisions` | why/what was decided | decision claims by date with rationale claims linked |
| `conflicts` | open questions, contradictions | every `contradicts` thread and every `open_question` claim |

**Selection.** Explicit `structure` wins. Otherwise deterministic rules over lexicons per supported language (markers such as "timeline/chronologie/depuis", "compare/vs/difference", "decided/decision", "open questions/contradictions", "overview/brief/point sur"), then set shape: two or more query-linked entities of one namespace suggest `comparison`; a query that is a single short factual question suggests `answer`; otherwise `brief`. No model call for routing in the first version. The existing English-only mode detector is not reused (`query_mode.go:27-35`). Scope (entity, topic, time, corpus) comes from the linked entities and the existing timeframe parser (`internal/timeframe`); it sets the filter and decides hierarchical writing.

| Alternative | Why not |
|---|---|
| LLM router | Extra call, non-deterministic; keep as an eval-driven option |
| User must always pick | Hostile to agents and MCP |
| One generic brief | The stated requirement is structure per intent |

**Writing.** The model receives statements (original text, language, id, entity labels in the main language as a glossary) and writes statements in the main language as JSON `{section, statement, ids[]}`. Code then renders the document: it validates every statement has at least one id that exists in the set (a statement with none is dropped and counted), and attaches for each id the quote from the claim node verbatim in its original language, with object ID, offsets, language and date, as `[ref:<objectID>#<claimNodeID>]` citations that extend the existing marker (`citation.go:41` already allows `#anchor`) and a reference table (`citation.go:102`). The model never types a quote or a credit, so neither can be invented. When the original language equals the main language the quote is printed once. Quotes are capped at 300 characters, cut at a sentence, offsets kept.

**Language check.** The rendered body (statements only) is checked with `doclang.Detect`; a mismatch retries once, then ships with `warnings: [language_mismatch]`. Proper names without a label in the main language stay as written.

**Fat topics.** Hierarchical: statements are partitioned by entity or time bucket, one writer call per group (at most 8, run up to 2 in parallel), then one call for the lead. A failed group is reported as `section unavailable`, not a failed request. Total calls capped at 10 (`knowledge.compose.max_calls`); input tokens per call capped (default 6000) for local models.

**Contradictions.** Never resolved by the system. A thread prints both sides with source, language, date and quote; a `supersedes` chain prints the newest as current and the older as history with dates; corroboration is stated as counts ("3 sources say X; 1 says Y"), not as a verdict. In `brief`, `timeline` and `answer` a conflict appears inline with a `[conflict]` marker and in a Conflicts block; in `conflicts` it is the body. Claims not covered by links are listed as "not checked".

**Local and hosted models.** Query time sends retrieved passages to the model on every request, so the ADR-086 rule is extended:

| Case | Rule |
|---|---|
| Local provider | Allowed |
| Hosted provider, owner viewer | Allowed with the instance's configured provider; requires a priced model and a per-request budget (`knowledge.compose.budget_usd`, default 0.25, override `--budget`); an unpriced model is refused, as in `upgrade --budget` (`cmd/ctxt/cmd/upgrade_budget.go:168`) |
| Hosted provider, non-owner viewer (shared, steward, ADR-080, ADR-083) | Refused unless `knowledge.compose.allow_hosted_for_shared: true` |
| Objects with content classes (`KnowledgeObject.Classes`, `types.go:66-69`) | Their passages are never sent to a hosted provider; a restricted viewer who sees an object only masked (ADR-080 §7) gets none of its claims |
| `knowledge.compose.local_only: true` | Forces local; otherwise exit 70 with the reason |

**Addendum: composition as built (P4b).** Measured on the 63-document corpus with a 4-billion-parameter local writer, the structure rules and the code-rendered credits held, and five additions closed the gaps the measurement showed. None changes the decision above.

| Gap measured | Addition |
|---|---|
| A writer drops facts: a fat topic's brief covered 6 of 13 expected items | After the sections, "Other passages" printed the quotes (placed in the document instead since P4c, below) of the statements the writer was given and did not state (the topic's first, figures first; 6 for an answer, 80 for the structures that summarize, none for `conflicts`): the quote and its credit, no model words |
| The claim linker finds few contradictions on a small model (0.56 of the expected ones) | `conflicts` also asks the writer for places where numbered statements disagree; they print as conflicts with both sides quoted, beside the stored threads. A side the writer did not restate prints its quotes only |
| A claim quotes a clause ("completed in 2004"); a clause alone does not say what it is about | `Evidence.Context` is the sentence of the object that holds the quote, verbatim, with its offsets; the document prints the sentence |
| A model cites by the wrong number: a true quote under a sentence it does not support | An id is dropped when its figures disagree with the sentence that cites it, or when, in the output language, it shares no content word with it; a statement left with no id is dropped |
| The bare language code printed after a quote ("(en)") reads as a Spanish function word to the detector, and the language line failed on short answers | Source lines name the language in the output language: "(French, 2024)" |

The comparison prints statements by aspect, not as a table: a cell has no room for the quote that credits it (P4c lists every subject under every aspect). The writer reads the statements about the question first and the best 40 for an `answer`; the others read up to 60 per call and go by groups beyond that. A panic in a group call is that group's failure.

**Addendum: composition by form (P4c).** The first measurement of the writer scored the structure fit at 0.18: the rules chose the right structure, and the document did not read as one. The judge was checked first (13 handwritten controls, 26 of 26 as expected with both judges: credits and quotes are not penalised, a form that flags no relation still scores 5) and the rubric stayed. Four things changed, none of the decision above:

| Gap measured | Change |
|---|---|
| An appendix of 80 passages bought recall and read as a document list | The passages the writer left out are placed where they belong: under the aspect they share a figure or a word with, at their date in a chronology, else under "also in the sources"; 2 for an answer, up to 60 for a brief |
| A brief grouped by entity, a comparison alternated its subjects, a timeline ran out of order and ended undated | Each structure has its form as data: an answer is the answer then its evidence; a brief is aspects the writer names; a timeline is strict chronology with the date read by code from the passages; a comparison lists every subject under every aspect, then what differs; the sections are bounded and what a bound leaves out is counted (`trimmed`) |
| "What changed" was a timeline | An eighth structure, `changes`: the earlier value, then the current one, with date, source and quote |
| The claim links cover 2 of the 58 expected relations (prefilter cosine 0.75), so a document smoothed what it held both sides of | Every structure but `conflicts` and `changes` asks the writer, in a call of its own, which of the best 40 statements disagree or replace one another, and keeps an answer when two cited statements each hold a figure the other lacks; threads between statements with no figure to differ are not shown |

The model still writes only statements and ids. Code adds the dates, the subject of a comparison, the removal of pointers to numbered statements, the repeats and the statements about something else, and every quote and credit.

### 6. Storage, versioning, rederive, surfaces

**Buckets (ADR-070).**

| Change | Bucket | How it runs |
|---|---|---|
| `entity_labels`, `claim_index` tables, label backfill | `reindex_auto` (no model; derived from stored data) | at start |
| `entity_extractor` v3 (v4: namespace taxonomy), new `claim_extractor`, new `doc_language` (no model, so the daemon always runs it) | `reingest_selective` | ADR-086: daemon re-derives on stored content when the pipeline's models are local; hosted deferred and shown by `ctxt upgrade status`; `--budget` lets hosted groups run |
| Entity-label vectors | follow ADR-071's per-model index and migrate path | entities, not objects, so cheap |
| `entity_merge` and `claim_link` jobs | job queue, not pipeline steps | same locality and budget gate as rederive; paced by `upgrade.rederive.pause`; resumable by cursor; shown in `ctxt upgrade status` |

Every step version bump carries its release-notes row and `Operator-Impact:` trailer, and the pinned-versions test is updated (ADR-086, "Rule for authors").

**Rederive path.** (1) Per-object derivations ride the existing signature mechanism: the new and changed steps show up in `Plan.ByStep` by language (`backfill.go:23-33`) with no new command. (2) `Plan` gains a `Links` block: objects without claims, entities without labels, candidate entity pairs, estimated claim pairs and model calls (a cost preview before `--yes`). (3) After each re-derived object the daemon enqueues `claim_link`; after a batch it runs the entity merge pass once, then incrementally. Originals are never touched (`Job.Text` reads stored content). Rehearsal: run on a restored copy with the daemon stopped (rederive already refuses `--server`).

**Surfaces.** All additive; existing commands keep their default output.

| Surface | Addition |
|---|---|
| dpkms HTTP | `POST /api/v1/consolidate`, `POST /api/v1/compose` (body: query, filter as `find`, `language`, `structure`, limits, `translate`, `budget_usd`, `dry_run`); `GET /api/v1/entities/{slug}/labels`; `POST /api/v1/entities/{slug}/merge` and `/unmerge` (admin); `GET /api/v1/claims?object=|entity=`. Scopes: `read:objects` and the `entities` capability for reads; admin for merge. Errors follow ADR-077 §2 |
| ctxt CLI | `ctxt find <q> --consolidate [--language L]` (the knowledge set; default `find` output unchanged); `ctxt compose <structure> --about <q> [--language L] [--budget USD] [--dry-run]` where `<structure>` adds `answer|timeline|comparison|faq|decisions|conflicts` to `brief`; without `--about`, `compose` behaves as today; `ctxt entity labels|candidates|merge|unmerge <a> <b>` (`--dry-run`, `--yes` on mutations); `ctxt claim list|show|links` |
| MCP | read-only `consolidate` tool; `compose` follows ADR-068 §1 with `about`, `language`, `structure` |
| 12-factor | noun-verb; `--dry-run` prints intent, structure, entities, counts, estimated calls and cost with no model call; `--yes` for mutations; JSON via the global format flag; exit codes per ADR-077 §2 (2 unsupported language or structure, 3 unknown entity, 70 no provider or no default embedding model, 6 transient) |

**Visibility and encryption.** Claims and quotes live inside the object (ADR-085 covers them as it covers raw content); `claim_index` and `entity_labels.norm` hold names and hashes, not claim text; label and claim reads go through the scoped stores.

## Why

- **Reuse what is measured and built.** The embedder already crosses languages at the object level, so the work goes where the measured gap is: entity identity, statement granularity, relations, assembly. No stored or embedded translation (analysis §5, §6).
- **Slug as identity** keeps ADR-029, federation and every edge valid; labels carry language.
- **Claims as graph nodes** inherit scope, encryption, deletion and rederive; one index table makes them queryable. Links in `edges` follow ADR-049.
- **Ingest-time linking** gives deterministic, cheap reads; read paths stay read-only.
- **Code-attached credits** make "every statement credited, quote in the original language" a structural property, testable without a judge.
- **Rules before models** for routing, merge, ordering and visibility keep the model on two jobs it is needed for: adjudicating a bounded set of pairs and writing sentences.

## Alternatives considered (summary)

English pivot or canonical layer (measured NO-GO); stored translations (ADR-025 option 1: stale on model change, federation ambiguity, storage, and out of scope for this track); new entity IDs; claims as a separate source-of-truth table; object-level contradiction links only; on-demand-only linking; LLM-only intent router; building on `retrieval.Workflow`; reusing `i18n.preferred_languages`. Each is addressed where it arises above.

## Consequences

Positive:
- A question in one language reaches knowledge in another through entity labels and cross-lingual claim retrieval, and the answer says where sources disagree.
- `find`, search, sharing, encryption and federation keep working unchanged; the new data is additive and rebuildable.
- Hub topics are bounded by explicit caps and report truncation.

Negative:
- Ingest cost rises: up to 8 extra extraction calls and up to 12 link calls per object on LLM-enabled pipelines. Local models pay time, hosted models pay money (deferred until consent, ADR-086).
- Two jobs, two tables and a label store to maintain; a wrong auto-merge degrades answers until unmerged. Mitigation: precision gate, corroboration, reversible merge.
- Tags stay per-language labels (`internal/tagfilter` matches labels exactly); consolidation seeds through entities, and `concept.*` entities carry topics. Unifying tags is out of scope.
- Quote offsets are on the object's text at extraction time; an edited object re-derives its claims.

## Known limits

- Extraction caps (8 windows, 40 claims) leave the tail of very long documents unread by the claim layer; those objects still appear as passages with `objects_only` coverage.
- Intent rules cover the 7 `doclang` languages best-effort; an unrecognised phrasing falls back to `brief`.
- Claim `as_of` is approximate when the text has no explicit date; ordering then yields `contradicts`, not `supersedes`.
- `doclang.Detect` returns `unknown` on short passages; claim language falls back to the document language, which is wrong for a quoted foreign sentence in a mixed document.
- The evidence for entity thresholds is the consolidation eval corpus, not the 100-article retrieval study, whose queries sit at the ceiling and lack distractors (analysis §7).

## Implementation phases

Each phase lands with tests written first and re-broken once (the defect re-introduced, the new tests seen to fail, the fix restored). LLM calls in tests are recorded with xrr cassettes (ADR-070 §6). Full-suite runs happen after the wave, with `env -u APS_DATA_PATH` and a temporary HOME/XDG.

| Phase | Work | Acceptance | Test plan |
|---|---|---|---|
| P0 Eval baseline | Public FR+EN corpus (complete, update, contradict, fat topics), intents (fact, brief, timeline, comparison, what changed, conflicts), scores (set recall both languages, contradiction surfaced, answer language, credit validity, structure fit) | Baseline recorded on `next` before any change | Deterministic checks first; judge calibrated on public data |
| P1 Main language | `language`, validation, resolution, instance info, `--language`, bundled fixed strings, config docs, release notes | default `en`; invalid code exits 2 with the supported list; override beats config; ingest derivations unchanged (existing doc-language tests green); a unit test per supported language checks fixed strings exist | table tests; config cascade and env; mutation: drop validation, test fails |
| P2a Labels and deterministic merge | `doc_language` step, `entity_labels` and migration, label backfill, structured `entity_extractor`, stage 0 and fold matching, merge/unmerge with `merged_into`, `ctxt entity labels|merge|unmerge` | existing entities keep slugs and edges; FR/EN label attach to one entity on exact-norm fixtures; cross-namespace never merges; unmerge restores; label visibility follows source object scope | sqlite and postgres conformance; scope tests (ADR-080); fixtures true pairs, false friends, homonyms; mutation: remove namespace gate, false-friend test fails |
| P2b Semantic merge | label vectors (ADR-071 lifecycle), candidate generation, corroboration, batched adjudication, candidates table, `ctxt entity candidates` | auto-merge precision at least 0.98 on fixtures; no-model case leaves pairs `pending` and visible; thresholds pinned from P0 | cassettes for adjudication; mutation: drop corroboration, fixtures fail; budget and locality gate tests |
| P3a Claims | `claim` node, `claim_extractor`, `claim_index`, quote check, caps, `ctxt claim list|show` | every stored claim's quote is a substring of the source at its offsets; a paraphrase is dropped; caps recorded; no claim text in `claim_index`; deleting an object deletes its claims | extractor with cassettes on FR and EN fixtures; encryption e2e (ADR-085); scope tests; mutation: skip the substring check, test fails |
| P3b Claim links | `claim_link` job, link vocabulary, order rule, re-derivation reconcile, `ctxt claim links` | seeded duplicate, complement, update and contradiction pairs across FR/EN are typed correctly; `supersedes` never without ordered dates; bounds enforced and `link_truncated` set; each pair judged once | cassettes; edge-store conformance; mutation: drop order rule, test fails |
| P4a Consolidate | seed, query entity linking, label-expanded FTS, language-aware stop words, expansion, cluster, rank, bounds, `/consolidate`, `find --consolidate`, MCP `consolidate` | set recall on P0 corpus above the baseline by the margin fixed after P0; no regression of single-language `find` recall@10 (xlang fixtures within 2 points); a conflict thread is never split; truncation reported; `objects_only` for unbackfilled objects; restricted viewer sees no hidden claim | integration on P0 corpus; scope and capability tests; property test on thread completeness |
| P4b Compose | eight structures, rule-based selection, writer, code-rendered quotes and credits, language check, hierarchical mode, local/hosted rules, `/compose`, `compose --about`, `--dry-run`, MCP | every statement has at least one valid evidence whose quote is verbatim at its offsets, in its original language; body language equals the instance language (supported codes) on P0 queries; contradictions presented per rule with both sides; hosted refused for non-owner by default | judge plus deterministic checks; cassettes; 12fcc gate; mutation: let the model write a quote, credit test fails |
| P5 Rederive | `Plan.Links`, post-batch jobs, resume, budget, rehearsal runbook | dry run counts match a real run on a copy; resume after interruption does the rest; originals byte-identical | e2e on restored copy; failure injection |
| P6 Eval rerun | Rerun P0 | gains and no regressions reported | same harness |

Order: P0 parallel with everything; P1 and P2a first; P2b and P3a after P2a; P3b after P3a; P4a after P2a and P3a (links optional, coverage reported); P4b after P4a and P1; P5 after P3b; P6 last. P2b, P3b and P4a can run in parallel.

## Open questions

1. Hosted writer for non-owner viewers is denied by default; confirm the default.
2. Person names merge across languages only with two corroboration signals, so some true pairs stay pending until reviewed; confirm that precision over recall is right for people.
3. Contradictions are presented, never resolved or dismissed; an operator "resolved" mark is not in this ADR.
4. Main language is per instance; a per-profile default is deferred.
