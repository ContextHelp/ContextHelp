# ADR-080 – Sharing: Audiences, Share Policies and Per-Viewer Visibility

> **Status:** Accepted (2026-10-14; decisions D1–D15 as recommended in the plan; amended the same day after review, D18–D23; amended 2026-10-16 by ADR-082 and ADR-083; amended 2026-11-20, see [Amendment 2026-11-20](#amendment-2026-11-20); amended 2026-12-18, see [Amendment 2026-12-18](#amendment-2026-12-18))
> **Date:** 2026-10-14
> **Author:** jadb
> **Applies to:** dPKMS, ctxt
> **Depends on:** ADR-079 (authentication methods and principals)
> **Amended by:** ADR-082 (PACT admission): §1 vocabulary (agents), §2 keys narrow, §6 federation row, §9 audit, audience membership sources
> **Amended by:** ADR-083 (steward access): §2 a steward grant is a viewer input used by explicit elevation; §9 steward reads are recorded durably before release and are exempt from the object-list prune; §11 a non-owner admin's widening sharing change is pending until approved
> **Extends:** ADR-023 (profile-scoped access, never built), ADR-015 (focus profiles)
> **References:** ADR-010/ADR-050 (RSQL), ADR-019 (encryption and privacy), ADR-049 (edges table), ADR-058 (external steps; ingest-time masking), ADR-063 (graph-canonical object), ADR-064 (federation), ADR-068 (MCP read surface), ADR-071 (embedding index versioning), ADR-075 (hooks and events)
> **Plan:** [`docs/plans/2026-10-14-auth-and-sharing.md`](../plans/2026-10-14-auth-and-sharing.md)

---

## Context

### The use case

An owner keeps a large network of high-value contacts in dpkms, plus notes about those people. They want to share:

- the network with **work colleagues**, without phone numbers or email addresses;
- the network with **partners**, with contact details but without the owner's personal notes.

Personal notes leak in ways that are easy to miss. "Sarah — kids Leo and Mia, moving to Lisbon" is a note. It mentions `person/sarah`, so it adds a mention edge, a backlink, a co-mention signal for `related`, terms in the full-text index, a vector, a summary, and possibly entries in `topic_index` or an entity page. A partner who is allowed to see Sarah's contact card must not learn any of that: not the text, not that a note exists, not a count that went up by one.

### What dpkms does today

Authorization is scope-only (ADR-079 §5). Every principal that holds `read:objects` reads everything. Focus profiles are a lens the caller chooses, not access control. `FindRequest.Profile` says so in its own comment (`internal/service/find.go`), and `auth.Principal` carries no profile.

A survey of every read path in `internal/server` and `internal/mcp` (full table in the [plan appendix](../plans/2026-10-14-auth-and-sharing.md#appendix-a-read-path-inventory)) found:

| Finding | Where | Consequence for sharing |
|---|---|---|
| `ObjectFilter.ProfileID` is applied by `List`, `FTSSearch` and `VectorSearch` only when the caller passes it | `internal/storage/sqlite/objects.go`, `postgres/objects.go` | No route ties it to the caller |
| `Get`, `EdgeStore`, `EntityStore`, `EmbeddingStore`, `ProximityStore` take no filter at all | `internal/storage/storage.go` | Object by ID, related, edges, backlinks, entities, pages and stats ignore every scope |
| `FTSSearch` and RSQL `ListBySQL` do not apply `Status` | `sqlite/objects.go` FTS query; `postgres/objects.go` | Inbox and discarded objects show up in search today (an existing bug) |
| SQLite vector search over-fetches ×10, then filters in Go | `sqlite/objects.go` `VectorSearch` | A narrow viewer gets too few results; recall depends on the filter |
| Hybrid rerank counts mentions over all objects (`CountMentionsTo`); alias expansion uses the global scope | `internal/ranking/reranker.go`, `internal/service/service.go` | Hidden objects change the scores of visible ones |
| Searchgraph reads mention edges of kept objects with no scope; "similar" edges read stored vectors | `internal/searchgraph/build.go`, `relations.go` | Graph shows entities that only hidden objects mention |
| RSQL `mention` and `related` compile to subqueries over all edges | `internal/search/compiler.go` | A visible object can be returned *because of* a hidden one |
| `GET /events` broadcasts every bus event to every subscriber | `internal/server/http/handlers_events.go` | IDs, types, tags and profile of all writes reach every reader |
| Job payloads are the submitted content | `storage.Job.Payload`; `GET /jobs/{id}` under `read:jobs` | Raw content outside the object store |
| `embeddings.text` stores the embedded text in plain text | `internal/pipeline/steps/embedding.go`; migration `032_embedding_models.sql` | A second copy of content, outside masking |
| Entity pages concatenate snippets from many sources and are stored as objects with `ProfileID ""`; `topic_index` is one global object holding one-line summaries of every object | `internal/service/page.go`, `internal/service/index.go` | Multi-source derived objects that are visible under any filter that allows their type |
| Content-hash dedup (`Reinforce`) merges tags, mentions and content into the existing object whatever its profile | `sqlite/objects.go` `Reinforce` | A write from one context changes an object in another |
| Contacts from CardDAV (`cardamum`) are objects of type `contact`; email is in `metadata.email` **and** in the content text, and the vCard `NOTE` is appended to the content | `internal/ingest/cardamum/cardamum.go` | Hiding a metadata field does not hide the email, and the personal note sits inside the contact itself |

Two things in the existing model help:

- **Entities carry no content-derived facts today.** `entity_resolver` only creates thin placeholders (slug, title, namespace) and `mentions` edges. Full entity records come from registries. `structured_metadata` writes `people` and `topics` onto the *object*, not the entity. So the "facts attached to Sarah's entity" problem does not exist yet. This ADR fixes the rule before the first enrichment step creates it.
- **Lineage already exists at two levels.** Graph node IDs encode their object (`<objectID>/<nodeType>/<ordinal>`, `internal/storage/node_identity.go`). Every pipeline step declares the fields it `Requires` and `Produces` (`pipeline.StepContract`), which gives field-to-field lineage inside an object for free.

Response-only filtering (strip what the caller may not see from the JSON) was reviewed and rejected as the primary mechanism. Totals, facet counts, pagination, ranking and derived entity attributes are all computed before the response exists, so they leak. And every new route would have to remember to filter.

---

## Decision

**dpkms enforces sharing in two layers that every read path goes through: storage-level visibility (which rows exist for this viewer) and a render layer (which fields and values of those rows the viewer sees). Both are compiled from named share policies granted to audiences of principals. Derived data inherits visibility from its sources through recorded provenance. Search for restricted viewers runs on a masked shadow index. A fail-closed response backstop checks every object and entity ID, and every masked value, before a response leaves the server. The owner bypasses all of it by default.**

### 1. Vocabulary

| Term | Meaning |
|---|---|
| **Principal** | ADR-079: owner, person, device, peer. An agent is not a principal. *Amended 2026-10-16 (ADR-082 §3):* an agent of the owner or a device is a key on it; an agent of a person or peer is an enrolled identity under it. |
| **Audience** | A named, owner-managed group of principals (`colleagues`, `partners`). A principal can be in several. |
| **Share policy** | A named, reusable rule: data filter + exclusions + field projection + redaction + capabilities. Versioned. |
| **Grant** | Audience × share policy, with an optional expiry. Grants are the only thing that gives a non-owner any data. |
| **Viewer** | The compiled, per-request form of "what may this principal see": the set of grants that apply to it, narrowed by the API key's own policy, if any. |
| **Content class** | A sensitivity label on an object or on a part of one (`personal`, `contact_details`, `financial`, …). Policies exclude by class. |

### 2. Share policies

```yaml
# dpkms share policy, stored in the instance DB, edited with `ctxt share policy`
name: colleagues-network
version: 3                      # bumped on every edit; caches key on it
data: "type==contact;tag=in=(work,client)"     # RSQL (ADR-050), compiled to SQL
exclude_classes: [personal]                    # objects and parts with these classes are gone
fields:
  contact: [title, org, role, tags, city]      # per-type allowlist of rendered fields
  "*": [title, summary, tags, created_at]      # every other visible type
redact:
  mask: [email, phone, address]                # PII categories masked in visible text
  reveal: []                                   # categories or value patterns shown anyway
  style: category                              # category ("[email]") | partial ("s…@acme.com")
capabilities:
  search: [fts, vector]                        # graph | fts | vector | rsql
  entities: true                               # entities reachable through visible objects
  export: false
  mcp: true
  events: false
---
name: partners-network
version: 1
data: "type==contact"
exclude_classes: [personal]
fields: { contact: [title, org, role, email, phone, tags, city] }
redact: { mask: [], reveal: [] }
capabilities: { search: [fts, vector, graph], entities: true, export: false, mcp: true, events: false }
```

Rules:

- **Deny by default.** A principal that is not the owner sees nothing unless a grant applies to it.
- **Union across grants.** An object is visible if *any* grant's `data` matches and that same grant's exclusions do not remove it. The viewer sees the union of the fields the matching grants allow. A category stays masked only if *every* matching grant masks it. *Amended 2026-10-16:* "matching" is per object. After a scoped read, the render layer asks the database which grants cover each released row (one query per page, each grant's compiled `data AND NOT exclude_classes` predicate, the same SQL the viewer predicate is the OR of) and merges fields and masks over those grants only, then narrows by the key policy; a row no grant covers any more renders only the always-kept fields. A viewer with one grant skips the query. Capabilities stay the union for opening a surface, but a surface a capability opens (entity routes, MCP, `search: rsql`, `search: graph`) answers only the objects a grant holding that capability covers. The capability narrows which rows the surface answers, not how they render: each such object is still rendered through every grant that covers it, those without the capability included.
- **Exclusions are per grant.** `exclude_classes` in one grant does not hide data another grant shows.
- **A per-principal ceiling is the hard guarantee.** `principals.deny_classes` lists classes a principal may never see, whatever its grants say. It is ANDed into the predicate after the grant union and applied to parts in the render layer. A partner who is also a colleague keeps both views and still never sees `personal`. One column; no audience gymnastics.
- **Keys narrow, never widen.** An API key bound to a share policy (ADR-079: `principal_identities.share_policy_id`) intersects with its principal's view. An agent is such a key (ADR-079 §1), so it is never broader than the person it acts for. *Amended 2026-10-16 (ADR-082 §2, §3):* an enrolled agent of a non-owner principal is governed by the same intersection (principal view ∩ key policy), and PACT admission is an additional AND condition that can refuse a request but never widens a viewer.
- **Expiry everywhere.** Grants, audience memberships, invites and keys each carry an optional expiry. The shortest one wins. *Amended 2026-10-16 (ADR-082 §10):* an audience may also take members from an external group source, merged with its local members and cached per viewer. Removal and account-disabled events invalidate the cache entry at once; a TTL bounds missed events; past the TTL with the source unavailable, external memberships drop (local members stay).
- **Owner bypass.** The owner sees raw data and pays no cost. `ctxt --as <principal|policy>` (header `X-Ctxt-View-As`, owner only) runs a request through another viewer, so the owner can check what a colleague sees before sending the invite. That is also how the owner gets masking on their own requests (for example, during a screen share).
- **The data filter is RSQL**, already compiled for SQLite and Postgres by `internal/search.CompileFor`. The compiler handles `type`, `subtype`, `pipeline`, `source`, `tag`, `mention` and the date fields today. It gains `profile`, `topic`, `class` and `metadata.<key>` for policies. The `related` and `mention` operators are refused inside a policy, because they reach across objects.

### 3. Content classes

A class marks something the owner may want to withhold whatever the data filter says.

| Where a class lives | Set by |
|---|---|
| Object: `objects.classes` (JSON array) | Config rules evaluated at ingest (`sharing.classes.rules`: by type, source, pipeline, tag or profile, for example `type==note;profile==personal → personal`); the LLM `structured_metadata` type (`person_note` → `personal`); manual `ctxt object classify` |
| Part of an object: graph node `metadata.classes`, or a field class from the type renderer (§5) | The step that produces the part. Structured types declare classes per field (contact: `email`, `phone`, `address` → `contact_details`; `note` → `personal`). |

Unclassified objects are visible to any grant whose data filter matches. Rules can declare a default class for whole sources. The plan proposes `personal` as the default for typed notes (Decision D5).

### 4. Storage-level visibility (rows)

- **The viewer travels in the context.** After authentication, the middleware resolves the principal's grants and attaches a `sharing.Viewer`. For the owner it is the `Unrestricted` sentinel. For anyone else it holds the compiled SQL predicate for objects (per dialect), the policy versions, and the render plan.
- **Reads go through a scoped store.** `storage.ScopedDriver(viewer)` wraps the driver. Every object read (`List`, `Get`, `FTSSearch`, `VectorSearch`, `ListBySQL`, counts, facets) ANDs the viewer predicate into its SQL. Every edge, entity, embedding, proximity, alias, page and saved-search read is rewritten to join against visible objects (§6). Handlers in `internal/server`, `internal/mcp` and the export path get only the scoped driver. The pipeline, jobs and housekeeping keep the unscoped driver, which they must name explicitly (`storage.System(driver)`). A lint check bans the raw driver in server and MCP packages (forbidigo, newly enabled in `.golangci.yml`; neither forbidigo nor depguard runs today).
- **The predicate is computed, not materialized.** `(objects.status = 'active') AND ((g1.data AND NOT g1.excluded) OR (g2.data AND NOT g2.excluded) …)` over indexed columns. It is always current, needs no rebuild job when a policy changes, and is cheap for the filters a share policy uses. A materialized `object_grants(object_id, grant_id)` table is the fallback if profiling shows the predicate is too slow on Postgres with large tag sets.
- **The status bug is fixed on the way.** `FTSSearch` and `ListBySQL` start applying `Status` for every viewer.
- **Hidden means absent.** An object, entity or edge outside the viewer's predicate is answered as if it did not exist: `GET /objects/{id}` is 404, a write to it is 404, a list omits it. 403 `NOT_SHARED` is reserved for routes a capability closes (export, events, jobs), where the route itself is withheld, not a row. A 403 on a row would confirm the row exists.
- **Dedup stays inside a profile.** `Reinforce` (content-hash dedup) merges tags, mentions and content only into an existing object with the same `profile_id`. The same content arriving under another profile becomes its own object. Otherwise a private capture would write its tags onto an object a viewer can see.
- **Vector search filters before ranking.** Postgres puts the predicate in the KNN query (pgvector iterative scan). SQLite keeps over-fetching, but in rounds: it widens until it has `k` visible hits or the index is exhausted. The visibility check runs in SQL on the candidate IDs. A sqlite-vec `vec0` metadata column (probed: v0.1.6 supports `IN` filters inside a KNN query) can pre-filter by `classes` or `type` when one policy dominates.
- **Per-principal state.** Search history, saved searches, reminders and the resurfacing queue get an `owner_principal` column. A restricted viewer sees only its own rows.

### 5. Render layer (fields and values)

Rows that pass §4 go through `sharing.Render(viewer, obj)` before any encoder sees them: REST, gRPC, MCP, SSE, export and composition all use the same function.

1. **Field projection.** Only the fields that the matching grants allow for the object's type. IDs, type and `created_at` are always kept.
2. **Structured types render from fields.** A type with a field schema (contact first) gets its text rebuilt from the visible fields, instead of the stored text being masked. The contact card a colleague sees is `Sarah Lee | Head of Ops @ Acme`, because `email`, `phone` and `note` are not projected. This is the only reliable way to hide a field that ingest also copied into the text, as cardamum does today. Contact ingest is changed to keep `note` as a separate `personal`-class graph node and to stop copying email into the text.
3. **Derived fields follow their inputs.** Each derived field (summaries, sections, decisions, tasks, graph nodes, embedding text) is shown only if *all* its input fields, by the step contracts of the pipeline that produced the object, are projected and contain no masked span. Otherwise it is dropped. Contracts name whole fields, so `Metadata` is coarse: a metadata key written by a step counts as derived from everything that step `Requires`, unless the step declares a narrower input. A dropped field is never regenerated per viewer: regeneration per policy would cost an LLM call per object per policy and would still not be provably clean. (Policy-specific summaries are a possible later addition, behind Decision D7.)
4. **Span masking.** A built-in `pii_detect` step annotates spans in every text field, including summaries, sections and graph node content: `(field, node_id, start, end, category, value_hash)`. The raw text is kept. Render replaces masked spans with the category token or the partial form. Detection is a provider role with a local default (rules plus checksum validators for email, phone, IBAN, card numbers and addresses) and an optional local NER model. A cloud detector is opt-in only.
5. **Exclusion beats masking.** Masking depends on a detector that can miss things. Projection and class exclusion do not. The docs say so: put content that must never reach a viewer behind a class or a field, not behind a mask.

### 6. Derived data inherits source visibility

| Derived artifact | Provenance it relies on | Rule for a restricted viewer | Filter or recompute |
|---|---|---|---|
| Intra-object parts: summaries, sections, graph nodes, decisions, tasks, chunks | Node ID prefix; step contracts | Visible iff the object is visible, the part's class is not excluded, and its inputs pass §5.3 | Filter |
| FTS hit, snippet, highlight | `objects_fts` row = one object | Run on the masked shadow index (§7). Snippets come from the rendered view, never from stored text. | Filter + shadow |
| Embedding, vector hit, "similar" edge | `embeddings(object_id, …)` | Masked-variant vector (§7). `embeddings.text` never leaves the server. | Filter + shadow |
| Object ↔ object edge (links, `related`) | `edges.from_id`/`to_id` | Visible iff both ends are visible | Filter |
| Object → entity `mentions` edge, backlink | `edges.from_id` = source object; the mention's node ID gives its field | Visible iff the source object is visible and the mention's node or field is projected and unmasked | Filter |
| Entity (existence, title, aliases) | Registry origin, or mention edges | Registry-sourced: visible if `capabilities.entities` is on and the existing namespace entitlement gate allows it. Placeholder (content-derived): visible only while at least one visible mention points to it. | Filter (EXISTS over visible mentions) |
| Entity attributes and descriptions merged from content (none today) | Required: `entity_facts` with source object, node and span | Only facts whose source passes the mention rule. A step may not write content-derived attributes into `entities.metadata`. | Filter at read |
| Mention counts, facet counts, `stats`, totals, pagination | Same predicate | Always computed inside the scoped query | Recompute (SQL) |
| Rerank signals (`CountMentionsTo`, reinforcement) | Edges | Computed over visible objects | Recompute (SQL) |
| Searchgraph | Built from the scoped `Find` results + filtered edges | Built only from rendered, visible results. The trace omits cut candidates. | Recompute |
| Entity page, `topic_index` (multi-source derived objects) | `SourceIDs` in metadata | Never served to a restricted viewer as stored. Built at read time from visible sources only, or omitted. | Recompute or omit |
| Proximity / `related` scores | Co-occurrence over all objects | Neighbors filtered to visible. Scores recomputed from visible co-mentions. | Recompute (SQL) |
| Events / SSE / watch streams | Event payload object IDs | Delivered per subscriber after a visibility check on the payload's object. Event types without an object (jobs, pipelines) are owner-only. `/ws/bus` stays peer-only. | Filter |
| Jobs, inbox, capture/recent | Payload = raw content | Owner-only scopes. They never belong to a share policy. | Deny |
| Export (`ctxt export`, bundles) | Scoped reads | Export as a restricted viewer is the rendered view, only if `capabilities.export` allows it | Filter |
| Federation push (ADR-064) | Syncer reads | Peers stay owner-trusted replicas. Pushing a policy-filtered view to someone else's instance is a later addition (a peer principal with a share policy). *Amended 2026-10-16 (ADR-082 §12):* inbound pushes are PACT-admitted; admission adds nothing to what a peer can read. | Out of scope |
| MCP tools | Same service calls | Inherit everything above. Capability `mcp` gates the mount for the viewer. | Filter |

Provenance changes this ADR requires:

- `edges.metadata.source_node` and `source_field` on every `mentions` and `mentioned_in` edge. Four writers exist: `entity_resolver`, `jobs/worker`, `service/fanout` and the raw `service.writeUserMentionEdges` path. The first three know the `entity_mention` graph node the extractor created and record it; the raw path has no graph, so it records `source_node: ""` with `source_field: "mentions"`. `source_field` uses the object's JSON field names (`raw_content`, `mentions`). Before this change all four wrote empty metadata.
- `entity_facts(entity_slug, key, value, source_object_id, source_node_id, span_start, span_end, step, confidence, created_at)` before any step derives entity attributes from content.
- `metadata.source_ids` on every multi-source derived object (entity page, topic index, future digests), plus `classes: [derived]`. Restricted viewers never receive stored derived objects.
- `objects.owner_principal` on per-principal rows (§4).

**Filter, don't recompute, by default.** Everything that can be decided with a SQL join over provenance is filtered at read time. Only aggregates (counts, scores, multi-source pages) are recomputed, and only in SQL or from already-rendered inputs. Nothing is cached per policy except the compiled viewer (`principal × policy versions`, invalidated on any grant, policy, audience membership, ceiling, key or principal change) and, if profiling needs it, placeholder-entity visibility keyed by `(policy versions, change_seq high-water mark)`.

### 7. Search must not leak masked or hidden terms

- **Hidden objects** are handled by §4: they are not in the candidate set, so they cannot match, rank or count.
- **Masked terms inside visible objects** need a shadow index. `projected_fts_body_masked` is the FTS projection with *every* detected PII span replaced by its category token and every non-default class part removed. It has its own `objects_fts_masked` table (SQLite) or `fts_masked` tsvector (Postgres). Restricted viewers always query the masked index. One shadow index, not one per policy.
- **Revealed categories stay searchable.** A policy that reveals a category (partners see email) gets matching through `pii_terms(object_id, category, value_norm)`. The query matches the masked FTS **or** an exact `pii_terms` row in a revealed category. A colleague searching for a full email address therefore gets nothing, and a partner gets the contact.
- **Projection below the searchable minimum does not hide terms.** The masked index is policy-independent, so it cannot follow per-policy field projection. Each structured type declares a `SearchableMinimum` field set (contact: `title`, `org`, `role`, `tags`, `city`), and only those fields go into the masked body and the masked vector. Fields outside the set (`email`, `phone`, `address`, `note`) match only through `pii_terms` for revealed categories, or not at all. A policy that projects out a field inside the minimum (hides `org`) still lets a viewer match on it, though the rendered result will not show it. The docs say so: a field that must not even match goes behind a class, not behind projection.
- **Embeddings of visible objects with masked spans or projected-out fields** get a masked-variant vector computed from the masked projection. It is stored under the same `(object_id, model_id, chunk_idx)` key plus a `variant` column (`raw` | `masked`), which extends ADR-071's key. It is written only when sharing is enabled and only for objects that have spans or excluded parts. Everything else uses one vector for both variants. Restricted viewers search the masked variant.
- **The RSQL `mention` and `related` operators** in a restricted viewer's query compile their edge subqueries with the viewer predicate on both sides.
- **Snippets and highlights** are cut from the rendered text.
- **Ingest providers still see raw text.** Embedding, summarization and NER run on the owner's data with the owner's providers, as today. Per-viewer masking protects viewers' reads, not the providers. That is what ingest-time masking (§10) is for.

### 8. Fail-closed response backstop

A middleware sits after the handler and before the encoder, on REST, gRPC (interceptor), MCP and SSE. Every route declares what its response carries (`objects`, `entities`, `mixed` or `none`) next to its scope in the route tables, and the backstop runs only on the first three. It checks two things:

1. **ID ledger.** The scoped driver records every object ID, entity slug and edge ID it released for the request. The backstop walks the known ID-bearing paths of the declared response shape (`objects[].id`, `results[].id`, `related[].id`, `edges[].{id,from_id,to_id}`, `entities[].slug`, `backlinks[].from_id`, `metadata.source_ids[]`, and node IDs, which carry their object ID as prefix) and removes any value not in the ledger. It never keys on a bare field name: object IDs are opaque strings with no format of their own, and `id` also names principals, audiences, policies, grants, jobs and sessions. A route that returns objects through a path the walker does not know fails the leak suite, which is where the path gets added.
2. **Masked-value canary.** The scoped driver also hands the backstop the raw values of each released object's masked spans and projected-out fields, held in memory for the request only (they are the owner's data on the owner's server, and a hash cannot be substring-searched). Values shorter than six runes are skipped, so a first name or an area code does not blank legitimate text. Any raw value found in the body is replaced with its category token.

Any hit is stripped, logged as a `security.visibility_backstop` event with route, principal and policy versions, and counted. In tests and in `--strict-sharing` mode a hit returns 500 instead, so the leak suite fails loudly. The backstop is a safety net: a hit is a bug in §4–§7 to fix, not normal operation.

### 9. Audit: who saw what

Every request by a non-owner principal appends one entry to `access_log`, shaped as a receipt: `(at, principal_id, identity_id, route, decision, checks, operation_digest, policy_versions, object_count, entity_count)`. The ID list itself goes to a separate `access_log_objects` table with configurable retention (default 90 days); the receipt fields are kept with the counts. Entries are buffered and flushed in batches by one writer goroutine, so a request never waits on the SQLite writer, and a refusal rides the same bounded buffer as a read (past its capacity entries are dropped and counted). Entries still in the buffer at a crash are lost, and the docs say so. The owner can ask "who saw Sarah" (`ctxt share audit --object <id>`), "what did this partner see" (`--principal`) and "who was refused, and why" (`--decision denied`). Owner requests are not logged by default, refused or not; the owner's previews are, as the owner's, with the previewed viewer named in `policy_versions`. Grant, policy, invite and revocation changes go to the existing `audit_log`.

**Decision.** `allowed`, `denied` or `deferred`. `denied`: a check refused the request or the response (scope, view-as, the route-access table, a viewer no grant applies to, a strict backstop hit); at least one check is `FAIL`. `deferred`: no verdict was reached and the request failed closed (the backstop could not read the response); at least one check is `UNKNOWN`. `allowed`: the request was admitted and answered; a backstop that stripped a hit from a lenient instance's answer leaves the entry allowed with a failing `backstop` check. The decision is about admission and disclosure, not about the handler's status code. Row-level filtering is not a refusal: a read for a row the viewer cannot see is allowed and releases nothing.

**Checks.** Each entry lists the checks the request actually met, in evaluation order, each with an outcome and a stable reason code. The ids are `authn.<method>` (the method that admitted the request), `scope`, `view_as` (only when the header or metadata was sent), `route_access` (the capability table), `share_policy`, `deny_class` and `backstop`. REST applies `view_as` before `scope`, gRPC after. Outcomes are `PASS`, `FAIL`, `UNKNOWN` and `NOT_APPLICABLE`. A check that did not run is **absent**, never `PASS`: a refusal ends the list at the check that refused. `NOT_APPLICABLE` means the check ran and had nothing to decide (`share_policy` and `deny_class` when the handler made no scoped read, `deny_class` when the principal has no ceiling). The reason codes are part of the contract: `authenticated`, `scope_held`, `scope_not_required` (a route any authenticated principal reaches, `GET /whoami`), `scope_missing`, `scope_undeclared` (a route or method that declares no scope, refused to every principal), `owner_only`, `preview_resolved`, `route_open`, `capability_held`, `capability_missing`, `route_unclassified`, `no_viewer`, `rows_scoped`, `no_applicable_grant`, `no_scoped_read`, `ceiling_applied`, `no_ceiling`, `clean`, `nothing_released`, `hit_stripped`, `hit_refused`, `response_unreadable`, `stream_filtered`, `steward_no_stream`, `read_only`, `unknown_target`, `resolution_failed`, `authority_matched`, `not_authority`, `authority_unconfigured`. A single `Receipt` carried on the request context collects the checks and is finished once per request on every way out, early refusals included.

**Decision and trail agree.** The decision is derived from the trail, never set beside it, so an entry is valid by construction: `denied` when a check refused (that check's `FAIL` is kept, and no later result replaces it), else `deferred` when any check is `UNKNOWN`, else `allowed`. A stream checks every message, so one check id can be met more than once; the worst result is kept, and `UNKNOWN` outranks a stripped hit's `FAIL` on the same id: a stream that stripped one message and could not read a later one is `deferred`, whichever came first. The audit writer also validates each entry on flush: an invalid entry is dropped and counted (`Dropped`) with its route and check ids logged, never any content, and the rest of its batch is written, so one bad entry cannot take other viewers' entries with it.

**Streams.** A stream's receipt is written when the stream ends, stamped with the time it began (the receipt records its start when it opens, for REST `/events` and for gRPC `WatchJob` alike). The process dying mid-stream loses it, as it loses the buffer. A stream's `share_policy` is `NOT_APPLICABLE` with reason `stream_filtered` on both transports: the handler filters every frame for the viewer, so there is no single verdict. REST streams are not buffered and have no `backstop` check. In a gRPC stream the `backstop` checks come before `share_policy` and `deny_class`, since they run as each message is sent and the other two settle when the stream ends (evaluation order). A revocation that ends a stream early leaves no entry of its own; that is a known gap.

**Provisioning routes.** The authority's `/bos/v1` routes leave a receipt for a non-owner caller too: `authn` and the guard's decision as `route_access` (`authority_matched`, `not_authority`, `authority_unconfigured`). They answer about the caller's own provisioning, not a viewer's rows, so no response filtering applies and there is no `share_policy` or `backstop` check; their access rules are unchanged.

**Registry guards.** An administrator refused by an owner-only guard on the registry routes leaves a denied receipt: `route_access` FAIL with `credential_owner_only` (a key, sign-in link, invite or identity for another principal; ADR-083 §10 A) or `owner_protected` (the owner principal's own credentials).

**Operation digest.** `v1:sha256:<hex>` over the method, the route template and the sorted query, path and request parameters (for gRPC, the populated fields of the request message; for a stream, the method alone). Body-like fields are left out on gRPC as REST leaves the body out: bytes fields, the fields named `content`, `body`, `raw_content` and `text_content`, and any string longer than 256 bytes. The digest stays `v1`. Parameter order does not change it; values are hashed, never stored, but a value with few possibilities can be confirmed by guessing, so the digest identifies an operation and hides nothing from someone who can guess it. Version 1 covers no request body: hashing one needs RFC 8785 canonical JSON, and no dependency of the module provides it. A digest that covers a body takes a new prefix.

**Who is recorded.** Only attributed principals: a request with no credential or a bad one has no principal, is never recorded (an unauthenticated flood must not grow the table) and reaches the security events instead. Authentication-layer refusals of an authenticated principal (the browser rules for a session cookie) are not recorded either: a hostile page could otherwise fill a victim's log. The same holds for a refusal by the session guard (`SessionGuard`) and for a failed viewer resolution after authentication (`attachCaller`, a 500): both happen before the receipt opens.

> **Amended 2026-10-16 (ADR-082 §8; not built yet, future work).** Entries are to become receipt-shaped (decision, ordered check results with reason codes, operation digest; denied and backstop-refused requests included). For a PACT-evaluated request the entry stores the digest of the signed admission receipt. The entry stays the local record of what was released to whom; the receipt is the signed record of what the validator asserted. A receipt would be written durably before a positive enforced admission, outside the buffered writer.

### 10. Ingest-time masking stays as "never store"

| | Ingest-time masking (custom step, ADR-058, `insert_steps`) | Per-viewer masking (this ADR) |
|---|---|---|
| Stored | Masked text only. The raw value is gone. | Raw text + spans |
| Owner sees | Masked | Raw |
| Providers (LLM, embeddings) see | Masked | Raw |
| Reversible | No | Yes, by changing the policy |
| Use for | Secrets and regulated data the owner never needs: card numbers, credentials, health data | Data the owner uses but shares selectively: emails, phones, personal notes |

Both use the same detector. ADR-058's writable fields gain `pii_spans`, so an installed step can annotate instead of rewriting. The custom-steps guide gets a section on choosing between the two. The guide's known gaps (job payloads, `--raw`, media originals, `source`) also apply to per-viewer masking. Job payloads are owner-only for that reason.

### 11. Management surface

| Command (ctxt, over the API) | Scope |
|---|---|
| `ctxt share audience create|add|remove|list` | `admin:shares` |
| `ctxt share policy create|edit|show|list` (YAML in, versioned) | `admin:shares` |
| `ctxt share grant <audience> <policy> [--expires]`, `ctxt share revoke <grant>` | `admin:shares` |
| `ctxt share ceiling <principal> --deny-classes personal,…` | `admin:shares` |
| `ctxt share invite --audience <a> [--expires 7d]` → link (ADR-079) | `admin:shares` |
| `ctxt share preview --as <principal|policy> <command…>` (any read command) | owner |
| `ctxt share audit [--principal|--object]` | `admin:audit` |

The web UI gets the same operations under a Sharing page. A shared viewer's UI shows a "shared by <owner> · <policy>" banner and hides the controls its capabilities do not allow.

---

## Rationale

- **Storage first, because the leaks are aggregate.** Counts, totals, ranks, co-mention scores and entity existence are all computed in SQL. The only place to stop them is the query that computes them. A scoped driver makes "forgot to filter" a compile-time or lint error instead of a leak.
- **A backstop anyway, because joins get forgotten.** The inventory found five storage interfaces that take no filter at all. New ones will appear. An ID ledger turns a missed join into a stripped field and an alarm instead of a silent leak. The canary does the same for masking.
- **Render from fields for structured types.** Span masking cannot reliably hide something ingest copied into free text. Rebuilding the text from projected fields can, and the contact card is exactly that kind of type.
- **One shadow index, not one per policy.** Indexes per policy multiply storage and ingest cost by the number of policies and go stale on every edit. The masked index plus `pii_terms` gives exact per-policy matching with a constant 2× cost on FTS and, only for objects with spans, on vectors.
- **Filter over recompute.** Recomputing derived data per policy (summaries, entity descriptions) costs LLM calls and is still not provably clean. Filtering by recorded provenance is cheap, deterministic and testable. Aggregates are the exception and they are plain SQL.
- **RSQL for data filters.** It already compiles to both dialects and it is the language users already search with. CEL (kit `runtime/policy`) cannot be pushed into SQL, so it would force post-filtering, which is exactly what leaks counts.

### Alternatives considered

| Alternative | Why not (as primary) |
|---|---|
| Response-only filtering (strip in middleware) | Counts, pagination, ranking and derived attributes leak, and every new route must opt in. Kept as the backstop (§8). |
| A separate instance per audience, fed by federation | Strong isolation, but a copy per audience, no live updates without push, and federation pushes whole objects (no projection). A possible later "publish to a partner's instance" built on this ADR's render layer. |
| Per-audience encryption (ADR-019 shared keys) | Solves storage at rest on someone else's server, not per-viewer reads on the owner's own server. Orthogonal; could come later. |
| Materialized per-principal visibility tables | Rebuilds on every policy edit, and lag means a revoked grant still shows data until the rebuild ends. Kept as a performance fallback for objects only. |
| Mask at ingest only (custom step) | The owner loses their own data. It cannot vary by viewer. Stays as the "never store" option (§10). |
| Regenerate summaries and entity text per policy | LLM cost per object × policy, non-deterministic, and still can echo hidden facts. Rejected; policy-specific summaries only as an opt-in later addition (D7). |
| Three ADRs (grants, masking, derived data) | They share one vocabulary, one viewer object and the same enforcement points. Splitting them would repeat §4–§8 three times and let the pieces drift. Authentication is split off (ADR-079) because it is useful without sharing and partly belongs in kit. |

---

## Consequences

### Positive

- The contact case works: colleagues see names, roles and companies, partners also see details, and neither sees notes or anything derived from them.
- Every read path, existing and future, inherits visibility through the scoped driver, and the backstop catches the rest.
- Today's bugs get fixed along the way: search ignoring `Status`, cross-scope rerank signals, the event stream broadcasting everything.
- The owner can preview any viewer and audit who saw what.

### Negative

- Every storage read interface changes signature or gets a scoped wrapper. That is a large mechanical refactor across SQLite and Postgres, with conformance tests for both.
- Ingest does more work when sharing is on: PII detection on every text field, a second FTS projection, and masked vectors for objects with spans.
- Restricted viewers get worse recall: they search masked text and cannot use cross-object RSQL operators beyond what they see.
- PII detection is best effort. The docs must steer owners to classes and projection for anything critical.
- The response backstop adds a JSON walk to every non-owner response. The owner path skips it.

### Neutral or Considerations

- `private` instances have one principal (the owner), so sharing is a `protected`/`public` feature.
- Focus profiles stay a lens for the owner. A share policy may *use* `profile` in its data filter, but profiles grant nothing.
- Multi-source derived objects become owner-only unless rebuilt per view. The topic index for a colleague is built on read from what they can see.
- Federation and device sync are unchanged. Both replicate to owner-trusted targets.

---

## Implementation Notes

### Schema sketch

```sql
CREATE TABLE audiences (id TEXT PRIMARY KEY, name TEXT UNIQUE NOT NULL, created_at TIMESTAMP NOT NULL);
CREATE TABLE audience_members (
  audience_id TEXT NOT NULL REFERENCES audiences(id),
  principal_id TEXT NOT NULL REFERENCES principals(id),
  expires_at TIMESTAMP, added_by TEXT NOT NULL, added_at TIMESTAMP NOT NULL,
  PRIMARY KEY (audience_id, principal_id));
CREATE TABLE share_policies (
  id TEXT PRIMARY KEY, name TEXT UNIQUE NOT NULL, version INTEGER NOT NULL,
  spec TEXT NOT NULL,                      -- JSON of the YAML above, validated on write
  updated_at TIMESTAMP NOT NULL);
CREATE TABLE share_grants (
  id TEXT PRIMARY KEY, audience_id TEXT NOT NULL REFERENCES audiences(id),
  policy_id TEXT NOT NULL REFERENCES share_policies(id),
  expires_at TIMESTAMP, created_by TEXT NOT NULL, created_at TIMESTAMP NOT NULL, revoked_at TIMESTAMP);

ALTER TABLE principals ADD COLUMN deny_classes TEXT NOT NULL DEFAULT '[]';           -- §2 ceiling
ALTER TABLE principal_identities ADD COLUMN share_policy_id TEXT REFERENCES share_policies(id); -- §2 keys narrow
ALTER TABLE objects ADD COLUMN classes TEXT NOT NULL DEFAULT '[]';
ALTER TABLE objects ADD COLUMN projected_fts_body_masked TEXT NOT NULL DEFAULT '';
CREATE TABLE pii_spans (
  object_id TEXT NOT NULL, field TEXT NOT NULL, node_id TEXT NOT NULL DEFAULT '',
  start_rune INTEGER NOT NULL, end_rune INTEGER NOT NULL,
  category TEXT NOT NULL, value_hash TEXT NOT NULL, detector TEXT NOT NULL,
  PRIMARY KEY (object_id, field, node_id, start_rune));
CREATE TABLE pii_terms (object_id TEXT NOT NULL, category TEXT NOT NULL, value_norm TEXT NOT NULL,
  PRIMARY KEY (category, value_norm, object_id));
CREATE TABLE entity_facts (
  id TEXT PRIMARY KEY, entity_slug TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL,
  source_object_id TEXT NOT NULL, source_node_id TEXT NOT NULL DEFAULT '',
  span_start INTEGER, span_end INTEGER, step TEXT NOT NULL, confidence REAL, created_at TIMESTAMP NOT NULL);
CREATE INDEX idx_entity_facts_entity ON entity_facts(entity_slug);
-- embeddings: add variant TEXT NOT NULL DEFAULT 'raw' to the (object_id, model_id, chunk_idx) key
-- search_history, saved_searches, resurfacing_queue: add owner_principal TEXT NOT NULL DEFAULT 'owner'
CREATE TABLE access_log (id TEXT PRIMARY KEY, at TIMESTAMP NOT NULL, principal_id TEXT NOT NULL,
  identity_id TEXT, route TEXT NOT NULL, policy_versions TEXT NOT NULL,
  object_count INTEGER NOT NULL, entity_count INTEGER NOT NULL);
CREATE TABLE access_log_objects (access_id TEXT NOT NULL, object_id TEXT NOT NULL,
  PRIMARY KEY (access_id, object_id));
CREATE INDEX idx_access_log_objects_object ON access_log_objects(object_id);
```

SQLite migrations continue the numbered series from 047 (045 and 046 are Go migrations already in `internal/storage/sqlite`); Postgres continues `pgMigrations` from version 27. ctxt is unreleased, so existing rows get defaults and no compatibility shims.

### Code map

| Package | Change |
|---|---|
| `internal/sharing` (new) | Policy spec, validation, `Viewer` compile (RSQL → per-dialect predicate), `Render`, ledger |
| `internal/storage` | `ScopedDriver`, `System`; filters on edge/entity/embedding/alias/page/proximity reads; `Status` fix |
| `internal/storage/{sqlite,postgres}` | Predicate injection, masked FTS, `pii_*`, `entity_facts`, variants; conformance tests in `storagetest` |
| `internal/pipeline/steps` | `pii_detect`; `mentions` edges get `source_node`; contact renderer; class rules |
| `internal/server/{http,grpc}`, `internal/mcp` | Viewer middleware/interceptor, response-shape declaration per route, backstop, 404 for hidden rows, per-subscriber SSE filter, scoped driver only |
| `internal/service` | Entity page and topic index built per view; rerank and alias expansion over visible objects |
| `cmd/ctxt` | `ctxt share …`, `--as` |

### Testing

- **Leak suite** (`internal/sharing/leaktest`): a fixture corpus (the Sarah note, contacts with email and phone, an entity page, a topic index, co-mentions). For each fixture principal (colleague, partner, agent key narrower than its partner, expired grant, revoked principal), every read route and RPC in the route table is called. The suite asserts that no hidden ID, masked value or hidden term appears anywhere in the body, the headers or the SSE frames, and that counts equal the visible count. The route table is enumerated from `routes.go` and `methodScopes`, so a new route without a leak case fails the suite.
- **Query oracle cases:** FTS for a masked email, vector search for a hidden note's sentence, RSQL `related==person/sarah`, facet counts, pagination totals, rerank order with and without the hidden note. The visible results must be identical whether or not the hidden data exists. This differential test (run with and without the hidden fixtures, compare) is the strongest one.
- **Backstop mutation:** remove the scoped join from one store method and check that the backstop fires and the suite goes red. Remove the backstop and check that the leak suite still catches the leak.
- **Backstop precision:** a restricted viewer's `whoami`, audience and policy listings and job-status errors come back intact; a fixture with a short projected-out value (`Lee`) does not blank other text.
- **Hidden-row semantics:** `GET /objects/{hidden}` is 404 for the viewer and 200 for the owner; a capability-closed route is 403 `NOT_SHARED`.
- **Ceiling:** a principal in both audiences with `deny_classes: [personal]` never receives a `personal` object or part through either grant.
- **Dedup:** the same content captured under two profiles yields two objects, and the viewer's copy carries only its own tags.
- **Conformance:** every scoped store method, on both drivers, in `storagetest`.


---

## Amendment 2026-11-20

> **Status:** Accepted
> **Scope:** the event stream and the `source` field. The rest stands.

- **`GET /events` is open to every viewer** (§4, §6). It was owner-only and answered a restricted viewer 403 `NOT_SHARED`. A non-owner now receives the object events (`object.ingested`, `object.updated`, `object.deleted`, `object.raw_stored`) for objects its viewer may read, decided per event by object ID through the scoped read `find`, `list` and `get` use; the payload is rebuilt from the object as rendered. Every other event type, inbox events included, stays owner-only. A principal with no grant gets an empty `200` stream, not a 403, so the answer does not reveal what exists. A delete is delivered only for an object that connection was already sent. The stream follows the caller: each event and heartbeat authenticates the credential and resolves the viewer again, so a revoked grant applies to the next event and a revoked or expired key ends the stream. Details: [REST API, Events](../api/api-rest.md#events), [ADR-075 amendment 2026-11-20](ADR-075-external-hook-surface.md#amendment-2026-11-20).
- **`capabilities.events` is deprecated.** It still parses, so existing policies load, but it gates nothing: no built-in template sets it, and the route no longer closes on it. Setting it logs a warning once per policy. The `events: false` lines in the policy examples above are historical.
- **`source_key` follows `source`** (§5). A policy that projects the `source` field renders the object's `source_key` with it, in `find`, `list`, `get` and event payloads alike; a policy that does not renders neither. No separate policy field.


---

## Amendment 2026-12-18

> **Status:** Accepted
> **Scope:** span masking (§2 `redact`, §5.3–§5.4, §7, §8.2). The rest stands.

Span masking is built, narrower than §5.4 planned. What changed:

- **Three categories, detected at read time.** `redact.mask` and `redact.reveal` take `email`, `phone` and `ip` only. Detection is the redaction library's Presidio rule pack (`redact.LoadPresidio`), narrowed to its email, phone (E.164 and US forms) and IPv4/IPv6 rules; the code carries no pattern of its own (`internal/pii`). There is no `pii_detect` step and no stored span table: the render layer detects and replaces spans in the rendered copy on every read. The IPv6 rule's alternatives are compiled as separate rules and their overlapping hits merged, so a compressed address (`2001:db8::1`) is masked whole.
- **`address` is refused.** No rule detects a postal address reliably, so a policy naming `address` (or any other category) in `mask` or `reveal` fails validation with an error that says so, instead of being accepted and left unmasked. The `colleagues-network` template masks `email` and `phone`. The `address` in the §2 example is historical. A category comes back when the library has a rule for it.
- **Every text field is masked, none is dropped for a span.** §5.3 dropped a derived field whose inputs "contain a masked span". Instead, after field projection the render layer replaces every masked value in the body, title and other metadata strings (a highlight's quote included), summaries, sections (their metadata included), decisions, tasks, source, graph nodes and graph edge metadata, on the generic and the contact renderer alike. A metadata value of a type other than the JSON types storage loads (a typed map or slice, a struct, built in-process) is masked in its JSON form; one that does not encode is dropped. Tags and mentions are left as they are. The surfaces that render through it are masked with it: object get and list (REST and gRPC), `find` in every mode, MCP search snippets and titles, and the event payload.
- **Style and reveal.** `category` shows `[email]`, `[phone]`, `[ip]`. `partial` shows an email as its first character, an ellipsis and its domain (`s…@acme.com`); a phone number and an IP address have no partial form and show as their category. `reveal` removes its categories from `mask`. Per object, a category is masked when every grant covering it masks it without revealing it, plus what the key policy masks. The partial style holds only when every policy that masks anything asks for it.
- **Backstop.** Each masked raw value is recorded as withheld (§8.2), so a path that repeats it is caught by the canary like a projected-out field. The canary skips the request's own query where a response sends it back (`find`'s top-level `query`, on `find`'s response only, the MCP search tool's `query`, the search graph's query metadata and query node label); a top-level `query` in any other route's response is checked like any other string. Vector and hybrid search answer objects without matching a term, so a check over the echo would refuse (strict) or rewrite the answer only when a released object holds the guessed value, and confirm the guess. Refusing a query that holds a masked value before the search runs would not close this: detection depends on the text around a value, so a value glued to other characters (`x+1 415 555 0134x`) is not found in the query, while the canary, a substring match, still finds the stored value in it.
- **Search: per-category columns instead of `pii_terms`** (§7). The masked projection replaces every detected value by its category token, in the masked FTS body and in the masked embedding text, and keeps the values apart, one column per category (`projected_fts_pii_email`, `_phone`, `_ip`). On SQLite they are columns of `objects_fts_masked`, and a restricted search adds an FTS5 column filter over the masked body and the columns its viewer may search; on Postgres each has a generated tsvector (`fts_pii_<category>`), built after splitting the values as a query is split (letters, digits and `.` make a token), concatenated to `fts_masked` for the search. A viewer may search a category when none of its grants and not its key policy masks it: stricter than rendering, which merges per object, because a search runs over the whole view. RSQL `similar==` from a restricted viewer runs on the same masked index, with its value quoted as full-text search quotes it. A partner (no mask) therefore matches an email written in a note; a colleague matches neither the email nor any part of it. A structured type's fields outside its searchable minimum still match nothing.
- **Upgrade.** SQLite migration 090 and Postgres migration 71 add the columns and re-mask every stored masked body in place (rebuilding `objects_fts_masked` on SQLite), with the change-order trigger set aside, since the rewrite is not a change of the object. The projection version is v6; the re-projection that follows finds the bodies current and stamps the rows. Before v6 the masked embedding text kept PII values: an object's masked vector was embedded from them, and an object with nothing withheld had no masked vector, so restricted search ranked its raw one. Either lets a restricted viewer rank by a masked value. The same migrations therefore delete every vector, raw and masked, of each object whose masked body they re-mask. Such an object has no vector, for any viewer, until the embeddings backfill (`ctxt embeddings migrate --to <model_id>`, which lists it as missing) embeds it again. The backfill writes the raw vector only, so the object is back in the owner's vector search but stays out of restricted vector ranking (next bullet) until a masked vector is written, by its next ingest or re-analysis while the instance shares.
- **The raw vector stands in only where nothing is masked** (§7). A restricted viewer ranks an object's masked vector where it has one. Its raw vector stands in only when the object's index row shows nothing masked: the masked FTS body is not empty, equals the raw body, and every per-category PII column is empty. The rule reads the index row, not whether a masked vector exists, because an object can lack one while its raw vector holds masked values: the masked embed failed while the raw one worked (the object is not failed for it), or the object was embedded while the instance did not share (the masked variant is written only when it shares) and is shared afterwards. Any other object is left out of restricted vector ranking and stays findable through the masked full-text index. So is an encrypted Postgres row whose plaintext index is omitted, since nothing there shows what its raw vector holds.
- **Known limits.** Detection misses what the rules miss: a phone number written with spaces in a non-US national format (`+44 20 7946 0958`) is not detected and shows as written. §5.5 stands: what must never reach a viewer goes behind a class or out of `fields`.
---

## Amendment 2026-12-26

Content stored outside its row (the blob store) is part of what the
render layer (§5) renders.

- The scoped driver reads it before rendering, never after. A single
  object read takes the whole content; a list takes a preview, plus a
  4 KiB look-ahead under a masking policy, masked first and then cut
  where no value is split. Content the view does not show is not read.
- Content that cannot be masked (not valid UTF-8, or holding NUL) is
  replaced by `[binary]`. A blob that cannot be read yields no content.
- A rendered object carries no blob reference and no blob key.
- A blob reference is honoured only when the server recorded the key for
  that object (`objects.blob_keys`, written by no client or peer). Any
  other `blob://` text is content.
- A row with no recorded keys (written before the column, or changed
  since by an older binary) holds a key only in a shape the server wrote:
  a reference with the matching `metadata.blob_key`, an original's key
  with its artifact node (the node alone once an expiry redacted the
  metadata), a sealed capture's `metadata.blob_key`, or what an expiry
  redaction left. Such a row cannot show who wrote it; see the
  [runbook](../operations/runbooks/stored-content-references.md).

A full read of one very large object reads, masks and returns all of it,
as the owner's read does.

## References

- ADR-079, ADR-023 (profile-scoped access: §7 "Profile-Scoped Authorization", not built), ADR-015 (§ graph navigation honors profile scopes: not implemented), ADR-033, ADR-049, ADR-050, ADR-058 (amendment 2026-10-14; custom-steps guide "What masking cannot cover"), ADR-063, ADR-064, ADR-068, ADR-071, ADR-075
- `internal/storage/types.go` (`ObjectFilter`, `Entity`, `Edge`), `internal/storage/storage.go`, `internal/search/compiler.go`, `internal/pipeline/steps/{entity_resolver.go,structured_metadata.go,embedding.go}`, `internal/service/{find.go,page.go,index.go}`, `internal/searchgraph/build.go`, `internal/ingest/cardamum/cardamum.go`
- `docs/manual/admin-extensibility/custom-steps.md`
- sqlite-vec v0.1.6 metadata columns in KNN (probed), pgvector iterative index scans
