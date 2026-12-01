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

## Part 2: storage, collections, identity, lifecycle, re-derive, language, coach

Part 2 builds on three pieces of work that are not on next. It names the branch each time.

- **ADR-087** (consolidated cross-language knowledge, Proposed, on a separate unmerged branch). Terms reused: *claim*, *statement*, *evidence entry*, *knowledge set*, `compose` structure `answer`, the instance `language` setting.
- **Claim storage**, on the local branches `feat/claim-extraction` (the `claim` node type, `Claim`, `Claim.Verify`, `ClaimIndexRows`) and `feat/claim-links` (the claim edge reads, `ClaimEdgeStore`, on top of the first).
- **Source erasure and holds**, on the remote branch `feat/source-erasure-and-holds`.

### i. Answer and citation storage

On next, an object graph has node types `section`, `tag`, `entity_mention`, `decision`, `task`, `summary`, `code_block`, `open_question`, `artifact` and edges `contains`, `references`, `resolves_to`, `derives_from`. Those edges live inside one object. A citation points from an answer to another object (the episode), so under both options below it is a row of the `edges` table (ADR-049), the table claim links already use. Link types `supports` and `supported-by` already exist in `internal/graph/linktypes.go` on next.

| | (i) `answer` node type plus `cites` edge | (ii) answer statements as claims with support links |
|---|---|---|
| New code | Node type constant, projection and chunk rules, its own statement and quote shape, a `cites` link type, its own renderer | Claim nodes and the `supported-by` link type already exist; the answer is an object that holds claims |
| Answer shape next to ADR-087 | A second one. `compose answer` renders statements with evidence entries; (i) would need a parallel renderer and a parallel reader | The same one. A cited answer is a set of statements, each with evidence entries; one renderer, one `ref` marker |
| Quote integrity | New code to prove a quote is where the offsets say | `Claim.Verify` already holds the invariant: quote equals the text between the offsets, offsets computed by code, never by a model |
| Depends on | Nothing unmerged | `feat/claim-extraction` and `feat/claim-links`, not merged |

**Decision: (ii).** There is one answer shape. **Decision needs owner confirmation** because it makes the storage work wait for the claim work; (i) is the fallback and would add a second answer shape.

**Shape.**

- An answer is a knowledge object typed `answer`. Its `RawContent` is the answer text exactly as the engine returned it. Metadata: `driver`, engine version, notebook ref, collection id, `asked_at`, `question`, `redactions` (count), the source subset, and `lang` (section n). ADR-076's `provider` is the driver name; `model` is whatever the engine reports (NotebookLM reports none).
- Each statement is a `claim` node of the answer object, stamped `produced_by: notebook_answer`, kind `fact`. A statement is the answer span a citation applies to (NotebookLM gives answer start and end per reference), else the sentence that carries a marker, else an uncited sentence. Offsets are located by code in `RawContent`. Answer claims reference no entity, so `claim_index` holds only entity-less rows for them: `ClaimsByEntity` never returns them. ADR-087 enqueues a linking job when an object's claims change, so the claim work must also skip claims stamped `produced_by: notebook_answer` (a small change to the unmerged code, not verified to exist there). Answers are derived text and never become claim-link candidates or consolidation input.
- A citation is an `edges` row from the claim to the cited episode object: type `supported-by` (inverse `supports`, written as claim links write theirs), `from_type: claim`, `to_type: object`. Metadata: `state`, `quote_start` and `quote_end` (character offsets into the transcript representation the citation was verified against, the coordinates ADR-087 uses), `quote_hash`, `text_hash` (hash of that representation's text), `engine_source`, `number`, `confidence`.
- The answer object also gets a `derives_from` edge to every episode it cites at state `passage` or `item`. Erasure follows `derives_from` (section l).
- Visibility: an edge is visible only when both ends are (ADR-087, ADR-080). An answer belongs to the profile that asked.

**States** (part 1 fixed what each may claim):

| State | Stored as | Meaning |
|---|---|---|
| `passage` | edge `state: passage` | The cited text was found verbatim, after newline normalisation, in the stored text, at recorded offsets. Rendered as a quotation cut from the stored text by code, not as the engine typed it |
| `item` | edge `state: item` | The engine pointed at this source: no passage verified. Rendered "the engine pointed to this source", with no quote and no offsets |
| `unresolved` | no edge; claim metadata `unresolved: [{engine_source, number}]` | The engine's id matched no source of the notebook (`SourceReliable` false), or an item pointer named a source ctxt cannot map. Shown as "uncited" |
| `stale` | computed on read | The edge's `text_hash` differs from the hash of the episode's current representation (section m). The edge is not rewritten |

`item` can be upgraded to `passage` only by a ctxt-side check against stored text; recovering a passage for an item-level engine (a vector-search match of the cited sentence, or locating a quotation) is a later extension and is not decided here.

### j. Collections and feed settings

A notebook belongs to a **collection**, not to a feed. A feed is one kind of collection; a hand-picked set of episodes (later talks, papers, books) is another. An episode is one knowledge object whatever collections hold it.

Tables, in the store with migrations on both drivers (SQLite and PostgreSQL), so a store backup or snapshot carries them. The signed config bundle holds config files only and does not.

| Table | Columns (key ones) |
|---|---|
| `collections` | `id`, `kind` (`feed`, `selection`; an open, validated set), `name`, `medium` (`podcast`, `youtube`, ...), `feed_id` (set for kind `feed`, unique), `settings` (JSON), `created_at`, `updated_at` |
| `collection_items` | `collection_id`, `object_id`, `item_key` (section k), `position`, `added_at`; unique on `(collection_id, item_key)` |
| `collection_notebooks` | `collection_id`, `driver`, `shard` (`n`), `key` (`<medium>:<collection id>:<n>`), `notebook_ref`, `created_at` |
| `notebook_sources` | `notebook` (row of the table above), `object_id`, `engine_source`, `text_hash` (hash of what was added), `state` (part 1's `SourceState`), `reason`, `added_at` |

A feed row is unchanged. `feed add` creates its collection; `settings` hangs off the collection because settings that name an engine, a notebook map and a selection are not feed attributes. Settings keys:

| Key | Meaning |
|---|---|
| `pipeline` | pipeline override for the collection's items |
| `engine` | `none` (opt out), `auto`, or a driver name; `auto` follows section a |
| `audio_upload` | hosted audio upload opt-in (part 1, section f.3); default false |
| `transcript` | `local` or `engine` (part 1, section d) |
| `shard_limit` | optional lower source cap per notebook |

**One episode in several collections.** The object is ingested once. `collection_items` links it to each collection, so a second collection costs a row, no download, no transcription and no pipeline run. Each notebook needs its own engine source, because an engine source lives inside one notebook: adding the episode to a second collection's notebook is one `AddSource` of the already stored transcript text. This is cheap because section d keeps transcription local. The source counts toward each notebook's cap.

**Source cap and rollover.** Options: refuse past the cap (a long show stops being askable); evict the oldest engine source (safe, since ctxt is the system of record, but past episodes leave the engine); open a new shard. Chosen: **a new shard**. When a notebook holds `MaxSourcesPerNotebook` sources (or `shard_limit`), `EnsureNotebook` is called with key `n+1`, nothing is evicted, and new items go to the newest shard. A collection ask runs one engine ask per shard, newest first, up to three shards, then states how many older shards were not asked. Each ask stores its own answer object. Merging them is `compose`'s job (ADR-087), not this role's. **Decision needs owner confirmation:** shards (with a fan-out cap) versus eviction.

**Backfill does not fill an engine.** A listing of a back catalogue adds items to a feed collection as objects. An item reaches an engine notebook only when it is new since the subscription or explicitly selected (`collection add`). A hosted notebook is never filled by a bulk listing: 861 videos against a 50-source cap would cost shards and daily quota for material nobody asked about.

### k. Item identity for YouTube

Measured: the official Atom feed returns the newest 15 entries only (no paging; channel id required), guid `yt:video:<id>`; a bounded `yt-dlp --flat-playlist` listing (about 0.8 s for five entries, 8 s for 861) returns bare ids and URLs and has no upload dates; feed dedup is `UNIQUE(feed_id, guid)`; a backfill that wrote the bare id or URL as guid would duplicate every video the Atom feed also returns. The lateral identity-key helper lower-cases every segment, and video ids are case-sensitive, so it must not build these keys.

**Decision.**

- **Feed guid is `yt:video:<id>`, id case preserved, whichever path produced the item** (Atom, flat listing, one-off add). The flat listing path emits exactly that string.
- **The object's `source_key` is `youtube:<id>`, id case preserved.** The `objects` table has a unique index on `source_key` (non-empty) and the submit path already resolves a repeated key to the stored object. The CLI already documents `youtube:<id>` as its example. The item enqueuer sets it for YouTube items, and a one-off add of a watch, `youtu.be`, shorts or embed URL derives it from the 11-character id.
- **Order of checks.** Before creating an object the enqueuer looks up `source_key`. If an object exists (another feed, a playlist, an earlier one-off add), the feed item row points at it and the collection links it: no second object. This is what stops the same video from duplicating across feeds, which a per-feed unique key cannot.
- **Dates.** A flat listing carries none. `published` stays empty until an Atom entry or a per-video fetch supplies it; nothing derives it from list order. Because dedup skips a known guid, an Atom entry for a backfilled video does not fill the date by itself; a metadata update on a duplicate guid is a later enhancement. The Atom parser also drops `media:description`, which leaves item content empty; mapping it to content is required for useful show notes.
- **Gap, proposed owner: the lateral strategies' identity-key package.** Its `normalize` lower-cases ids, which can merge two distinct video ids. This ADR does not use it and does not change it.

### l. Lifecycle and deletion

On next, `DeleteFeed` calls `Feeds().Delete` and removes only the `feeds` row. Hard-deleting an object goes through one function, `blob.DeleteObject`, which `DELETE /objects/{id}` and prune use; on the erasure branch erasure by source key and expiry use the same function (`DeleteObjectWithOptions` with `Immediate`). Erasure there also follows incoming `derives_from` and `discovered_by` edges to delete derived objects, refuses all-or-nothing when any object is held (`ErrObjectHeld`), and may write a tombstone.

**Decision: engine cleanup hooks into that one function, not into a second erasure path.**

- Before it deletes an object it moves that object's `notebook_sources` rows into a `notebook_deletions` queue (engine, notebook ref, engine source id; no content). The object is then deleted as before. Hold refusals therefore queue nothing.
- A job on the existing outbox (ADR-007) drains the queue with `DeleteSource`. Before calling, it checks the object is gone; if the delete had failed, the row is dropped and the engine copy is left.
- A hosted deletion that fails (offline, session dead, breaker open, rate limit) stays queued with its attempt count and error and retries when `Ready` passes. The queue length and oldest age are shown by doctor. Nothing is recorded as done until the engine confirms; `NOT_FOUND` counts as done.
- Deleting an episode through erasure also deletes answers that cite it, because of the `derives_from` edge in section i. An ordinary delete leaves answers in place: the cited edge goes with the object, and the statement reads as uncited.
- Removing an episode from one collection deletes only that notebook's engine source.
- Deleting a feed deletes its collection, the collection's items and notebook map, and queues the notebooks for engine deletion. The part 1 interface gains `DeleteNotebook(ctx, nb)` for this. Episode objects stay, as they do today; removing them is a separate explicit command that uses `blob.DeleteObject`. Deleting a selection collection behaves the same.
- Queued deletions run when the backend is configured. If the backend is later removed from config, the queue is kept and doctor reports it; ctxt does not call an engine the config no longer names.
- An erasure tombstone is checked before an add, so an erased source is not re-sent to an engine.

### m. Re-derive and versioning

- **Automatic re-derive (ADR-086) never calls a hosted engine.** A pipeline with a `notebook` step is classed by the driver's `Hosted` flag: hosted defers, as an unknown or unavailable provider does, and shows in `ctxt upgrade status`. A self-hosted engine counts as local, but automatic re-derive never re-asks a question and never adds a source; it may only pull text or guide of sources already added. Refreshing a hosted collection is an explicit command.
- **Engine text is hashed.** The text pulled from an engine, or the local transcript handed to it, is stored as a `transcript` representation (ADR-076). This ADR adds keys to its provenance table: `text_hash` (SHA-256 of the text), `engine` (driver) and `engine_version`, and gives `origin` the value `engine` for text pulled from an engine. This amends ADR-076's key table; it adds no representation kind.
- **Changed text is a new representation.** A different hash makes a new representation node and the new one becomes current for search and chunking. The old node and the old engine text stay, flagged not current. Nothing is overwritten.
- **Old citations go stale.** A `supported-by` edge whose `text_hash` differs from the current representation's hash reads as `stale`. The edge is untouched and the quotation shown remains the one verified at the time, labelled as from an earlier text. Re-verifying a stale quote against the new text is allowed and creates a new edge; it never upgrades the old one.
- **Out-of-date engine copy.** A `notebook_sources.text_hash` that differs from the current representation means the engine copy is out of date. Self-hosted: replaced automatically. Hosted: reported, and replaced only by the explicit refresh.

### n. Language

Measured: neither engine takes a per-ask or per-source language option, and NotebookLM answered a French question about an English source in French, so an answer follows the question's language. open-notebook has only a global caption-language list that its operator sets; ctxt does not manage it.

- The RSS `<language>` of a feed is stored on the collection as information. It is not passed to an engine, because none accepts it. It may be passed as a hint to the local `transcription` role, where that role takes one.
- The question is sent as written. The effective answer language is the request's `language`, else the instance `language` of ADR-087 (ISO 639-1, default `en`, validated against `doclang.Codes()`). That setting is not on next; until it lands the effective language is the question's own.
- After an answer arrives the driver does not retry (asks are slow and quota-limited). Each statement's `lang` is `doclang.Detect` of its text; when the answer's language differs from the effective language the answer carries `warnings: [language_mismatch]`, as `compose` does in ADR-087. Quotations keep the source language, with the original-language credit ADR-087 prints.

### o. Coach shapes

`coach` adds no node type, no scheduler and no spaced repetition. It stores two kinds of object, both built from pieces above.

**Protocol** (an object, subtype `protocol`):

| Part | Stored as |
|---|---|
| Goal | a `summary` node, metadata `role: goal` |
| Recommendation | a `claim` node of kind `commitment`, `produced_by: coach`, with `supported-by` edges exactly as answer statements have |
| Provenance | the answer object(s) it was drawn from, by `derives_from` |

A recommendation must have at least one citation that is **resolved and not stale**: state `passage`, or state `item`. The write refuses a recommendation with none; on read, one whose citations have all gone stale is flagged `needs_review`, not hidden. A recommendation resting only on `item` citations is flagged `pointer_only`, because the engine's tag is a pointer, not proof (part 1). **Decision needs owner confirmation:** whether `item` counts as resolved. Requiring `passage` is stricter and would make the coach unusable on open-notebook until passage recovery exists.

**Experiment** (an object, subtype `experiment`):

| Part | Stored as |
|---|---|
| Hypothesis | an `open_question` node |
| Protocol reference | a `references` edge in the `edges` table to the protocol object, with metadata naming the recommendation claim ids it tests |
| Success criteria | `section` nodes with metadata `role: criterion` |
| Timeframe | object metadata `starts_on`, `ends_on` (dates) |
| Status | object metadata `status`: `planned`, `running`, `done`, `abandoned` |
| Check-in log | append-only `section` nodes with metadata `role: checkin` and `at` (date); existing check-ins are never edited |

The honest misfits: goal, criterion and check-in have no node type of their own and use `summary` or `section` with a `role` key; that is a convention, not a type. Check-ins are written when a person or a program writes one. Nothing schedules a reminder, and nothing recomputes a review interval.

## Part 2 consequences

- One answer shape serves notebook answers, consolidated answers and coach recommendations. The cost is a hard dependency: the storage work needs `feat/claim-extraction` and `feat/claim-links` merged first.
- A second collection of the same episode costs a row and one engine add, not an ingest.
- Back-catalogue listings never fill a hosted notebook. A long show needs several shards and several asks.
- Deletion has one path. A hosted engine copy can outlive its object by the length of an outage; the queue and doctor make that visible.
- Stale citations are computed, so a re-derive costs no edge rewrites, but it can leave many statements flagged until someone refreshes.
- YouTube dates can stay empty after a backfill.

## Part 2 alternatives considered

- **`answer` node type and `cites` edge.** A second answer shape beside ADR-087's, and new quote-integrity code.
- **Feed settings as columns on `feeds`.** Ties a notebook map and a selection to a feed, so a hand-picked set or a second collection of one episode has nowhere to live.
- **Evicting the oldest engine source at the cap.** Past episodes stop being askable; reversible only by re-adding.
- **A guid per source (`yt:video:<id>` from Atom, bare id from the listing).** Duplicates every video both return.
- **A new erasure path for engine copies.** A second place to forget a hold check or a tombstone.
- **Rewriting stale edges on re-derive.** Overwrites what was verified and costs a write per citation.
- **A scheduler for check-ins.** Outside this feature and unneeded by the stored shapes.
