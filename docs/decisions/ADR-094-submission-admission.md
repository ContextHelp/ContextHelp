# ADR-094 – Submission Admission: One Gate for Every Path That Creates a Job

> **Status:** Proposed
> **Date:** 2026-12-17
> **Author:** jadb
> **Applies to:** dPKMS server (service layer, HTTP, gRPC, job worker), `ctxt` and `dpkms` CLIs
> **Supersedes:** None
> **References:** ADR-023 (authentication and authorization), ADR-080 (sharing and per-viewer visibility), ADR-092 (browser extension on Exo), ADR-093 (the CLI is the API)

---

## Context

Any client can loop. Examples are a browser extension retrying a capture, a script calling `ctxt analyze`
in a `while` loop, an import replaying one export, or a watcher reacting to its own writes. Every job the
server admits runs a pipeline that may call paid providers (LLM, embedder). Every failed job that is
replayed pays again, because runs have no checkpoint and no response cache.

Before this decision:

- only the capture routes had a rate limit, and only on shared instances (`ReadLimiter` is off on private
  instances);
- `/pipelines/enqueue`, batch import, feed sync, the importer runs, triage, reprocess, replay and `job retry`
  created jobs with no gate;
- the pending queue had no bound;
- failed jobs retried at fixed delays, so the workers retried in step;
- an LLM outage let queued jobs finish without enrichment, one after another;
- a client that resent after a lost answer could replay a failed job it never meant to re-run.

The goal is to stop a runaway loop before it reaches the daily gate, to show the instance owner what is
running away, and to change nothing for well-behaved callers.

---

## Decision

**Every service entry that creates or re-runs a job goes through one admission component,
`internal/service/admission.go`.** It applies the same rules whatever the route or transport. A
type-checked test fails any job creation outside it.

### Rules

| # | Rule | Threshold | Scope | Refusal |
|---|---|---|---|---|
| H1 | lookups | token bucket 600/min, burst 600 | scope key | 429 `RATE_LIMITED`, `details.scope = "principal_lookup"` |
| D1 | identical submission | 2nd identical request within 10 min | principal + dedup key v1 | not a refusal: 200 `{job_id, deduplicated: "content", duplicate_age_s}`, plus `status` and `replayed: false` when that job failed or was cancelled; nothing enqueued |
| B1 | burst per scope | token bucket 120/min, burst 120 | scope key | 429 `RATE_LIMITED`, `details.scope = "principal"` |
| B2 | burst per instance | 600/min, burst 600 | instance (owner and system callers exempt) | 429 `RATE_LIMITED`, `details.scope = "instance"`, no counts |
| L1p | pending share | ≥ 250 pending jobs of one scope (soft cap, below) | scope key | 429 `RATE_LIMITED`, `details.scope = "principal_pending"`, Retry-After 60 |
| L1 | pending on the instance | ≥ 500 pending, recovers below 400 (soft cap, below) | instance (owner and system callers exempt) | 503 `OVERLOADED`, Retry-After 60 |
| R1 | job retry backoff | 3 retries; delay drawn from `[0, min(5 s·2^n, 5 min)]` (full jitter) | job | job stays pending with `next_attempt_at` |
| R2 | provider breaker | 5 consecutive failures → open, 30 s cooldown or the provider's Retry-After if longer (at most 10 min), 1 half-open probe | provider (`provider.llm`, `provider.embedder`) | job deferred without spending a retry |
| R3 | replay while a provider is down | replay of a failed job whose provider breaker is open | job | 503 `PROVIDER_UNAVAILABLE`, Retry-After = cooldown left (at most 30 s); job stays failed |
| R4 | replay repetition | `replay_count` grows by 3 within 1 h | job | none; event `ctxt.runtime.job.replay_repeated` |
| V1 | submissions per scope | 300 in 1 h | scope key, the owner and system callers included | none; event `ctxt.runtime.principal.rate_exceeded` |
| V2 | captures per host | 100 in 10 min | profile + URL host (in memory) | none; event `ctxt.runtime.origin.rate_exceeded` (host only) |

All 429 and 503 answers carry `Retry-After`. gRPC maps 429 to `ResourceExhausted` and 503 to
`Unavailable`.

The order on a submission is: H1, then the idempotency key, then D1, then L1p, L1, B1 and B2. Only new work
reaches the last group. Dedup answers and idempotency hits are bounded by H1 alone and are still served
under overload.

**L1 and L1p are soft caps.** Each submission counts the pending jobs, then enqueues; the count and the
enqueue are not one transaction. Submissions that count at the same moment all see room, so the queue can
pass a cap by at most the number of submissions in flight at once (the server's request concurrency). B1
bounds that overshoot over time: a scope adds at most 120 jobs a minute, whatever it races.

### Scope keys

A scope key is a (class, id) pair. Because the class is part of the key, no two keys collide. In
particular, the shared `unresolved` key is not `principal:unresolved`, and neither is
`storage.JobPrincipalUnresolved`.

| Caller | Key | H1, B1, L1p | B2, L1 |
|---|---|---|---|
| Restricted viewer with a principal | `principal:<id>` | own | apply |
| Restricted viewer without a principal | `unresolved` | one shared bucket and share | apply |
| Owner: unrestricted viewer, which includes every caller on a private instance | `owner` | own | exempt |
| System caller: unrestricted viewer marked by `admission.WithSystemCaller` | `system:<name>` | own, per name | exempt |

**Admission limits and visibility are separate.** B2 and L1 are admission limits: they never refuse the
owner or a system caller. V1 is visibility: it refuses nothing and counts every scope key, the owner's
included, so an owner-token loop (the owner's own extension or script on a private instance) still raises
`ctxt.runtime.principal.rate_exceeded`, once per scope key per hour. The event's `principal` is the
restricted principal's ID and is empty for the other scopes. `TestAdmissionEventPrincipalRateCountsTheOwner`
pins this: 301 owner submissions in an hour record one event.

A system mark counts only on an unrestricted viewer. On a restricted viewer it is ignored. **Named system
callers:** `system:watcher` (the file watcher ingester). Any new system caller needs a line here. Each one
adds 120/min and 250 pending to the worst case below.

The job row records its scope in `jobs.admission_scope`, which L1p counts. A replay or a retry stamps the
job with the scope it was admitted under, also when the row had none, so the re-run counts toward the share
of the caller who asked for it. Worker fan-out children inherit the scope of the job that staged them, so
an importer run or feed sync counts its items toward its caller's share. Jobs created outside admission
with no parent (backup, the local maintenance jobs) leave it NULL. They count toward L1 and toward no
share.

### Per path

| Path | Transports | H1 | D1 | B1, B2, L1p, L1 |
|---|---|---|---|---|
| `SubmitCapture`, `CaptureItem` → `AnalyzeSubmission` | capture routes, `ctxt capture` | entry | kinds `page`, `selection`, `element`, `item` | yes |
| `SubmitAnalyze` → `AnalyzeSubmission` | `POST /api/v1/analyze`, gRPC `Analyze`, `ctxt analyze`, the ambient enqueue client | entry | kind `analyze` | yes |
| `Service.Enqueue` | `POST /api/v1/pipelines/enqueue`, `dpkms pipeline enqueue`, the `ctxt import` commands that post items | entry | kind `enqueue`: a separate kind because the job carries fewer fields than an analyze job (no expiry, no encryption), so an analyze request must never be answered by an enqueue job | yes |
| `CreateBatch` | `POST /api/v1/import`, `ctxt import batch` | one token per request | no: the rows of one deliberate import | per record; stops at the first refusal (below) |
| `SyncFeed`, `SyncAllFeeds` | `POST /feeds/{id}/sync`, `POST /feeds/sync`, `ctxt feed sync [--all]` | one token per call | no: a deliberate re-read; the feed step dedups items | per feed; the all-feeds sync stops at the first refusal and reports the feeds not synced |
| `RunImporter` | `POST /importers/{slack,dropbox,discord}/run`, `ctxt import slack --server-dir`, `ctxt import discord --server-file` | entry, before validation reads the store | no: one explicit run; the importers' own dedup skips items already imported | yes |
| Watcher → `Analyze` | in process, `system:watcher` | entry | no: the watcher skips unchanged content itself | B1, L1p (B2, L1 exempt) |
| `CaptureToInbox` | `POST /api/v1/inbox`, `ctxt capture` to the inbox | entry | no job to answer with | B1, B2 only: no pending job is created |
| `TriageInbox` | `POST /inbox/{id}/triage`, `ctxt inbox triage` | entry | no: runs once per item | yes; on refusal the item goes back to the inbox |
| `ReprocessObject` | `POST /objects/{id}/reprocess`, `ctxt reprocess` | entry | no: no request body | yes |
| Replay of a failed job | the submission's own transport | the submission's token | it is the idempotency path | yes; refused → the job stays failed and `replay_count` is unchanged |
| `RetryJob` | `POST /jobs/{id}/retry`, `ctxt job retry` | entry | no: explicit job ID | yes |

Admission is applied in the service whatever the viewer. It does not rely on the owner-only route gates. Importer
runs are owner-only in the service too: `RunImporter` refuses a restricted caller, or a context with no
viewer, with `ErrOwnerOnlyImporter` before it looks at the request (403 `FORBIDDEN` over HTTP,
`PermissionDenied` over gRPC). Slack and Discord runs read a path on the server the caller names, and a
Dropbox run stores the caller's token in its job, so the check holds whichever transport reaches the
service.

The importer runs and the all-feeds sync used to be REST-only under an owner waiver. Admission for them
sits in service methods (`RunImporter`, `SyncAllFeeds`), so admitting them adds no REST-only logic
(ADR-093). The Slack and Discord runs and the all-feeds sync have commands, and their waiver rows were
removed along with them. The Dropbox run has no command: its request carries the Dropbox access token,
which the run's job stores in plain text (`docs/dpkms/privacy.md`). Giving it a command waits until the job
carries a secret reference instead of the token, so `POST /importers/dropbox/run` stays REST-only under its
owner waiver, admitted by `RunImporter` like the others. A Dropbox run with `since` is refused: the Dropbox
fetcher has no time filter, and a cursor resumes a sync.

**Batch import.** `CreateBatch` stores the batch row (status `processing`) before it enqueues any record,
and writes the counts and final status once the records are settled: if the row cannot be stored, nothing
is enqueued. A batch refused at its first record answers the refusal and its row is removed.
`CreateBatch` admits records in order and stops at the first refusal. The result gains
`not_admitted_from` (the index of the first record not enqueued), `not_admitted_code` and `retry_after_s`,
and its status is `partial`. `ctxt import batch` sends at most 100 records per request. It waits out
Retry-After and resumes from that index. It stops after 3 rounds in a row that admit nothing, with exit 64
(429) or 6 (503).

**Not admitted, with reasons.** Each of these is an allow-list entry of the guard:

- **Worker fan-out** (`fanOutItems`): the children of an admitted `feed.sync` or `importer:<kind>` job. They
  have no caller to refuse. They carry their parent's scope and count toward L1 and that scope's share, so
  an owner importer run over a 10,000-message export puts 10,000 jobs in the queue (the owner is then past
  its own share until it drains), and restricted callers get 503 until the queue drains below 400.
- **`dpkms reproject`, `dpkms rederive`, `ctxt embeddings migrate`:** local maintenance on the local store.
  Each enqueues only when no job of its kind is active, so a loop holds at most one job.
- **`dpkms backup`:** a local task with no provider call and no server entry.
- **The GitHub release watcher:** nothing constructs it. The guard fails any use of its type outside its
  own file, so wiring it requires admission under a system mark, or a line here.
- **Lateral deferred actions:** they run on the kit job engine's own queue, not as pipeline jobs.
- **The inbox idempotency record:** created `completed` and never run.

**Guard.** `TestEveryEnqueueIsAdmitted` (`internal/admissionguard`) type-checks every non-test package under
`internal/` and `cmd/`. It resolves each call by type, not by name. Any call to a queue or job-store method
that creates or re-pends a job fails the test, unless the call is in `admission.go`, in the implementing
packages, or in an allow-list entry. An entry with no reason, or one that no longer matches a call, also
fails the test. It runs under `-short` too, so CI's unit step (`make ci-test-unit`) runs it: about
25 s with a cold build cache, most of it the `go list -export` build.

### Dedup key v1 (D1)

`dedup_key = hex(sha256(encode(parts)))`, computed by the server only: no client computes it. The canonical
fixture is `internal/service/testdata/dedup-key-v1.json`. Every JSON field of every body D1 serves is on
**exactly one** of three lists, and `TestDedupKeyV1CoversEveryWireField` enforces this:

- **Key parts.** Common to every kind: version, kind, `profile`, `note`, `hints`, `mentions`, `stance`,
  `source_key`, `attach_to`, `pipeline`, the presence of `auth_state`, `expires_at` (UTC, rounded down to the
  10-minute dedup window),
  `expiry_scope`, `encrypt` and `encrypt_scope`. Each kind adds its own parts:
  - URL and content (normalised, norm v1);
  - for a selection, its anchor;
  - for an element capture, the elements in order;
  - for an item, its fields and list;
  - for analyze and enqueue, `type`, `known_hash`, `llm_timeout`, `ambient_source`, `fingerprint`,
    `session_id` and `no_fanout`.
- **Left out, each with its reason:** for example `title`, `content_encoding` (content is keyed after
  decoding), `idempotency_key` (checked before D1) and `no_replay` (it changes how a hit is answered, not
  what the request is).
- **D1 off when set:** `force` (`--no-dedup`), `raw`, and non-empty `data` or `metadata`.

D1 is also off for unresolved principals, which share one recorded principal, and for in-process callers.

- **`auth_state`:** the client's report of the page's session state. It is not a credential: no cookie is
  sent, the server fetches nothing with it, and the extension sends `unknown` in this version (ADR-092).
  Only its presence is part of the key, never its value. A request that reports a state and one that
  reports none are not merged; two requests from the same principal that report different states and are
  otherwise identical are. The merge never crosses principals.
- **`expires_at`:** keyed in UTC, rounded down to the dedup window (10 minutes, on the UTC clock's
  10-minute marks). `ctxt capture --ttl 7d` sends `now + 7d`, which moves with every request; rounded, the
  requests of a `--every` loop key alike, so the loop runs at most once per window, plus once more when a
  request crosses a 10-minute mark. The earlier job's expiry then differs from the one asked for by less
  than the window.
- **Storage:** `jobs.dedup_key` holds `hex(HMAC-SHA256(k, dedup_key))`, never the plain key. `k` is 32
  random bytes drawn when the server process starts and kept only in its memory, never in config, the
  database, logs or backups. So no reader of the database or a backup can confirm a guess at short content.
  The consequences are all fail-safe:
  - after a restart, an identical request from the last 10 minutes runs once more instead of merging;
  - several server processes sharing one Postgres each have their own `k`, so D1 merges only within one
    process, which is the same limit as the in-memory buckets.
- **Atomicity, within one process:** lookup and enqueue run under a striped in-process lock (64 mutexes,
  picked by an FNV hash of principal and stored key; `lockDedupKey`, `internal/service/dedup.go:68-74`),
  held from the lookup until the job is enqueued. Concurrent identical submits to one process enqueue one
  job. The lock is in-process only, and no database lock (no Postgres advisory lock) is taken. A database
  lock would serialise nothing more: each process stores keys under its own `k`, so two processes never
  look up or write the same stored key, and D1 is per process whatever the lock. The concurrent subtest of
  `RunDedupStorage` (20 identical submits, each lookup answering only after a wait, run on SQLite by
  `TestDedupKeyStoredAsHMAC` and on Postgres by the encrypted-anchor Postgres test) is the test that fails
  when the lock is removed: every submit then reads its miss before any inserts, and it gets 20 jobs.
- **D1 is per process.** A deployment running several server processes on one Postgres is not protected
  against duplicate floods across processes, only within each one. B1, H1 and L1p still bound such a flood
  per process.
- **Retention:** a sweep in the job maintenance loop clears `dedup_key` once its 10-minute window has
  passed, at most one sweep interval (1 min) later. Erasure (`EraseBySourceKey`, object delete) clears it on
  every job of that source or object, not only pending ones.
- **A failed or cancelled job found by D1 is answered with its status and not re-run:** `status: "failed"`
  or `"cancelled"` and `replayed: false` on the dedup answer, and `status` on gRPC `AnalyzeResponse`, which
  also carries `deduplicated` and `duplicate_age_s`. `ctxt capture`, `ctxt analyze` and the capture
  subcommands exit non-zero, name the job and say how to run the content again: `ctxt job retry` for a
  failed job, `--no-dedup` where the command has it, otherwise a resend after the window. A re-run also
  goes through the idempotency key. The commands that send many items report such an answer on its item
  with the same message, and keep sending the rest: `ctxt capture tabs` and `ctxt capture history` mark
  the item `failed` with the job's ID and exit non-zero (`capture history` keeps its position before that
  visit), `ctxt import github --star-lists` fails that repository, and `ctxt watch` records it as the
  watch's last error. Plain `ctxt capture` prints the dedup note on a dedup answer, as
  `ctxt analyze` does.

**How D1 relates to `duplicates.policy` and keyed repeat.** `duplicates.policy` and keyed repeat decide what
the knowledge base keeps: they compare stored objects, with no time limit. D1 decides whether to run a job
again: it compares jobs, for 10 minutes. D1 applies under every policy, including `keep`, because it never
stores less. The earlier job's result is the answer. D1 covers the window before an object exists, and
failed runs. It merges less than `ContentHash` does (it uses ASCII-only normalisation and no tracking-param
table), so it re-runs a little more often than it could, never less safely.

### Resubmits within the window (D1)

The owner often sends a capture again within the window to add to it: a note, more hints, a corrected wording.
D1 alone would answer that with the earlier job and drop the addition, or run the content a second time.
Instead, the owner's resubmit is merged into the earlier capture. No job is created, no B1, B2, L1p or L1
token is taken, and no provider is called.

**Two keys.** Dedup key v1 is unchanged and still decides "identical". A second key, the resubmit key, is key v1
of the same request with `note` and `hints` left out, so two requests differing only in note or hints share
it. It is stored as `jobs.resubmit_key`: `hex(HMAC-SHA256(k, "resubmit-key-v1" || 0x00 || key))`, under
the same process key `k` with its own domain, so a resubmit key never equals a dedup key. Only the analyze
and capture entries compute it (`ctxt analyze`, `ctxt capture [source]`, `ctxt capture page`, `selection`,
`element`, `item` and their routes). The enqueue path (imports) and in-process callers never store one. A
request with a resubmit key takes the striped lock on (principal, resubmit key) instead of key v1, never both,
and holds it from the lookup until the merge or the enqueue is done.

**Lookup.** Key v1 is looked up first. Its content is normalised (ASCII case and whitespace), so a new wording
can hit it. On a hit, the raw bytes decide: identical content gets the D1 answer, as before; different
content goes on to the merge. On a miss, the newest job with the resubmit key within the window is the
earlier capture.

**Who.** Only the owner's resubmits are merged: the request's viewer is unrestricted (`ok &&
v.IsUnrestricted()`). A transport caller recording principal "" is that owner. A restricted principal's
request, and a context with no viewer, get today's answers. Their jobs still store a resubmit key, which the
sweep and erasure clear like the dedup key. A job created by a system caller (watcher, feed sync, batch)
stores no resubmit key, so an owner resubmit never merges into it.

**A source key.** An owner resend that carries a `source_key` within the window is a resubmit like any
other: it merges into the first capture, its note appended to the capture's, and answers `resubmit:
"updated"`. This is deliberate. The source-key path would instead store the resend's note in place of the
object's; within the window the owner is adding to what they just sent, so the merge is kept. Past the
window a resend under the same source key takes the source-key path.

**The capture's note and hints.** For a pending or running job: the job's note and hints plus its amendment's.
For a completed job: its result object's `inbox_note` and user-source tags, plus any amendment left over.

**Rows, by the earlier job's status:**

| Request against the capture | pending | running | completed | failed, cancelled |
|---|---|---|---|---|
| new wording, same note and hints | the job's body is replaced and its `dedup_key` stored again; `updated: [raw_content]` | D1 answer; the wording stays | D1 answer; the wording stays | today: a new job when key v1 missed, else the D1 answer |
| new note or hints, same or new wording | merged: `updated` names `inbox_note`, `tags` | merged | merged into the object | today |

A merge appends the request's trimmed note after a blank line, unless the capture's note already holds it
as whole blocks (`storageutil.AppendNoteBlocks`). Hints are split by the tag rule (`taglabel.Split`) and
added to the user tags (`storage.MergeTags`). A merged request keeps the earlier wording, leaves `dedup_key`
as it was, and creates no second job. A request that brings nothing new answers `resubmit` with no
`updated`. On a pending or running job the merge is written to `jobs.amendment` (JSON `{"notes": [...],
"hints": [...]}`, one entry per appended block), conditioned on `jobs.amendment_seq`, which each write
increments. On a completed job it updates the object's `inbox_note` and tags and publishes
`object.updated`. When three conditioned writes in a row lose to concurrent ones, the request fails with
`ErrObjectChanged` (409 on `/api/v1/analyze`) and nothing of it is written.

**Bounds.** A merge that would make the capture's note longer than the per-request note limit
(`MaxAnalyzeNoteBytes`), or give it more user tags than `taglabel.MaxTags`, is refused whole: 400
`INVALID_REQUEST` with `details.field` `note` or `hints`, gRPC `InvalidArgument`, CLI exit 2 naming the
field. Nothing is written.

**Out of scope (today's answer, nothing merged):** encryption asked (`encrypt`, `encrypt_scope`); the earlier
job sealed; a `source_key` or `attach_to` naming an encrypted object; the result object encrypted; a binary
body (a blob reference or a payload encoding). The check runs at admission, and again at completion.

**Fail-closed at completion.** Every completion path goes through `markCompleted` (from `process` for a
duplicate and for a new object, `reinforceExisting`, `settleCreateRace`, `fillStub`, `settleKeyedBody` and
`updateStored`). It reads the amendment and its sequence. If the job, its result, the object under its
source key or the object it is part of is sealed or cannot be read, the amendment is dropped: the warning
`jobs: resubmit amendment dropped` (job, object, reason; never the note) is logged, and `amendments_dropped`
counts it. Otherwise the amendment is applied to the result object, and `CompleteAmended` completes the job
and blanks the amendment, both only if the sequence is unchanged. When it moved, the read and apply run
again (three times). After that the job completes with the amendment left over, and only the object path of
a later resubmit applies it, under the same check. The sweep clears it with the keys.

**Answers.** 200 `{job_id, object_id?, resubmit: "updated", updated: [...], duplicate_age_s}`; `deduplicated` is
never set with `resubmit`. `job_id` is always the earlier capture's job. `AnalyzeResult` also carries
`object_id` when the merge went to the completed job's object. `CaptureResult` and `CaptureItemResult`
carry the job only. gRPC `AnalyzeResponse` carries `resubmit` (5) and `updated` (6). The CLI prints `updated
<job-or-object-id>: wording, note, tags` (or `nothing new`), and `--format json` prints the served result.

**Counting.** A merge is still a D1 hit (`dedup_hits`); `dedup_updated` counts the merges among them, and
`job stats` prints exact and updated repeats apart. gRPC `JobStatsWindow` carries `dedup_updated` (10) and
`amendments_dropped` (11).

**Retention and erasure.** The sweep clears `dedup_key`, `resubmit_key` and a left-over `amendment` once the
window has passed. Object delete and source-key erasure blank all three.

### Retries, breakers and replays (R1–R4)

- **R1.** A job still runs at most 1 + 3 times. Retry delays are drawn with full jitter, so the workers do
  not retry in step.
- **R2, at job start.** Before the run's first paid provider call, the worker checks every breaker the
  pipeline needs. If any is open, or half-open with its probe already taken or kept for another run, the
  job is deferred to the end of the cooldown (`run_after`) without spending a retry. A run that passes the
  check while a breaker is half-open keeps that breaker's probe: its first call to the provider is the
  probe, and the workers starting alongside defer instead of starting and having their calls refused. A run
  put off, or ending without calling the provider, gives the probe back. The probe is kept for at most one
  cooldown (30 s): a run that has not called the provider by then no longer holds the others back, the next
  run to start may take the probe, and the first run's later call is then refused like any other. During an outage, queued jobs wait
  for the provider instead of completing without enrichment.
- **R2, what is a failure.** Transport errors, timeouts, 5xx, 408 and 429 count, and so do the answers
  that fail every call until the operator acts: a refused key (401, 403, kit's auth and permission errors)
  and a model the provider does not have (404, kit's model error). An expired key opens the breaker, and
  the runs meanwhile are degraded, counted and noted, and raise the circuit events. Other 4xx answers and
  unusable replies are about the object and do not count.
- **R2, provider Retry-After.** A provider error carrying Retry-After (kit's rate-limit error) holds the
  breaker: once open, it stays open until the later of its cooldown and that time, capped at 10 minutes, and
  no call leaves the process meanwhile. The failed run's retry waits at least as long (`run_after` is the
  later of the R1 delay, the breaker's open-until and the provider's Retry-After, capped).
- **R2, LLM failures mid-run.** The LLM steps keep their degrade-don't-fail design: a failed or refused LLM
  call is skipped by its step. Once the breaker is open, the rest of the run's LLM calls are refused without
  leaving the process. The run then completes without the missing enrichment and is marked **degraded**:
  - the stat `degraded_runs` counts it;
  - the job log gets `llm unavailable: N calls refused or failed; enrichment incomplete`.

  Degraded enrichment (`metadata_status=pending` and the other skipped steps) is **not re-run
  automatically**. A future re-enrichment sweeper would be a separate spend path. It needs its own rate and
  breaker rules, and its own review, before it is built.
- **R2, embedder failures mid-run.** The run ends as an ordinary retryable failure. It spends a retry, with
  `run_after` set to the later of the R1 delay and the breaker's open-until.
- **Bound.** Provider calls per job ≤ (1 + max retries) × calls per run. Deferrals at start cost nothing.
  **The one exception** is stale recovery (`RecoverStale`, `jobs.stale_timeout`). It puts a job whose
  worker died or hung back to pending without spending a retry, and that run pays in full. This existed
  before and is unchanged.
- **R3.** A replay of a failed job (a resend with the same idempotency key) is refused while a provider the
  pipeline needs is down: 503 `PROVIDER_UNAVAILABLE`. The details carry `provider`, `open_until` and
  `retry_after_s`. Retry-After stays at most 30 s even when a provider's Retry-After holds the breaker longer;
  `open_until` then names the later time. The job stays failed, and the stat `replays_deferred` counts the refusal. `ctxt job retry`
  is not covered: it is an explicit owner action, and the job goes back to pending, where R2 defers it.
- **R4.** Repeated replays are surfaced as an event, not capped.

### `no_replay`

`no_replay` is a field on the analyze and capture bodies. When a key hit finds a failed job, it answers
200 `{job_id, status: "failed", replayed: false}` and re-runs nothing. **It is a client opt-in.** Requests
without it replay exactly as before, and deliberate reruns still replay, so no existing caller sees a
change. The CLI sets it on its own automatic resends only. It is not part of the dedup key.

### CLI resend rules

The CLI's server client (`dpkmsclient`) resends a submission only when the command asks for it.

- **Asked to slow down.** A 429 or 503 with Retry-After of 60 s or less is waited out, at most 2 times
  (`--max-retries`, 0 to 5). A longer Retry-After exits 64 (429) or 6 (503) with
  `server busy: retry after Ns`.
- **Failures.** A failure after the server was reached, or a 5xx, is resent after a jittered backoff (full
  jitter up to 1 s, then 2 s, 4 s, …, capped at 30 s). The resend carries the same idempotency key and
  `no_replay`. A server that was never reached is not retried, so the "cannot connect" exit code stays 70.
- **Breaker.** 3 consecutive network or 5xx failures in one command stop it:
  `server unreachable after 3 tries; stopping`, exit 6.
- **Importers.** Server-run importers resend only on a Retry-After answer.

The per-scope rate applies to the owner too, so `ctxt import` commands and `ctxt import batch` run at about
2 items a second, waiting when the server asks. Nothing is dropped.

### Events and stats (owner-only)

**Events.** These events go to the outbox and to `ctxt events --follow`. Only the owner receives them.
Restricted viewers never see runtime topics.

- `ctxt.runtime.capture.rate_limited`
- `ctxt.runtime.capture.repeat_detected`
- `ctxt.runtime.queue.overloaded` and `ctxt.runtime.queue.recovered`
- `ctxt.runtime.provider.circuit_opened` and `ctxt.runtime.provider.circuit_closed`
- `ctxt.runtime.job.replay_repeated`
- `ctxt.runtime.principal.rate_exceeded`
- `ctxt.runtime.origin.rate_exceeded`

Payloads carry principal IDs and URL hosts. They never carry full URLs, content, the profile or
`dedup_key`.

**Stats.** `job stats` covers:

- queue counts: pending, waiting for a retry, and per-scope refusals;
- provider breaker states;
- `degraded_runs` and `replays_deferred`;
- the last hour's submissions, refusals and dedup hits;
- the top 5 principals and hosts.

It is available as a CLI command (`ctxt job stats`, `dpkms job stats`), over REST (`GET /api/v1/jobs/stats`)
and over gRPC (`GetJobStats`). It is owner-only on every surface: the route gate answers 403 `NOT_SHARED`,
the service check is the backstop, and gRPC answers `PermissionDenied`. Live fields (breakers, run counters,
windows) come from the running server. `dpkms job stats` without a server reports store counts only and
`live: false`.

### Thresholds

The thresholds are fixed in code in this version. If they are made configurable later, config may only
**lower** them, never raise them, following the rule the extension's day limit already uses (ADR-092).

---

## Rationale

### Frequency, not cost

The rules bound **how often** jobs are admitted and **how many** may wait. They do not bound **cost**. The
owner decided on 2026-12-12 that the server has no spend cap, and this ADR does not reopen that. What the
rules leave open, per principal, for a loop of distinct submissions on any admitted path is shown below.
The figures use small hosted models at list prices and assume about 1 s per provider call. They are not
measured.

| Bound | plain job (5 calls) | typical 512 KiB job (≈ 260 calls) | adversarial 512 KiB job (≈ 9,400 calls) |
|---|---|---|---|
| Admission only (B1: 172,800 jobs/day), if workers were unlimited | ≈ $1,500 / $200 per day | ≈ $22,400 / $3,070 per day | ≈ $390,000 / $48,700 per day |
| Worker-bound, the real ceiling: 4 workers × 86,400 s × 1 call/s = 345,600 calls/day per instance, which one principal can take whole | ≈ $600 / $79 per day | ≈ $170 / $24 per day | ≈ $83 / $10 per day |

Each cell gives two figures, one per model price. Worker-bound spend is per call, so a loop of small plain
jobs is the most expensive per day. Faster calls or more workers raise that row in proportion. Every row is
above **$5/day/tenant**. That figure is a reference point from the project's cost review, **not an owner
target**. Closing the gap would need a spend cap, which is an owner decision outside this ADR.

### Why these numbers

- **120/min per scope** is twice the extension's pace (1 send per second), so a well-behaved extension never
  sees a 429.
- **600/min per instance** is 5 scopes at full rate.
- **H1 at 600/min** (5 × B1) bounds the one thing B1 does not count, dedup and idempotency answers. A client
  resending after lost answers meets B1 before H1.
- **250 pending per scope** is one maximal extension walk (200) plus 50. It is also half of 500, so one
  scope alone can never cause the instance-wide 503.
- **500 pending** equals one profile's daily gate. The queue recovers at 400.
- **The 10-minute D1 window** is longer than the extension's whole automatic retry span, and short enough
  that a deliberate re-capture later is not refused.
- **Retry-After 60 s** on L1 and L1p is a fixed pause, not an estimate of how long the queue takes to drain.

### Owner exemption and worst case

Without the exemption, two restricted principals at their pending share, or five at full rate, would lock
the owner out of their own instance. The owner and each system caller stay under B1, H1 and L1p. The worst
case admitted is:

- **840/min and 1,000 pending** with the owner and one system caller (600 + 120 + 120; 500 + 250 + 250);
- of which **720/min and 750 pending** with the owner alone.

Fan-out children of admitted jobs come on top of the pending figure. A per-run fan-out cap is a separate
spend question.

On a private instance every caller is the owner, so B2 and L1 never bind there. A runaway local script is
bounded by B1, H1 and L1p.

### Alternatives rejected

- **Gates in the HTTP handlers.** These would differ by route, miss gRPC and in-process callers, and add
  REST-only logic.
- **Reusing `ReadLimiter`.** It is off on private instances, where a runaway local script is the main case.
- **Refusing oversize batches up front (413).** This is simpler, but it would break today's
  10,000-record owner imports outright. Resume from `not_admitted_from` keeps them working.
- **Turning LLM failures into run failures.** This would change what every user gets on any LLM hiccup.
  Deferring at start plus degraded marking gets the outage behaviour without that change.
- **A plain hash in `jobs.dedup_key`.** A database or backup reader could test guesses at short content.

---

## Consequences

### Positive

- One component, one guard: a new job-creating path cannot skip the rules without failing a test.
- Runaway loops are refused within a minute, on private instances too, before they reach the daily gate.
- A provider outage no longer burns the queue on un-enriched runs or replays.
- The owner sees what is running away (`job stats`, events) without any third party being involved.

### Negative

- The owner's own bulk imports are paced at about 2 items a second.
- Unresolved restricted callers share one bucket and one pending share, so one of them can use up the share
  for the rest.
- Rate buckets, windows and the HMAC key are per process. A restart resets them, and several processes on
  one Postgres do not share them.
- The in-memory counters and "once per window" sets are bounded at 4,096 keys each (`eventKeys`). The
  suppressions reuse the windowed LRU of `internal/ambient/dedup`, whose capacity is 4,096
  (`internal/ambient/dedup/dedup.go:36`), and the counters take the same bound, so one size holds
  everywhere. This is lower than the 10,000 keys first proposed because of memory: the V1 counter keeps up
  to 301 timestamps per key, and filled to the bound it measured about 33 MiB of heap at 4,096 keys against
  about 79 MiB at 10,000 (Go heap after GC, 24-byte timestamps, slices at exact size, so a floor;
  `TestEventCounterHeapAtBound` measures both and filling it through its own add path). Many
  distinct hosts or keys can evict the entries behind a real runaway, so V1, V2 and `repeat_detected` can
  go quiet. This
  affects visibility only, not enforcement: B1, L1p and L1 have their own limiter and counts, and the keyed
  limiter evicts by idle time, so a busy key is never pushed out.
- Spend is not capped (see Rationale).

### Neutral or Considerations

- Fan-out children of an owner importer run can push restricted callers to 503 until the queue drains.
- Restricted callers' L1 and B2 refusals carry no instance-wide counts. Only the owner sees `pending` and
  `max_pending`.

---

## Privacy

**What is processed.**

- Per scope key (a principal ID, or `owner`, `system:<name>` or `unresolved`): submission counts (B1, V1,
  L1p). `job stats` lists the top 5 restricted principals by submissions in the last hour.
- Per job: `admission_scope`, which is the principal ID `user_principal` already holds, or `owner`,
  `system:<name>` or `unresolved`. This adds no new personal data.
- Per profile and URL host: capture counts over 10 minutes (V2), and the top 5 hosts.
- Per principal and dedup key: a pseudonymous fingerprint of a request, stored only as an HMAC under a key
  held in process memory.
- Events: principal IDs and URL hosts.

**Purpose.** Abuse and runaway detection on the submission path: refusing runaway loops before they reach
the daily gate, and showing the instance owner what is running away. Nothing else. There are no analytics,
no reporting to third parties, and no use for ranking or recommendations.

**Legal basis (guidance for operators, not a representation by the project).**

- **GDPR.** On a hosted instance, where the operator is not the data subject, the operator's likely basis is
  its legitimate interest in the security and integrity of the service and in preventing abuse
  (art. 6(1)(f); art. 32). The operator does the legitimate-interest balancing test for its own deployment.
- **Québec's Law 25.** The purpose above is stated at collection (s. 8) through the line in
  `docs/dpkms/privacy.md`. The operator's privacy impact assessment for a new system (s. 3.3) should cite
  this ADR. It should also record the operator's conclusion on s. 8.1 (technology able to identify, locate
  or profile a person).
- **The project's view on s. 8.1**, which the operator confirms for its own deployment: counting captures
  per profile and URL host is abuse detection, not profiling. The profile never leaves memory, events and
  `job stats` carry the host only, the window is 10 minutes, and the only purpose is security.
- **Minimisation** (GDPR art. 5(1)(c)): hosts only, never URLs or content; counts, not histories; the profile
  is in no event and not in `job stats`; `dedup_key` is in no event.

**Retention.**

- In-memory counters, windows and top-N lists last at most their window (10 minutes or 1 hour). They are
  bounded at 4,096 keys each and lost on restart.
- Outbox events follow `server.events_retention` (default 7 days). An operator who raises that setting
  raises it for these events too.
- `jobs.dedup_key` is cleared after its 10-minute window (at most one sweep interval later) and by erasure.

**Notice.** `docs/dpkms/privacy.md` carries one line for hosted instances under "Logging & Telemetry".
Operators of hosted instances carry it into their privacy notice.

---

## Implementation Notes

- **Service and wiring:**
  - `internal/service/admission.go`: scope keys, H1, `enqueueAdmitted`, `rerunAdmitted`,
    `enqueueTaskAdmitted`, `admitStore`;
  - `internal/admission`: error types, codes and the system mark;
  - `internal/service/dedup_key.go` and `dedup.go`: key v1, the HMAC and the sweep;
  - `internal/service/job_stats.go`: stats and the hour window.
- **Worker and backoff:** `internal/backoff` and the worker's provider breakers (R1, R2); `rerunFailed`
  checks the breakers (R3).
- **Migrations:** `jobs.run_after`, `jobs.dedup_key` and `jobs.admission_scope`, with their indexes, in one
  SQLite and Postgres migration pair.
- **CLI:** `dpkmsclient` holds the resend loop and the per-client breaker; `ctxt job stats` and
  `dpkms job stats`; `ctxt feed sync --all`; the Slack and Discord importers' server-run flags.
- **Tests:** the dedup fixture and wire-field guard, the type-checked admission guard, per-path admission
  tests with restricted and owner viewers, and owner-only tests on HTTP, gRPC, SSE and the CLI.

---

## References

- ADR-023 – Authentication and authorization (viewers, principals)
- ADR-080 – Sharing and per-viewer visibility (restricted viewers)
- ADR-092 – Browser extension on Exo (the extension's own runaway rules and day limit)
- ADR-093 – The CLI is the API (commands for the importer runs and the all-feeds sync)
- `docs/dpkms/privacy.md` – Logging & Telemetry
