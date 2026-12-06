# ADR-091 – Assistant Sessions Reach ctxt Through the vein-ctxt Bridge

> **Status:** Accepted (2026-12-05; the owner chose the external bridge over an in-tree source and settled every open question)
> **Date:** 2026-12-05
> **Author:** jadb
> **Applies to:** vein-ctxt (bridge, lives in the vein repo), ctxt CLI and dPKMS (small surface only)
> **Supersedes:** None
> **Depends on:** ADR-056 (unified enqueue API), ADR-067 (Session / WorkUnit), ADR-077 (ctxt is a pure dpkms API client), ADR-080 (sharing and per-viewer visibility)
> **References:** ADR-058 (ingest-time masking), ADR-066 (ambient capture substrate), ADR-085 (encryption at rest); sibling projects vein (session reader and bridge), axon (host-CLI hook contract), nerv (cross-CLI hooks)
>
> Numbering: 088, 089 and 090 are each claimed on parallel branches; this ADR takes 091. Renumber at merge if 091 is also taken.

---

## Context

The owner wants sessions from AI coding assistants (Claude Code, Codex, Gemini CLI, OpenCode, later others) to become searchable ctxt knowledge. A probe on the reference laptop (2026-12-05, read-only, scratch state, no ctxt instance contacted) showed what exists.

**vein** reads sessions through one adapter per host and ships `vein-ctxt sync`, which projects each session into one ctxt object. **axon** is spec and codecs only (host identities, canonical hook events, capability maps); it never reads transcripts. **nerv** routes hooks for the four hosts through one handler contract; its envelope carries session id, project key and cwd but no transcript.

Reader coverage on the laptop:

| Host | Store | vein found | Gap |
|---|---|---|---|
| Claude Code | 426 main sessions (about 160k turns), about 3,350 nested subagent files | 426 | Subagent files not read. Main file mean 5 MB, max 113 MB. |
| Codex | 22 live + 12 archived files | 16 | Archived sessions not read. |
| Gemini CLI | 17 `.jsonl` + 246 legacy `.json` chats | 17 | Legacy `.json` chats skipped. |
| OpenCode | one SQLite DB, 224 sessions, 13,210 messages | **0** | Adapter queries `created_at`/`updated_at`; real columns are `time_created`/`time_updated`. Error swallowed. |

`vein-ctxt sync --dry-run` produced 459 projections in 41 s: one object per session, source key `vein/<id>`, markdown body capped at 8 KiB (median 1.7 KB) holding up to 5 user prompts, 20 tool calls and telemetry, with about 4 mentions per object. Defects found:

1. It calls `ctxt analyze --mentions/--hints` (plural). Current ctxt has `--mention` and `--hint` (singular, repeatable) only. The bridge fails against current ctxt.
2. One subprocess per session.
3. Cursor is the per-host high-water mark on session `started_at`; a session that grows after ingest is never updated.
4. No secret scrubbing (tool inputs rendered raw) and no path exclusion; 3 of 426 Claude sessions sit under client-work directories.
5. No assistant answers, diffs or tool output in the body, and no link to an ADR-067 `Session`.
6. `@file` mentions appeared on 14 of 426 Claude sessions only.

axon's published Gemini store root (`~/.gemini/history/`) does not match where chats live (`~/.gemini/tmp/<alias>/chats/`).

Hook events for capture: Claude Code has every session event natively. Codex has no `SessionEnd`. Gemini CLI reports prompts per model call and its `Stop` is a graceful-exit `SessionEnd`. OpenCode maps `session.created`/`session.idle`/`session.deleted` to start/stop/end and reports prompts per TUI append.

**The question:** where does assistant-session ingestion live, and what does ctxt owe it?

---

## Decision

**Ingestion stays outside ctxt, in `vein-ctxt` in the vein repo. The bridge is fixed and extended there. ctxt keeps only the small surface the bridge needs. ctxt does not import vein or axon, and has no in-tree assistant source.**

### 1. Ownership and direction

- vein owns host-format knowledge (stores, schemas, adapters) and the bridge. Host formats change with every assistant release; one tool tracks them.
- ctxt exposes stable, documented write surfaces. The bridge depends on ctxt's public API; ctxt never depends on vein. If the bridge breaks, ingestion pauses and ctxt is unaffected.
- The ctxt flag drift (defect 1) is fixed in the bridge, which adopts the current repeatable `--mention`/`--hint` form, or the HTTP API directly. ctxt does not add plural aliases to accommodate it.
- axon is used for the optional live trigger only (event names and codecs through nerv). The Gemini store-root error is filed against axon; the bridge does not rely on axon store roots.
- ADR-066 (ambient substrate, buffer, in-tree redaction) is not the path for assistant sessions. The bridge is its own producer with its own cursor and scrubber.

### 2. Transport

The bridge sends scrubbed bodies to dpkms through its documented enqueue API (the same endpoint the ambient runner uses, ADR-056), with a bearer credential from the bridge's config, over a bounded-concurrency client instead of one subprocess per session. If the HTTP surface is not usable for the bridge in practice, `ctxt analyze` stays a valid transport, but with the singular flags and without one process per session in a hot loop. No new server batch endpoint is required for v1.

### 3. What ctxt provides

| Need | ctxt side |
|---|---|
| Idempotent upsert | `source-key` semantics already exist: a repeat updates the stored object in place. Key format `vein/<host>/<native-id>` (host added to avoid collisions across hosts). |
| Identity and links | Repeatable `--mention` / `--hint`; structured telemetry through `--data` (max 256 KiB); long text through the note/body path. All present. |
| Privacy class | Objects arrive owner-only. ctxt guarantees no share policy matches objects carrying the assistant-session mention namespace `@vein.session.*` by default (default-deny already holds; ADR-080 grants are explicit). A test pins that a share policy needs an explicit grant to expose them. |
| Session mapping | See section 4. Deferred, not blocking. |
| Deletion | `ctxt delete --source-key` exists; deleting a host session never deletes the ctxt copy. |

### 4. Session mapping (ADR-067)

The ADR-067 `Session` is a time window cut by `ctxd`. Assistant sessions have source-defined boundaries. When the Session endpoint and the query-by-`session_id` reader land (neither route was present in the tree at the time of writing), a bridge-produced object may reference a Session whose `StartedAt`/`EndedAt` come from the transcript, `end_reason = "source_closed"`, and `source_mix = ["assistant:<host>"]`. `ctxd`'s cutter must skip such Sessions. Until then objects carry the mention anchor `@vein.session.<id>` and `@cli.<host>`, and all session queries go through mentions. This is the only ctxt-side design item; it is a follow-up to ADR-067, not a precondition.

### 5. Granularity

One object per assistant session, body chunked on exchange boundaries (a user prompt plus the assistant's final answer for that turn), so retrieval returns a bounded unit. Per-turn objects are not created. Subagent/sidechain transcripts are folded into the parent session as labelled sections under the same scrub and cap. Default body cap is configurable (suggested 256 KiB of kept text, earliest and latest exchanges kept with an elision marker).

### 6. Content: configurable, safe default

Content level is a bridge setting. Default `standard`:

| Content | `standard` (default) | Optional |
|---|---|---|
| User prompts | Full | |
| Assistant answers | Final text per turn | |
| Tool calls | Name + short input (300 chars) | |
| Edits | File path, +/- counts, edit summary | `diffs`: full diffs |
| Tool output | Error lines only (first 20 lines) | `full`: complete output |
| Reasoning blocks, IDE notifications, compaction chatter | Dropped | |
| Telemetry (model, tokens, duration, cost band) | Kept as metadata | |

`diffs` and `full` are off by default and enabled per host or per run.

### 7. Scope: opt-in, deny wins

Bridge config:

```
hosts      = ["claude", "codex", "gemini", "opencode"]
include    = []          # empty: nothing is ingested until set
deny       = []          # globs on cwd and on any path a tool touched
deny_files = ["**/.env*", "**/*.pem", "**/id_*", "**/.npmrc", "**/credentials*"]
on_no_cwd  = "skip"
content    = "standard"
```

Deny always beats include. A session whose cwd matches `deny`, or that touched any denied path, is skipped whole, never partially stored. A `check <path>` command explains in or out. Skips are counted per reason, never listed with content. The bridge ships no default client names.

### 8. Scrubbing: before anything is sent, fail closed

Every text field (prompts, answers, tool input, tool output) passes the scrubber before it leaves the process: known token formats, auth headers and cookies, URL userinfo, private-key blocks, env-style `KEY=VALUE` lines whose key looks secret, cloud credential files, and high-entropy strings in tool fields. Replacement is a typed placeholder. If the scrubber errors on a session, that session is dropped and counted, never sent raw. dpkms-side masking is too late (the job record keeps submitted content, ADR-058), so scrubbing is the bridge's responsibility. A required test plants a token of each class in a fixture store and asserts none reaches the outgoing request body.

### 9. Cursor, dedup, resume

- Cursor per `(host, native-id)`: last ingested turn index plus a store version (mtime and size, or max updated time). Not `started_at`. A grown session is re-read from its cursor and the object is updated in place. The cursor advances only after dpkms acknowledges.
- Resume, fork and cross-host continuation can replay earlier turns into a new native session. vein's lineage store tracks cross-host chains. The new session stays its own object, linked to its lineage parent with a mention; replayed turns are detected by turn fingerprint against the parent and are not re-embedded. Per-host replay behaviour is verified with recorded fixtures before the rule ships; until then dedup is by fingerprint only and nothing is dropped.

### 10. Paths

- **Backfill and sweep.** Idempotent, resumable per host, filterable by host, project and `--since`, with `--dry-run` (counts, kept and dropped bytes, redactions; never content). A scheduled sync runs the same walk (default every 10 minutes). The sweep alone gives near-live capture and is the only mechanism for events a host cannot report.
- **Live trigger (optional).** A nerv hook handler (installed through nerv's user layer, not by editing assistant settings) pokes the bridge with `{host, session id, cwd, event}`. It carries no content, fails open and exits at once (Claude Code allows about 1.5 s on `SessionEnd`). The bridge debounces and reads the delta from the host store. Triggers: turn end (`Stop`) for increments and `SessionEnd` for finalize; Codex finalizes on idle gap or the next sweep; Gemini relies on the sweep for turns. Missing events are never synthesized.

### 11. Offline and remote dpkms

The host store is the durable record. When dpkms is unreachable the cursor does not advance and the next run re-sends; the bridge needs no buffer. Nothing in the flow needs the dpkms host to see the laptop's filesystem.

### 12. Cost

Reading dominated by large Claude files; the whole probe took minutes. Backfill ingests with embeddings only. LLM summaries are opt-in per run (`--enrich`) and gated by a daily token cap in the bridge config. A re-sync of a growing session re-enriches at most once per debounce window.

### 13. Hosts, retention, curation

- Four hosts first (Claude Code, Codex, Gemini CLI, OpenCode). Other stores detected on the laptop (Amp, Crush, Cursor Agent, Antigravity, Windsurf) wait for vein adapters and fixtures.
- Deleting a host session does not delete the ctxt copy. Explicit removal is `ctxt delete --source-key`.
- Sessions are private by default and never carry a share tag automatically. The curator may consider session-derived copies under its usual gate; the session object itself is never granted.

---

## Rationale

- The owner chose to keep ingestion in one purpose-built tool rather than add a second reader stack inside ctxt. That keeps ctxt free of host-format churn and of a build dependency on vein.
- The defects are all in the bridge, so the fixes belong there: current flags, scrubbing, scope, cursor, batching.
- Hooks carry no transcript, and Codex has no session end, so a store-reading sweep is the complete mechanism and hooks only reduce latency.

### Alternatives considered

1. **In-tree `ctxd` source importing vein as a library.** Recommended earlier on the grounds of one write path, buffer and in-process redaction; rejected by the owner in favour of keeping ingestion outside ctxt. Costs accepted: scrubbing, scope and cursor live in the bridge, not ctxd; no ADR-066 buffer.
2. **Hook-only capture.** Envelopes carry no turns. Rejected as the sole mechanism.
3. **Per-turn objects.** Object count and enrichment grow with turns. Deferred.
4. **Mask in a dpkms pipeline step.** The job record retains raw content. Rejected.

---

## Consequences

### Positive

- ctxt stays small: no vein or axon dependency, no host-format maintenance.
- Defaults are safe: nothing ingests until include roots are set; deny wins; scrub fails closed.

### Negative

- Privacy enforcement lives in a separate repo and release; a bridge regression is a privacy regression. The planted-token test and the deny-wins test must run in the bridge's CI.
- Real work in vein before backfill is useful (OpenCode returns nothing today).
- Scrubbing is heuristic: some secrets will not match; false positives lose content.
- Without the ADR-067 Session endpoint, per-session composition falls back to mention queries.

### Neutral

- Condensed bodies, not verbatim; the host store remains the verbatim record.
- The ctxt-side change is documentation plus a test pinning default-deny for these objects, and later the Session mapping in section 4.

---

## Implementation Notes

- vein repo: reader fixes (OpenCode columns, Gemini legacy chats, Codex archived, subagent folding, `@file` extraction); bridge flag and transport fix; config (include, deny, deny_files, content level, enrichment cap); scrubber with planted-token tests; per-session cursor; concurrent client; scheduled sync and optional nerv trigger; docs.
- axon repo: correct the Gemini store root.
- ctxt repo: user doc for the bridge, default-deny test for the `@vein.session.*` objects, and the ADR-067 follow-up for source-defined Sessions when its prerequisites land.
