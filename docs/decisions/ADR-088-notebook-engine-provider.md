# ADR-088 – The `notebook` Provider Role: Notebook Engines Behind One Interface

> **Status:** Proposed
> **Date:** 2026-12-01
> **Author:** jadb
> **Applies to:** dPKMS, ctxt: provider roles, egress, podcast and YouTube ingest, cited Q&A, the `coach` feature
> **Supersedes:** None
> **References:** ADR-007 (transactional outbox), ADR-036 (SurfSense evaluated and not adopted), ADR-065 (pluggable adapters), ADR-076 (media as text representations), ADR-077 (ctxt is a pure API client), ADR-078 (no plugin system)
> **Part 2:** answer and citation storage, feed settings, item identity, lifecycle, re-derive and language are decided in the second half of this ADR (see the last heading). Nothing below decides them.

---

## Context

Podcasts (RSS feeds with audio enclosures), YouTube channels and playlists, and later lectures, papers and books are long, spoken or paged material. Two things are missing: a transcript for the sources ctxt cannot fetch or transcribe itself (YouTube has no ctxt path at all), and grounded question answering across many sources with citations, which ctxt search does not do. Notebook engines (Google NotebookLM, open-notebook, SurfSense) do both: they take sources into a notebook, return source text, produce a per-source guide and answer questions with citations.

The engines differ in what they promise and what they leak. Measured 2026-12-01:

- **notebooklm-py 0.8.6** (unofficial CLI over Google's undocumented web endpoints, MIT, 41 contributors). Every operation has `--json`. A failure is exit 1 with a JSON envelope on stdout. Cited text is verbatim with character offsets. No timestamps exist anywhere in its text. There is no language option. `usage --json` reports five-hour and weekly percentages and per-action costs, not the plan tier, a source cap or a daily counter.
- **open-notebook 1.15.1** (self-hosted, MIT, REST). Auth is one shared password sent as `Authorization: Bearer`. The API is unversioned (OpenAPI 3.1 is served, `info.version` is a constant). Citations are tags the model writes into the answer text; there are no offsets and no passage text.
- **Google's official NotebookLM Enterprise API (v1alpha)** has no ask and returns no source full text, so it cannot serve cited Q&A.
- **SurfSense** was evaluated in ADR-036 and not adopted. Its project reports that its company wound down on 2026-11-27 and that its REST and MCP stack moved to a `legacy` branch. It has not been probed for this ADR.

The first draft of this design (a provider sketch) assumed more than the probes found. Where they differ, the probes decide; the differences are listed under "What changed from the sketch".

ctxt stays the system of record (ADR-076). An engine is a derivation service, not storage. Everything pulled from an engine is stored as text representations with provenance, so an engine or an account can vanish without knowledge loss.

---

## Decision

**ctxt gains a provider role, `notebook`, with one Go interface and three drivers. The coaching feature built on it is `coach`. Drivers are compiled in and chosen by config like the other provider roles. A hosted engine is opt-in, private material never reaches one, and every engine call is guarded, redacted where it carries free text, and refused while offline.**

### a. Names

| Thing | Name |
|---|---|
| Provider role | `notebook` (config `providers.notebook.backend`) |
| Coaching feature | `coach` |
| Drivers | `notebooklm` (hosted), `open-notebook` (self-hosted), `surfsense` (self-hosted, conditional) |
| Test backend | `stub` (tests only; its output is never stored as knowledge) |
| Backend value `auto` | resolves to `open-notebook` when it is configured and ready, otherwise to "unavailable". Never to `notebooklm` |

The self-hosted engine is open-notebook. The hosted engine is Google NotebookLM through the owner's own Google account, signed in by a human (section e). Every later task, flag and doc uses these names.

### b. The role: interface, errors, capabilities, source kinds

The role lives in `internal/providers` beside the other roles and is reached through the factory, with the exec seam (`WithCommandRunner`) for the CLI driver. It is not an adapter in the ADR-065 sense and not a plugin (ADR-078).

```go
type NotebookProvider interface {
    Name() string
    Capabilities(ctx context.Context) (NotebookCaps, error)
    Ready(ctx context.Context) error // nil = usable now; typed error otherwise
    EnsureNotebook(ctx context.Context, key, title string) (NotebookRef, error)
    AddSource(ctx context.Context, nb NotebookRef, in SourceInput) (SourceRef, error)
    ListSources(ctx context.Context, nb NotebookRef) ([]SourceInfo, error)
    SourceStatus(ctx context.Context, nb NotebookRef, s SourceRef) (SourceState, error)
    SourceText(ctx context.Context, nb NotebookRef, s SourceRef) (SourceText, error)
    SourceGuide(ctx context.Context, nb NotebookRef, s SourceRef) (SourceGuide, error)
    Ask(ctx context.Context, nb NotebookRef, in AskInput) (Answer, error)
    DeleteSource(ctx context.Context, nb NotebookRef, s SourceRef) error
}
```

Additions to the earlier sketch: `Ready` (section e) and `ListSources` (needed to reconcile an unconfirmed add; see errors). Deleting a notebook belongs to lifecycle (part 2).

```go
type SourceKind string // youtube, web, text, audio-blob, pdf, epub, docx, pptx, video-blob

type SourceInput struct {
    Kind  SourceKind
    URL   string        // youtube, web
    Text  string        // text
    Blob  io.Reader     // *-blob, pdf, epub, docx, pptx (read from the blob store)
    Name  string; Size int64; ContentType string
    Title string
    Class DataClass     // the egress gateway's data class; see section f
}

type AskInput struct {
    Question string
    Sources  []SourceRef // empty = whole notebook; otherwise the subset to answer from
}

type Answer struct {
    Text      string
    Citations []Citation
}

type Citation struct {
    SourceID       string
    SourceReliable bool   // false when the engine's id did not resolve to a source in this notebook
    Number         int
    Text           string // verbatim cited passage; empty at item level
    StartChar, EndChar int // offsets into SourceText; -1 when absent
    ChunkID        string
}
```

`SourceState` is `pending | processing | ready | failed`, plus `Reason` when failed. Every `Ask` is an independent question: no driver sends a follow-up turn (see Citations below).

**Reason codes** on a failed source: `no_captions`, `fetch_failed`, `too_large`, `copy_protected`, `unsupported_kind`, `unconfirmed`, `unknown`. Backed by a probe: `too_large` (open-notebook answers 413 above its upload cap), `fetch_failed` (open-notebook reported "YouTube blocked or failed" for one video while another completed), `unconfirmed` (NotebookLM). `no_captions` and `copy_protected` come from vendor documentation and are not yet measured. The caller falls back to local extraction on `no_captions`, `copy_protected` and `unsupported_kind`.

**Typed errors.** Drivers map engine failures onto these and nothing else; callers match with `errors.Is`/`errors.As`.

| Error | Meaning and mapping |
|---|---|
| `ErrAuthExpired` | NotebookLM `AUTH_REQUIRED`, `AUTH_ERROR` (exit 1); open-notebook 401. Carries the one command the user runs (section e) |
| `ErrRateLimited` | NotebookLM `RATE_LIMITED` with `retry_after` (documented, not triggerable within the probe); open-notebook has no limiter |
| `ErrQuotaExhausted` | `usage` reports the window exhausted or an action without sufficient quota. Carries the reset time |
| `ErrNotFound` | `NOT_FOUND`; open-notebook 404 |
| `ErrUnconfirmedWrite` | NotebookLM `UNCONFIRMED_WRITE` (`commit_state: unknown`, `recovery_action: inspect_and_reconcile`). The write may or may not have landed. The caller lists sources before any retry; a blind retry is a defect |
| `ErrCapReached` | `NOTEBOOK_LIMIT`, the declared source cap, or open-notebook 413 |
| `ErrUnsupportedKind` | the driver does not advertise the kind |
| `ErrEgressRefused` | the guard refused the call (class, opt-in or offline); never reaches the engine |
| `ErrUnavailable` | engine unreachable, breaker open, or session not ready |

**Capability flags.**

```go
type NotebookCaps struct {
    Hosted                bool
    SourceKinds           []SourceKind // only kinds a probe has verified for this driver
    MaxSourcesPerNotebook int          // 0 = no documented cap
    MaxSourceWords        int
    MaxSourceBytes        int64
    DailyAdds, DailyAsks  int          // 0 = no documented cap
    Citations             Granularity  // none | item | passage: the most the engine can return
    Guide                 bool
    Timestamps            bool
    LanguageHint          bool
}
```

| Flag | `notebooklm` | `open-notebook` |
|---|---|---|
| Hosted | true | false |
| SourceKinds | youtube, web, text, audio-blob | youtube, web, text, audio-blob |
| MaxSourcesPerNotebook | 50 (`standard`), 600 (`top`) | 0 (none seen) |
| MaxSourceWords / Bytes | 500000 / 200 MB (published consumer figures, not probed) | 0 / 100 MB (default of its upload cap, set by its operator) |
| DailyAdds / DailyAsks | 0 / 50 (`standard`), 0 / 5000 (`top`) | 0 / 0 |
| Citations | passage | item |
| Guide | true | true (insights) |
| Timestamps | false | false |
| LanguageHint | false | false |

Neither engine returns timestamps and neither takes a language option (NotebookLM answered a French question about an English source in French, so answers follow the question's language; open-notebook was not tested). `audio-url` is not a kind: NotebookLM rejects a direct `.mp3` URL (exit 1, `UNCONFIRMED_WRITE`) and leaves a ghost row whose title equals the URL, so ctxt always downloads an enclosure, keeps it in the blob store and uploads it.

**Source readiness.** A source is `ready` only when its text is complete. NotebookLM: `source wait` exit 0 (exit 2 is a recoverable timeout, state `processing`). open-notebook: `completed` is not enough, because embedding and insights land afterwards; the driver reports `ready` only when the source's `embedded_chunks` is above zero. A source that is not `ready` never yields stored text, so an empty transcript cannot be stored while the engine is still working.

**Which interface additions go in now** (survey of twelve media: video lectures, talks, papers, books, course material, newsletters, meetings and others):

| Addition | Now or later | Reason |
|---|---|---|
| Kinds `epub`, `docx`, `pptx`, `video-blob` in the enum | Now | A string value, no structural change. No driver advertises them: Google's EPUB support is reported with conflicting claims and open-notebook's is unverified, so each needs a probe first |
| Failure reason codes on `SourceState` | Now | Two probe-backed failure shapes exist; callers need them to choose a fallback |
| Source subset on `AskInput` | Now | Mixed notebooks (talks plus slides, a shelf of books) need it. NotebookLM scopes an ask with `-s` (probed); open-notebook scopes by its context config |
| `Class` on `SourceInput` | Now | Lets a driver refuse a hosted add as defence in depth (section f). The guard stays above the driver and is the primary check |
| Page and timestamp fields on `Citation`, `page` granularity | Later | No engine returned either (NotebookLM cites characters; PDF page citation is unverified). ctxt maps a character offset to a time itself, through the section timestamps of its own transcript |
| Per-kind caps for the new kinds | Later | No measurement exists for them |

**Sharding.** One notebook holds at most `MaxSourcesPerNotebook` sources. `EnsureNotebook` takes a key of the form `<medium>:<id>:<n>` (`n` is the shard). The driver writes the key into the notebook title so a lost mapping can be rebuilt from the engine's list. Where ctxt stores the key-to-notebook mapping is part 2.

### c. Engines and why

- **`notebooklm` goes through the notebooklm-py CLI**, pinned exactly (0.8.6; no release younger than 14 days). The official API has no ask and no source text, so it cannot be the driver. The CLI is used rather than its Python API because every operation has `--json` and the exit contract, and because a Go process that shells out needs no Python import. The accepted risk is stated plainly: the endpoints are unofficial and undocumented, the project reports breakage about monthly, and Google can restrict an account that uses them. Mitigations: an exact pin, the driver parses only the `--json` envelopes, the CLI quirks (ghost rows, `--title` not kept for uploads, `type: unknown` on upload add) live in one file, a conformance suite replays recorded exec output, and a version mismatch makes `Ready` fail. Google renamed NotebookLM to "Gemini Notebook" on 2026-07-16; same service and wire protocol.
- **`open-notebook` is the self-hosted engine** and the default for anything private. Its API has no version, so the image tag is pinned exactly (1.15.1 was probed), the conformance suite compares against a recorded OpenAPI document, and a changed `/api/config` version is a doctor warning. Its STT is an ordinary Whisper server at about half realtime on CPU, and one ask took 179 s with a 4B local model, so ask deadlines are per driver (defaults 5 minutes self-hosted, 2 minutes hosted against a measured 12-30 s).
- **`surfsense` stays a reserved name.** ADR-036 declined it as a dependency, component or architectural basis. An optional driver that talks HTTP to a service the user runs does not adopt it as any of those, so ADR-036 stands. The driver is conditional and lowest priority: it is written only if a probe finds a usable API, and dropped otherwise.
- **Self-hosted order:** `open-notebook`, then `surfsense` if it passes its probe.

### d. Transcript source

Choice: let the engine transcribe, or transcribe locally and give the engine ctxt's own transcript as a `text` source.

| | Local transcript as text source | Engine transcribes the audio |
|---|---|---|
| Offsets | Match ctxt's stored text exactly. NotebookLM offsets matched pasted text exactly apart from newlines (cited text drops `\n`) | Match the engine's text, which ctxt would store as the transcript; audio offsets were exact over 143k characters |
| Timestamps | Kept: ctxt's transcript carries `start_ms`/`end_ms` (ADR-076). Time-coded sections exist | None: neither engine returns any |
| Audio leaves the machine | Never | Uploaded (86 MB, 2h53m ready in 93 s on NotebookLM) |
| Duplicate work | None on a self-hosted engine; ctxt transcribes once | A self-hosted engine runs Whisper again |
| Cost | Local transcription time (open-notebook's Whisper ran at about 0.5x realtime on a loaded CPU host) | Engine time; 93 s for a three-hour upload |

**Decision.** For RSS audio the default is `local`, for both engines: ctxt transcribes through its `transcription` role, stores the transcript representation (ADR-076), and adds that text as a `text` source. A per-feed override `transcript: engine` hands the engine the audio instead. It is allowed only for an engine whose caps list `audio-blob`, only after the feed's audio opt-in when the engine is hosted (section f), and the text pulled back is stored without timestamps, so the episode has no time-coded sections. If `local` is requested and no local transcription backend is available, that is a configuration error. It never falls back to the engine silently (ADR-076 section 0).

YouTube is the exception: there is no ctxt path to its audio (the listing tool fetches metadata only), so the engine fetches the transcript from the URL, `transcript: engine` is the only mode, and YouTube episodes have no time-coded sections. open-notebook needs captions; a captionless video fails with `no_captions` and stays unprocessed.

### e. Authentication for the hosted engine

- **A human seeds the session.** notebooklm-py 0.8.6 documents no password path. The owner runs `notebooklm login` himself, on the host that runs the daemon, in a dedicated profile that nothing else uses. The driver never signs in, never reads or stores Google cookies or tokens, and never asks for the password. The dedicated profile matters because a competing client with the same cookies can supersede a session snapshot within about 10 minutes and kill it within about 30.
- **Session lifetime as measured.** The cookie file showed an expiry about a year out, but the vendor docs say not to use cookie expiry as a health check, and a session can end earlier by competition or a Google risk signal. There is no fixed lifetime.
- **Ready** means `auth check --test --json` exits 0 and `checks.token_fetch` is true. A missing session exits 1 with `token_fetch: null`; a dead one exits 1 with `token_fetch: false` and `AUTH_ERROR` on other commands. `Ready` also requires the installed CLI version to equal the pin.
- **Who keeps it alive.** Options: (1) the user schedules `auth refresh` in cron or launchd, as the vendor docs suggest; (2) the daemon runs it; (3) nobody, and the first failing call reveals a dead session. Option 2 is chosen: the daemon is then the only consumer of the profile, a refresh counts as a hosted call that honours `--offline` and the breaker, and a user's scheduler cannot drift from the daemon's lifetime. It runs only while `notebooklm` is the configured backend, at an interval of 10 minutes (a default that matches the competition window; no interval was measured to be sufficient). `Ready` is checked before each batch of work and cached for one minute, not before every call. **Decision needs owner confirmation:** daemon-owned refresh versus a user scheduler, and the 10 minute default.
- **Expired session.** `ErrAuthExpired`, surfaced with the one command to run (`notebooklm login` with the profile), the breaker tripped with reason `auth_expired`, and every hosted call refused until `Ready` passes again. The failed work stays queued; nothing is recorded as a skip.
- **Master-token path: not supported.** `login --master-token` also needs a human sign-in and yields a durable, full-account token that re-mints sessions. ctxt neither sets it up nor documents it, and no ctxt behaviour depends on it. If a user enables it inside the CLI on their own, `auth check` reports ok and ctxt is unaffected; the risk is theirs.
- **open-notebook auth** is the shared password. It is read from the secret store under `OPEN_NOTEBOOK_PASSWORD`, then the environment, like the hosted API keys of the other roles. The password is the only credential; `/health`, `/docs` and `/openapi.json` need none. When the password is unset the server runs with auth off and logs nothing, so doctor warns when the endpoint is not loopback and the server reports no auth.

### f. Egress, privacy and redaction

1. **Self-hosted by default.** `auto` never selects a hosted engine. `notebooklm` runs only when `providers.notebook.backend: notebooklm` names it.
2. **Hosted receives public content only.** Private and third-party-private material (a book, a licensed course, a meeting, a newsletter, a private capture) is never sent to a hosted engine. An input with no data class counts as not public, and a hosted driver refuses it.
3. **Audio upload to a hosted engine is opt-in per feed**, separately from the backend setting. Only public-feed audio is ever uploaded. A local transcript added as text (section d) is public-feed text and needs only the backend setting.
4. **One class model.** Notebook calls carry the same data class and operation metadata the egress gateway defines for LLM calls, with the operations named `add_source`, `source_text`, `source_guide`, `ask`, `delete_source`. This ADR defines no second class model. `SourceInput.Class` is that type. There is no separate consent store: `core/consent` is telemetry-only and is not used.
5. **Self-hosted does not mean no third party.** open-notebook's default web fetch appears to go through a third-party reader service: a fetched page came back in that service's format (`URL Source:` / `Markdown Content:`). Egress was not confirmed in its logs. Options: (a) rely on the operator blocking egress from the engine's network; (b) change the engine's fetch setting; (c) forbid URL kinds for private material. Decision: **(c) on every engine.** A private source is sent only as `text`, which ctxt extracted itself. The driver refuses `youtube`, `web` and every file kind for a private class, because a URL or a file lets the engine choose how to fetch or parse it. Private file kinds (`epub`, `pdf`) become allowed per driver only after a probe shows the engine parses them locally. This holds whatever the reader question turns out to be. Operators should still block egress from the engine; that is hardening, not the guarantee. Public URLs may go to open-notebook; their URL can reach a reader service, which is accepted for public material.
6. **`--offline` is honoured before every HTTP call and every exec.** HTTP clients use `netpolicy.Guard`. The `notebooklm` driver checks `netpolicy.IsOffline(ctx)` before each CLI call, including `auth check` and `auth refresh`, because the netpolicy guard cannot see a subprocess and the shared command runner (`RunCommand`) does not check it. Loopback stays reachable under `--offline` (kit's definition), so a local open-notebook keeps working; a remote one does not.
7. **Redaction of outbound free text.** The question is the only free text ctxt writes to an engine. It is redacted with kit `core/redact` before sending. Configurable redaction presets are not on next yet, so the rule set is the embedded kit policy: the vendored gitleaks secret rules and global allowlists plus the Presidio PII pack, built with `redact.NewEmbedded` and `SetReplacement(redact.Tag)`. The narrower hand list used by ambient capture is not used. When presets land, this role takes the strictest preset for a hosted engine and the default preset for a self-hosted one. Source text is not redacted: it is public by class and redaction would break offset identity with the stored text.
8. **No credentials in logs.** CLI stderr (it carries a cookie-binding warning) and the open-notebook authorization header are never logged.

### g. Legal note

Only public-feed audio is ever uploaded to a hosted engine. The YouTube listing tool (yt-dlp) fetches metadata only: no media is downloaded. notebooklm-py drives unofficial, undocumented Google endpoints; use of them, and any consequence for the account, is the user's own risk. open-notebook and SurfSense run on infrastructure the user controls.

### h. Libraries built on

The shared library is `hop.top/kit` at the version in go.mod (v0.5.0-beta.17), with `hop.top/cite` v0.1.1 and `hop.top/xrr` v0.1.0-alpha.5. Checked against that source.

| Package | Used for | Not covered |
|---|---|---|
| `core/breaker` | One `breaker.New` per backend: `MaxConcurrent(1)` (serial adds, one hosted call at a time), `WithCircuit` (outage cut-off), `OnTrip(Halt)`, `Trip("auth_expired")` and `Reset()` around the session check, `WrapValue` around calls. Already used by `internal/lateral/adapters/breaker` for LLM and GitHub; new for provider roles | Daily caps. `MaxPerInterval` is a smooth token bucket (50 per day is one per 29 minutes) and `MaxOps` counts until `Reset()` with no window and no persistence. **Gap, proposed owner: kit `core/breaker`** (a windowed, persistable count policy). Until it lands the declared `DailyAsks` is advisory, and the enforced brake is the engine's own quota report and `RATE_LIMITED`. `Timeout` applies only through `Executor()`, so call deadlines come from the context |
| `core/redact` | Outbound question text: `redact.NewEmbedded`, `SetReplacement(redact.Tag)`, `Apply`; `Stats` for a redaction count in the call log | Presets (default, strict, minimal, off) and per-source enable and disable are ctxt's redaction work, not kit's |
| `core/netpolicy` | `--offline` marker and guard: `Guard` on HTTP clients, `IsOffline` and `ErrOffline`. `WithAllowHosts` can pin the open-notebook client to its configured host | Subprocesses: a CLI call is invisible to it, and the engine's own outbound fetches run in another process. **Gap, proposed owner: kit `core/netpolicy`** (an exec-level guard); until then the driver checks `IsOffline` itself. Not a consent or class model |
| `core/consent` | Not used. Telemetry-only (`kit.telemetry.consent`) | Opt-ins live in config, feed settings and the egress gateway |
| `storage/secret` | `secret.Store.Get` for `OPEN_NOTEBOOK_PASSWORD`, same path as the other provider keys | Google credentials: ctxt never holds them, so no secret exists to store |
| `storage/blob` | Not used for originals: ctxt's own `storage.BlobStore` owns them (ADR-076 section 3) and the driver reads the enclosure through it | A subprocess needs a file path. The CLI driver stages the blob in a 0700 temporary directory and removes it after the source is ready; this is standard library work, not a library gap |
| `runtime/provenance` | `Synthesized[T]` (tier `inferred`, `Version` = driver and engine version) around the `Answer` in CLI and API output, so a reader sees a model-written value | Stored nodes keep the ADR-076 keys (`provider`, `model`); kit's record is an output envelope, not a node schema. Extra stored keys are part 2 |
| `hop.top/cite` | Citation URI identity and parsing (`cite/scheme`), as ctxt already does | Resolving engine citations into passages is ctxt logic (Citations below), not a library need |
| `hop.top/xrr` | Cassettes for the CLI driver (`adapters/exec`) and the REST driver (`adapters/http`), so tests stay hermetic | Not applicable to live probes |

Not used and why: `storage/httpcache` (ETag handling is a non-goal here; feeds already store `etag`), `runtime/job` (ADR-007's outbox is the job path).

### Citations: what a stored citation may claim

The driver reports `Citations` as the most the engine can return. What ctxt stores and shows is never above what it verified:

- **passage**: the engine's cited text is found verbatim, after newline normalisation, in ctxt's stored text of that source. Only then is it shown as a quotation and anchored. NotebookLM web-page offsets did not index its own fulltext (they landed in a sidebar), so matching uses the cited text, never the offsets alone.
- **item** (all of open-notebook, and any NotebookLM citation that fails the match): the engine's answer points at this episode. The wording is "the engine pointed to this source", never "the source says". open-notebook's tags (`[source:<id>]`, `[source_insight:<id>]`, `[document_id:<id>]`) are written by the model; it tagged sources it called unrelated. `SourceReliable` is true only when the id resolves to a real source in the notebook, and even then the tag is a pointer, not proof.
- **none**: no citation is shown.

An empty `Citations` list is normal, not an error: a NotebookLM follow-up that only rephrases returned none. That is why every ask is independent. Storage shape for answers and citations is part 2.

---

## What changed from the sketch

| Sketch or plan said | Measured |
|---|---|
| Caps come from the engine's `usage` report | `usage` has no tier, source cap or daily counter. Caps are declared (below) |
| `audio-url` kind | Rejected by NotebookLM; removed |
| Timestamps possible from an engine | None in either engine; time-coded sections come only from local transcription |
| open-notebook 1.16, "optional password" | 1.15.1 probed (1.16.0 was two days old); one shared password, auth off when unset |
| Collapsed source ids need title matching | Not reproduced on 0.8.6; `SourceReliable` stays as a guard, title matching is dropped |
| Offsets index the stored text | True for audio and pasted text (newlines aside); false for web pages |
| Follow-up turns for coaching | Rephrasing follow-ups return no references; each ask is independent |

## Open choices settled here

- **Caps for the hosted engine.** Options: read the account tier through the Python API (not used: it is outside the CLI contract); discover by failure (a cap hit mid-run, and over-limit behaviour is unmeasured: reject or truncate); a user-declared tier. Chosen: the user declares `providers.notebook.notebooklm.tier` (`standard` default, `top`) with per-cap overrides. `standard` is the fail-safe default: ctxt shards sooner than needed rather than later. The numbers are published consumer figures captured 2026-07-09 and are declarations, not measurements; the probe account's tier was never confirmed. The live brake is `usage`: an exhausted window or an action without quota is `ErrQuotaExhausted`.
- **Session keeper:** section e. **Transcript source:** section d. **Private material:** section f.5. **Citation wording:** Citations above. **Interface additions:** section b table.

## Consequences

- One interface fits three engines and the adopted media (YouTube, talks, papers, books). Later media add kinds and caps, not methods.
- Hosted use is explicit, public-only and per-feed for audio. A private book can use only a self-hosted engine, and in this version only as ctxt-extracted text.
- ctxt needs a local transcription backend for the default transcript path. A three-hour episode costs local transcription time instead of a 93 s upload.
- YouTube episodes have no time-coded sections.
- Hosted work depends on a human-seeded session and an unofficial CLI. A dead session pauses hosted work and asks for one command; it never loses queued work.
- Daily caps are advisory until kit gains a windowed count policy; subprocess `--offline` enforcement is a driver check until kit covers it.
- Citations at item granularity are shown honestly weak. A self-hosted run of paper reading loses page information unless ctxt maps cited text back to its own page sections (a later extension).

## Alternatives considered

- **Google's official Enterprise API for the hosted driver.** No ask and no source text.
- **notebooklm-py's Python API.** It exposes the account tier, but it needs a Python runtime inside the daemon and sits outside the CLI's `--json` and exit-code contract.
- **Master-token refresh to keep the session alive.** A durable full-account token for a convenience; refused.
- **Engine transcribes by default.** Loses timestamps, uploads audio, and repeats Whisper work on a self-hosted engine.
- **A separate consent store or class model for notebooks.** Duplicates the egress gateway; `core/consent` is telemetry-only.
- **SurfSense as the self-hosted engine.** ADR-036 declined it, its project winds down, and it has no probe here.
- **Adopting the ADR-065 adapter substrate.** It models one backend per protocol slot with fetch and serve semantics. A notebook driver is a request and response provider chosen by config, which is what the factory already does for the other roles.
- **An installed pipeline step or plugin per engine.** ADR-078 rules out plugins, and drivers need the guard, the breaker and the factory.
- **Forbid only URL kinds for private material, trusting file parsing.** Unverified for open-notebook; deferred behind a probe.

---

## Part 2 (pending)

A second author decides these. Nothing above decides them.

- Answer and citation storage
- Feed settings and collections
- Item identity
- Lifecycle and deletion
- Re-derive and versioning
- Language
- Coach shapes
