# ADR-088 – The `notebook` Provider Role: Notebook Engines Behind One Interface

> **Status:** Proposed
> **Date:** 2026-12-01
> **Author:** jadb
> **Applies to:** dPKMS, ctxt: provider roles, egress, podcast and YouTube ingest, cited Q&A, the `coach` feature
> **Supersedes:** None
> **References:** ADR-007 (transactional outbox), ADR-036 (SurfSense evaluated and not adopted), ADR-049 (edges), ADR-065 (pluggable adapters), ADR-076 (media as text representations), ADR-077 (ctxt is a pure API client), ADR-078 (no plugin system), ADR-080 (sharing and content classes), ADR-086 (automatic re-derive), ADR-087 (consolidated cross-language knowledge, Proposed; not yet on the development branch)
> **Part 2:** answer and citation storage, collections and feed settings, YouTube and podcast item identity, lifecycle and deletion, re-derive and versioning, language and the `coach` shapes follow the part 1 sections. The list of open owner calls closes the file.

---

## Context

Podcasts (RSS feeds with audio enclosures), YouTube channels and playlists, and later lectures, papers and books are long, spoken or paged material. Two things are missing: a transcript for sources ctxt cannot fetch or transcribe itself (for YouTube, ctxt fetches a video's captions when it has them; otherwise an engine supplies the transcript only when the collection's settings permit it), and grounded question answering across many sources with citations, which ctxt search does not do. Notebook engines (Google NotebookLM, open-notebook, SurfSense) take sources into a notebook, return source text, produce a per-source guide and answer questions with citations.

The engines differ in what they promise and what they leak. Every figure below says where it comes from: *measured* (a probe run on 2026-12-01 against the named release), *vendor* (a page published by the vendor), *upstream* (the documentation or source of the open-source project, read at the named tag) or *search* (a web search result, unverified).

- **notebooklm-py 0.8.6** (unofficial CLI over Google's undocumented web endpoints, MIT). Measured: every operation has `--json`; a failure prints a JSON envelope on stdout and exits 1 (exit 2 is a usage or internal error); cited text is verbatim with character offsets; no timestamps exist in any text it returns; there is no language option; `usage --json` reports five-hour and weekly percentages and per-action costs, not the plan tier, a source cap or a daily counter.
- **open-notebook 1.15.1** (self-hosted, MIT, REST). Measured: auth is one shared password sent as `Authorization: Bearer`; the API is unversioned (OpenAPI 3.1 is served, `info.version` is a constant); citations are tags the model writes into the answer text, with no offsets and no passage text.
- **Google's official NotebookLM Enterprise API (v1alpha)** has no ask and returns no source full text (upstream project docs), so it cannot serve cited Q&A.
- **SurfSense** was evaluated in ADR-036 and not adopted. Its repository reports that its company wound down on 2026-11-27 and that its REST and MCP stack moved to a `legacy` branch. It has not been probed.

Measurements overturned four assumptions made before probing, so the design below departs from them: an engine's usage report does not give its caps; a direct audio URL cannot be added to NotebookLM; neither engine returns timestamps; and a follow-up question does not keep citations dependable (see the table after the decision).

ctxt stays the system of record (ADR-076). An engine is a derivation service, not storage. Everything pulled from an engine is stored as text representations with provenance, so an engine or an account can vanish without knowledge loss.

---

## Decision

**ctxt gains a provider role, `notebook`, with one Go interface and three drivers. The coaching feature built on it is `coach`. Drivers are compiled in and chosen by config like the other provider roles. A hosted engine needs an explicit consent grant, private material never reaches one, and every engine call is guarded, redacted where it carries free text, and refused while the daemon is offline.**

### a. Names

| Thing | Name |
|---|---|
| Provider role | `notebook` (config `providers.notebook.backend`) |
| Coaching feature | `coach` |
| Drivers | `notebooklm`, `open-notebook`, `surfsense` (conditional) |
| Test backend | `stub` (tests only; its output is never stored as knowledge) |
| Backend value `auto` | resolves to `open-notebook` when it is configured, ready and its computed `Hosted` is false; otherwise "unavailable". Never to `notebooklm` |

The self-hosted engine is open-notebook. The hosted engine is Google NotebookLM through the owner's own Google account, signed in by a human (section e).

### b. The role: interface, errors, capabilities, source kinds

The role lives in `internal/providers` beside the other roles and is reached through the factory, with the exec seam (`WithCommandRunner`) for the CLI driver. It is not an adapter in the ADR-065 sense and not a plugin (ADR-078).

```go
type NotebookProvider interface {
    Name() string
    Capabilities(ctx context.Context) (NotebookCaps, error) // Hosted is computed here
    Ready(ctx context.Context) error // nil = usable now; typed error otherwise
    EnsureNotebook(ctx context.Context, key, title string) (NotebookRef, error)
    DeleteNotebook(ctx context.Context, nb NotebookRef) error
    AddSource(ctx context.Context, nb NotebookRef, in SourceInput) (SourceRef, error)
    ListSources(ctx context.Context, nb NotebookRef) ([]SourceInfo, error)
    SourceStatus(ctx context.Context, nb NotebookRef, s SourceRef) (SourceState, error)
    SourceText(ctx context.Context, nb NotebookRef, s SourceRef) (SourceText, error)
    SourceGuide(ctx context.Context, nb NotebookRef, s SourceRef) (SourceGuide, error)
    Ask(ctx context.Context, nb NotebookRef, in AskInput) (Answer, error)
    DeleteSource(ctx context.Context, nb NotebookRef, s SourceRef) error
}

type SourceKind string // youtube, web, text, audio-blob, pdf, epub, docx, pptx, video-blob

type SourceInput struct {
    Kind  SourceKind
    URL   string        // youtube, web
    Text  string        // text
    Blob  io.Reader     // *-blob, pdf, epub, docx, pptx (read from the blob store)
    Name  string; Size int64; ContentType string
    Title string
    Class EgressClass   // required; section f.2
}

type AskInput struct {
    Question string
    Class    EgressClass // required; section f.2
    Sources  []SourceRef // empty = whole notebook; otherwise the subset to answer from
}

type Answer struct{ Text string; Citations []Citation }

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

**Reason codes** on a failed source, only those an engine was seen or documented to return; anything else is `unknown`. Measured: `too_large` (open-notebook answers 413 above its upload cap), `fetch_failed` (open-notebook reported "YouTube blocked or failed" for one video while another completed), `unsupported_kind` (open-notebook answered 400 to a non-http URL), `unconfirmed` (NotebookLM `UNCONFIRMED_WRITE` and its ghost row). Upstream docs, not measured: `copy_protected` (Google's support pages say a copy-protected PDF fails to import). NotebookLM failed rows carry no reason, so they are `unknown` unless one of the measured shapes matches. A YouTube source an engine cannot fetch has no fallback beyond the captions of section d, because ctxt downloads no YouTube media.

**Typed errors.** Drivers map engine failures onto these; callers match with `errors.Is` and `errors.As`.

| Error | Meaning and mapping |
|---|---|
| `ErrAuthExpired` | NotebookLM `AUTH_REQUIRED`, `AUTH_ERROR` (measured, exit 1); open-notebook 401. Carries the one command the user runs (section e) |
| `ErrRateLimited` | NotebookLM `RATE_LIMITED` with `retry_after` (upstream docs; not triggerable in the probe) |
| `ErrQuotaExhausted` | `usage` reports the window exhausted or an action without sufficient quota. Carries the reset time |
| `ErrNotFound` | `NOT_FOUND`; open-notebook 404 |
| `ErrUnconfirmedWrite` | NotebookLM `UNCONFIRMED_WRITE` (`commit_state: unknown`, `recovery_action: inspect_and_reconcile`). The write may or may not have landed; the caller lists sources before any retry. A blind retry is a defect |
| `ErrNotebookLimit` | NotebookLM `NOTEBOOK_LIMIT` (upstream docs): the account's notebook count, not a source cap |
| `ErrCapReached` | The source cap per notebook (declared, or open-notebook 413 on size) |
| `ErrUnsupportedKind` | the driver does not advertise the kind, or the ask subset |
| `ErrEgressRefused` | the guard refused the call (class, grant, offline); never reaches the engine |
| `ErrUnavailable` | engine unreachable, breaker open, or session not ready |

**Capability flags.**

```go
type NotebookCaps struct {
    Hosted                bool         // computed, never a constant; see f.1
    SourceKinds           []SourceKind // only kinds a probe has verified for this driver
    MaxNotebooks          int          // 0 = no documented cap
    MaxSourcesPerNotebook int          // 0 = no documented cap
    MaxSourceWords        int
    MaxSourceBytes        int64
    DailyAdds, DailyAsks  int          // 0 = no documented cap
    Citations             Granularity  // none | item | passage: the most the engine can return
    Guide, Timestamps, LanguageHint, AskSubset bool
}
```

| Flag | `notebooklm` | `open-notebook` |
|---|---|---|
| Hosted | true | computed (f.1) |
| SourceKinds | youtube, web, text, audio-blob | youtube, web, text, audio-blob |
| MaxNotebooks | 100 on `standard` | 0 (none seen) |
| MaxSourcesPerNotebook | 50 on `standard` | 0 (none seen) |
| MaxSourceWords / Bytes | 500000 / 200 MB | 0 / 100 MB |
| DailyAdds / DailyAsks | 0 / 50 on `standard` | 0 / 0 |
| Citations | passage | item |
| Guide, Timestamps, LanguageHint | true, false, false | true (insights), false, false |
| AskSubset | true | false |

Provenance of each figure. Tier limits (notebooks 100/200/500/500/500, sources 50/100/300/500/600, chats per day 50/200/500/2,500/5,000 for Standard, Plus, Pro, Ultra 20 TB, Ultra 30 TB) are vendor figures: Google's consumer limits page as reproduced in the upstream project's documentation at the 0.8.6 tag (`docs/quota-limits.md`), captured 2026-07-09; the probe's own notes list only the Standard tier; Google heads that table "subject to change". The 500,000-word per-source figure is Google's Enterprise limit (vendor); the notebooklm-py documentation reports that an account's settings vector carries a figure of about 500,000 and the probe did not read it. The 200 MB upload figure is a search result. open-notebook's 100 MB cap is the measured default of its upload setting (413 above it), set by its operator; no word cap and no source cap per notebook was seen (measured, not exhaustive). Measured: neither engine returns timestamps or takes a language option; NotebookLM answered a French question about an English source in French; open-notebook was not tested for that.

`audio-url` is not a kind: NotebookLM rejects a direct `.mp3` URL (measured: exit 1, `UNCONFIRMED_WRITE`) and leaves a ghost row whose title equals the URL, so ctxt downloads an enclosure, keeps it in the blob store and uploads it.

`AskSubset` is true for NotebookLM (measured: an ask scoped with `-s` to two sources cited only those). open-notebook's ask endpoint takes notebook ids only; a subset would have to go through its notebook chat route, which puts the full text of the chosen sources in the model's context, with different semantics and limits that no probe measured. Until one does, the driver returns `ErrUnsupportedKind` for a subset.

**Source readiness.** A source is `ready` only when its text is complete. NotebookLM: `source wait` exit 0 (exit 2 is a recoverable timeout, state `processing`). open-notebook: `completed` is not enough, because embedding and insights land afterwards (measured); the driver reports `ready` only when `embedded_chunks` is above zero. A source that is not `ready` never yields stored text, so an empty transcript is never stored while an engine is still working.

**Interface additions assessed against twelve media** (video lectures and talks, papers, books, course material, newsletters, meetings, articles, calls and others):

| Addition | Now or later | Reason |
|---|---|---|
| Kinds `epub`, `docx`, `pptx`, `video-blob` in the enum | Now | A string value. No driver advertises them: Google's EPUB support is reported with conflicting claims and open-notebook's is unverified, so each needs a probe first |
| Failure reason codes on `SourceState` | Now | Four measured failure shapes exist; callers need them to choose a fallback |
| Source subset on `AskInput` | Now | Mixed notebooks (talks plus slides) need it; see `AskSubset` |
| `Class` on both inputs | Now | Section f.2 |
| Page and timestamp fields on `Citation`, `page` granularity | Later | No engine returned either (NotebookLM cites characters; PDF page citation is unverified). ctxt maps a character offset to a time itself, through the section timestamps of its own transcript |
| Per-kind caps for the new kinds | Later | No measurement exists |

**Sharding.** One notebook holds at most `MaxSourcesPerNotebook` sources and an account holds at most `MaxNotebooks` notebooks: a 861-video channel needs 18 notebooks at 50 sources each, so the notebook cap binds before the source cap does on a large catalogue. `EnsureNotebook` takes a key `<medium>:<collection id>:<n>` (`n` is the shard). The driver writes the key into the notebook title so a lost mapping can be rebuilt from the engine's list.

### c. Engines and why

- **`notebooklm` goes through the notebooklm-py CLI**, pinned exactly (0.8.6; no release younger than 14 days). The official API has no ask and no source text. The CLI is used rather than the Python API because every operation has `--json` and the exit contract, and a Go process that shells out needs no Python import. Accepted risk: the endpoints are unofficial and undocumented; the upstream stability document warns they may break without notice, the upstream issue history suggests breakage about monthly (not measured here), and Google can restrict an account that uses them. The upstream source reports the service as renamed "Gemini Notebook" in July 2026 on the same wire protocol. Mitigations: the exact pin; the driver parses only the `--json` envelopes; the CLI quirks (ghost rows, `--title` not kept for uploads, `type: unknown` on upload add) live in one file; a conformance suite replays recorded exec output; a version mismatch makes `Ready` fail.
- **`open-notebook` is the self-hosted engine.** Its API has no version, so the image tag is pinned exactly (1.15.1 was probed), the conformance suite compares against a recorded OpenAPI document, and a changed `/api/config` version is a doctor warning. Its speech-to-text is a Whisper server at about half realtime on CPU, and one ask took 179 s with a 4B local model (both measured on a loaded host), so ask deadlines are per driver: 5 minutes self-hosted, 2 minutes hosted against a measured 12 to 30 s. These are defaults, not limits.
- **`surfsense` stays a reserved name.** ADR-036 declined it as a dependency, component or architectural basis. An optional driver that talks HTTP to a service the user runs adopts it as none of those, so ADR-036 stands. The driver is conditional and lowest priority: written only if a probe finds a usable API, dropped otherwise.
- **Self-hosted order:** `open-notebook`, then `surfsense` if it passes its probe.

### d. Transcript source

Choice: let the engine transcribe, or transcribe locally and give the engine ctxt's own transcript as a `text` source.

| | Local transcript as text source | Engine transcribes the audio |
|---|---|---|
| Offsets | Match ctxt's stored text exactly (NotebookLM offsets matched pasted text exactly apart from newlines, which cited text drops; measured) | Match the engine's text, which ctxt would store; audio offsets were exact over 143k characters (measured) |
| Timestamps | Kept: ctxt's transcript carries `start_ms`/`end_ms` (ADR-076) | None: neither engine returns any (measured) |
| Audio leaves the machine | Never | Uploaded (measured: 86 MB, 2h53m ready in 93 s on NotebookLM) |
| Duplicate work | None on a self-hosted engine | A self-hosted engine runs Whisper again |
| Cost | Local transcription time (measured: about 0.5x realtime for whisper-small on a loaded CPU host) | Engine time |

**Decision.** For RSS audio the default is `local` for both engines: ctxt transcribes through its `transcription` role, stores the transcript representation (ADR-076) and adds that text as a `text` source. A per-feed override `transcript: engine` hands the engine the audio instead (the setting values are listed under YouTube below). It is allowed only for an engine whose caps list `audio-blob`, only with the audio-upload grant when the engine is hosted (section f.3), and the text pulled back is stored without timestamps. If `local` is requested and no local transcription backend is available, that is a configuration error; it never falls back to the engine silently (ADR-076 section 0).

YouTube (owner decision, 2026-12-01): ctxt never downloads YouTube media. A video's transcript comes first from its captions, fetched with yt-dlp (`--skip-download --write-subs --write-auto-subs`). Measured 2026-12-01 with yt-dlp 2026.11.23: a three-hour interview's English captions arrived in 5 s as WebVTT with cue times, and no media file was written. With no engine configured this is also the whole transcript path.

- **Track choice.** A publisher-uploaded track is preferred over an automatic one. The language is the collection's (or its feed's) language when set, else the video's original language. An auto-translated track is never used.
- **Storage.** Cue times become `start_ms` and `end_ms`. The transcript is stored with `origin: sidecar`, the value ADR-076 already defines for imported subtitles: a caption file is a subtitle sidecar. Parsing WebVTT is the subtitle-sidecar import ADR-076 describes. That import is planned and **not yet on the development branch**, so the captions path depends on it, and this ADR adds no second parser. The caption text is then added to an engine as a `text` source like any local transcript.
- **No captions.** The video is never sent to an engine silently. The collection's `transcript` setting takes `local` (default), `engine`, and for YouTube collections `local_or_engine`. Under `local`, a video with no captions is stored with its metadata and the no-transcript state, with the reason `no captions`. Under `local_or_engine` the engine fetches the transcript from the URL when there are no captions; under `engine` it does so even when captions exist. In both, a hosted engine also needs the hosted-use grant; if it is missing, or the daemon is offline (URL kinds are refused offline), the episode is stored with the no-transcript state and the reason (`no hosted-use grant` or `offline`). An engine-fetched transcript has no time-coded sections.
- A video the engine cannot fetch fails with the reason the engine gives (`fetch_failed` or `unknown`) and stays unprocessed.

### e. Authentication for the hosted engine

- **A human seeds the session.** notebooklm-py 0.8.6 documents no password path (measured). The user runs `notebooklm login` on the host that runs the daemon, into a **dedicated profile** (`--profile`) that nothing else uses. The driver never signs in and never asks for a password.
- **What the profile holds.** The profile directory holds Google session cookies valid for the whole Google account (the probe's `auth check` listed `SID`, `__Secure-1PSID` and `__Secure-3PSID` among 26 cookie names, across `google.com` and `accounts.google.com`). That is the same exposure the master-token path would add, so the honest statement is: ctxt's code never reads or stores these cookies, but the CLI's profile on the daemon host does, readable by that OS user. Protect it as an account credential.
- **Exclusive use.** The engine uses the profile exclusively, and importing browser cookies into it (`login --browser-cookies`) is forbidden: shared cookies let the browser and the daemon supersede each other, and upstream docs say a competing client can supersede a snapshot within about 10 minutes and kill it within about 30 (not measured; the probe used the default profile only). A separate `login` for a browser is safe because it holds different cookies.
- **Session lifetime.** The cookie file showed an expiry about a year out (measured), but upstream docs say not to use cookie expiry as a health check; there is no fixed lifetime.
- **Headless re-auth.** At tag v0.8.6, upstream has an opt-in layer that drives a headless browser against the persistent browser profile to re-mint cookies when the stored ones are dead. It fires only with `NOTEBOOKLM_HEADLESS_REAUTH=1` in the environment or `auth refresh --allow-headless`, needs Playwright, and upstream calls the browser profile an account-equivalent credential for local unattended use only. The probe's doctor output showed it "ready" but disabled. ctxt does not enable it and passes neither the variable nor the flag; an operator who sets the variable on the daemon accepts that exposure. `Ready` is unaffected.
- **Ready** means `auth check --test --json` exits 0 and `checks.token_fetch` is true (measured: a missing session exits 1 with `token_fetch: null`; a dead one exits 1 with `token_fetch: false`). It also requires the installed CLI version to equal the pin.
- **Who keeps it alive.** Options: the user schedules `auth refresh` (upstream recommends cron or launchd for an idle profile); the daemon runs it; nobody. The daemon is chosen, because it is then the only consumer of the profile and a refresh honours the grant, offline and breaker rules. A refresh does not prevent competition; only exclusive use does. It runs only while `notebooklm` is the configured backend, every 10 minutes by default, a value taken from the 10-minute competition figure above and not measured. `Ready` is checked before each batch of work and cached for one minute. **Decision needs owner confirmation:** daemon-owned refresh versus a user scheduler, and the 10-minute default.
- **Expired session.** `ErrAuthExpired` sets an **auth latch** in the driver. Only a passing `Ready` clears it; a timer does not. While it is set every hosted call returns `ErrAuthExpired` with the command to run (`notebooklm login` with the profile). The failed work stays queued; nothing is recorded as a skip. A breaker is not used for this: kit's circuit returns to half-open after its delay (default 30 s), which would resume calls against a dead session.
- **Master-token path: not supported.** `login --master-token` also needs a human sign-in and yields a durable, full-account token. ctxt neither sets it up nor documents it and depends on nothing it provides.
- **open-notebook auth** is the shared password, read from the secret store under `OPEN_NOTEBOOK_PASSWORD`, then the environment, as the hosted API keys of the other roles are. `/health`, `/docs` and `/openapi.json` need none (measured). With the password unset the server runs with auth off (upstream docs say it logs nothing); doctor warns when the endpoint is not loopback and the server reports no auth.

### f. Egress, privacy and redaction

1. **Hosted is computed.** `Hosted` is not a constant. `notebooklm` is hosted. `open-notebook` is hosted unless every model endpoint it is configured with (chat, embedding, speech-to-text and insight models) is local: provider `ollama`, or an OpenAI-compatible base URL whose host is loopback, a private-range address, `host.docker.internal`, or in the operator's `local_hosts` list. Any named cloud provider, and any model whose endpoint cannot be read, counts as hosted. The driver reads that configuration through the engine's REST API in `Capabilities` (endpoint names to be confirmed in the driver work; the probe configured only a local Ollama and a local Whisper server). `auto` and every rule below follow the computed value, so an open-notebook pointed at a cloud model is a hosted engine.
2. **One egress class.** There is no egress gateway and no data class in ctxt or kit, so this ADR defines one: `EgressClass` has two values, `public` and `private`, and is required on `SourceInput` and `AskInput`; the zero value is `private`. A function `EgressClassOf(object)` is the single place a class is derived. An object is `public` only if it entered through a public feed or a public URL path (feed sync or an unauthenticated URL fetch; not authenticated fetches, capture, ambient, meetings, imports, email or local files) **and** carries no ADR-080 content class (`objects.classes` empty). Everything else, and anything unclassified, is `private`. A collection's class is the highest class of its items. The guard decorator is the one place the class is enforced: it wraps every driver, refuses a `private` input for a hosted engine, and requires the grants of f.3. Drivers also refuse as defence in depth, but they do not decide.
   **Questions.** A question typed by the user in a request is `public` once redacted: the user chose to send it. A question a program composes from other material (a `coach` question built from notes) takes the highest class of the objects it was built from, so one built from private notes is `private` and a hosted engine refuses it. A hosted engine receives only a `public` question over `public` sources. **Decision needs owner confirmation:** treating a user-typed question as always sendable; the options are always sendable (chosen), sendable after a per-ask confirmation on hosted engines, or sendable only when composed material is public.
3. **Grants, not config alone.** Config names the backend (`providers.notebook.backend: notebooklm`); kit `core/consent` authorises it. Two capabilities: `ctxt.notebook.hosted_use` (subject: the driver) and `ctxt.notebook.audio_upload` (subject: a feed collection id). The user records a grant on the daemon host with `dpkms consent grant <capability> [--subject <s>] [--until <date>]` (`Decide`, source `flag`, duration `always` or `until`), withdraws it with `dpkms consent revoke <capability> [--subject <s>]`, and lists grants with `dpkms consent list`. These are daemon-side verbs, like `dpkms entitlement`, because grants live with the daemon and `ctxt` is an API-only client (ADR-077) with no route that records them; the daemon re-reads the grant store on every `Use`, so a change applies at once. The guard calls `Use` before every hosted call and before every audio upload; `Use` is audited and fails closed, so no grant means `ErrEgressRefused` naming the exact `dpkms consent grant` command to run, and `Revoke` withdraws. Grants live in the daemon host's state directory (`<XDG_STATE_HOME>/<tool>/consent/`), not in the store, so a store backup does not carry them. Deleting engine copies needs no grant (it sends no content). `auto` never selects a hosted engine, so it needs none.
4. **Audio.** Only public-feed audio is uploaded to a hosted engine, and only with the audio-upload grant of the audio's own feed collection (part 2, section j). A local transcript added as text needs the hosted-use grant only.
5. **Self-hosted does not mean no third party.** open-notebook's default web fetch appears to go through a third-party reader service: a fetched page came back in that service's format (`URL Source:` / `Markdown Content:`); egress was not confirmed in its logs (measured, unconfirmed). Options: the operator blocks egress from the engine's network; change the engine's fetch setting; forbid URL kinds for private material. Chosen: **forbid, on every engine.** A private source is sent only as `text`, which ctxt extracted itself; the driver refuses `youtube`, `web` and every file kind for it, because a URL or a file lets the engine choose how to fetch or parse it. Private file kinds become allowed per driver only after a probe shows the engine parses them locally. Because ctxt has no EPUB extractor, a private EPUB book reaches no engine in this version. Operators should still block egress from the engine; that is hardening, not the guarantee.
6. **Offline is a daemon state.** kit's `--offline` is a per-process marker (`netpolicy.WithOffline`, read by `IsOffline`). It is set on `dpkms --offline`, not carried across the API, so `ctxt --offline` cannot stop a running daemon's engine calls or its session refresh. The notebook role reads the marker from the context of the daemon's own jobs (that jobs derive their context from the command context is to be verified in the guard work; today the mark is set on the command context). When offline: HTTP clients use `netpolicy.Guard`; the `notebooklm` driver checks `IsOffline` before each CLI call, refresh included, because the guard cannot see a subprocess and `RunCommand` does not check; and **URL source kinds are refused on every engine, including a loopback one**, since the engine itself would fetch the URL from the network. Loopback stays reachable (kit's definition), so a local open-notebook still takes text. Remaining gap: no per-request offline across the API, and no exec-level guard in kit; stopping a running daemon means restarting it with `--offline` or revoking the grant.
7. **Redaction of outbound free text.** The question is the only free text ctxt writes to an engine; it is redacted with kit `core/redact`. Redaction removes secrets and PII, not private content; privacy of content is f.2. Configurable presets are not on next, so the rule set is the embedded kit policy (the vendored gitleaks secret rules and allowlists plus the Presidio PII pack), built with `redact.NewEmbedded` and `SetReplacement(redact.Tag)`. The narrower hand list of ambient capture is not used. When presets land this role takes the strictest for a hosted engine and the default for a self-hosted one. Source text is not redacted: it is public by class, and redaction would break offset identity with the stored text.
8. **No credentials in logs.** `RunCommand` copies a tool's stderr into its error text (`shellutil.go`), and NotebookLM's stderr carries a cookie-binding warning, so the driver does not use `RunCommand` as is. It has its own runner, with the same `CommandRunner` signature as the exec seam: it starts the CLI, keeps stdout (the `--json` envelope) and the exit code, matches known stderr markers, then discards stderr and never places it in an error. When the context carries a runner installed with `WithCommandRunner`, the driver calls that runner instead and applies the same stderr handling to what it returns, so recorded-exec tests and the stub replace the process and not the scrubbing. The open-notebook authorization header is never logged.

### Waiting work: where it is recorded and what resumes it

Work that cannot run now (quota exhausted, session dead, engine unreachable, daemon offline) is never dropped and never recorded as a skip. Jobs have retries and no delay field, so waiting is not a job retry.

- **Where.** A `notebook_sources` row (section j) is created when an episode is queued for a notebook, before any engine call. It carries `state`, `reason`, `retry_after` (nullable), `attempts` and `last_error`, so it survives restarts and is carried by a store backup.
- **State names.** An episode's engine status is `done`, `waiting`, `failed` or `refused`. `waiting` carries a reason: `quota_exhausted` (with the reset time in `retry_after`), `session_expired` (with the command to run), `engine_unreachable`, or `offline`. `refused` means the guard refused the call (a private class, or a missing grant) and needs user action. `failed` carries the engine's reason code (part 1) or `configuration` (for example `transcript: local` with no local transcription backend, which is a configuration error and never falls back to an engine).
- **What the user sees.** `ctxt feed episodes <show>` lists each episode with its state and reason, and doctor shows the count of waiting rows by reason with the age of the oldest.
- **What re-enqueues.** A sweep job, the same one that drains queued deletions (section l), selects `waiting` rows whose `retry_after` is empty or past and enqueues a fresh job for each, serial per notebook. It runs at daemon start, when `Ready` passes after having failed, when a grant is recorded, when the daemon is restarted out of offline, at the earliest `retry_after` of any waiting row, and hourly while rows wait. `engine_unreachable` backs off by `attempts`: the next try is no sooner than 2^attempts minutes, capped at one hour. A `refused` row waits for the user and is picked up by the sweep when a grant is recorded.

### g. Legal note

Only public-feed audio is ever uploaded to a hosted engine. yt-dlp is used for two things only: listing a channel or playlist, and fetching a video's captions; YouTube media (audio or video) is never downloaded. Captions are the publisher's or YouTube's text for a public video, stored locally like any fetched public page. notebooklm-py drives unofficial, undocumented Google endpoints; use of them, and any consequence for the account, is the user's own risk. open-notebook and SurfSense run on infrastructure the user controls.

### h. Libraries built on

The shared library is `hop.top/kit` at the version in go.mod (v0.5.0-beta.17), with `hop.top/cite` v0.1.1 and `hop.top/xrr` v0.1.0-alpha.5. Every statement below was checked against that source.

| Package | Used for | Not covered |
|---|---|---|
| `core/breaker` | One breaker per backend, built once per process (`breaker.New` panics on a duplicate name, and the provider factory is copied by `WithConfig` and `WithContext`, so it must not construct one): `WithCircuit` (outage cut-off), `OnTrip(Halt)`, `Allow` and `Record`. Not used elsewhere in ctxt outside tests: `internal/lateral/adapters/breaker` is never constructed, and the only `breaker.New` calls are in two test files | Serial adds: `MaxConcurrent(1)` is a bulkhead that `Allow` runs against a no-op, so its permit is released before the call and it does not serialise. A per-notebook mutex in the guard serialises adds. Auth expiry: see section e (latch, not trip). Daily caps: `MaxPerInterval` is a bursty window limiter, in memory, reset on restart and not a calendar day; `MaxOps` counts until `Reset()`. **Gap, proposed owner: kit `core/breaker`** (a persistable, windowed count). Until then `DailyAsks` is advisory and the enforced brake is the engine's quota report and `RATE_LIMITED`. `Timeout` applies only through `Executor()`, so call deadlines come from the context |
| `core/redact` | Outbound question text (f.7): `NewEmbedded`, `SetReplacement(redact.Tag)`, `Apply`; `Stats` for a redaction count | Presets and per-source enable and disable are ctxt's redaction work |
| `core/netpolicy` | Offline marker and `Guard` on HTTP clients, `IsOffline`, `ErrOffline`; `WithAllowHosts` can pin the open-notebook client to its configured host | Subprocesses: a CLI call is invisible to it, and so are the engine's own fetches. **Gap, proposed owner: kit `core/netpolicy`** (an exec-level guard); until then the driver checks `IsOffline` itself |
| `core/consent` | The hosted-use and audio-upload opt-ins (f.3): `OpenGrants`, `Decide`, `Use`, `Revoke`, `Check`, with the audit log `OpenGrants` writes | The data class (f.2) is ctxt's, not consent's; grants are per host, outside the store |
| `storage/secret` | `secret.Store.Get` for `OPEN_NOTEBOOK_PASSWORD`, as the other provider keys | Google credentials: ctxt code holds none; the CLI's profile does (section e) |
| `storage/blob` | Not used for originals: ctxt's own `storage.BlobStore` owns them (ADR-076 section 3) and the driver reads the enclosure through it | A subprocess needs a file path: the CLI driver stages the blob in a 0700 temporary directory and removes it after the source is ready (standard library, not a library gap) |
| `runtime/provenance` | `Synthesized[T]` (tier `inferred`) around the `Answer` in CLI and API output, so a reader sees a model-written value | Stored nodes keep the ADR-076 keys; kit's record is an output envelope, not a node schema |
| `hop.top/cite` | Citation URI identity and parsing (`cite/scheme`), as ctxt already does | Resolving engine citations into passages is ctxt logic |
| `hop.top/xrr` | Cassettes for the CLI driver (`adapters/exec`) and the REST driver (`adapters/http`) | Not applicable to live probes |

Not used and why: `storage/httpcache` (ETag handling is a non-goal here; feeds already store `etag`), `runtime/job` (ADR-007's outbox is the job path).

### Citations: what a stored citation may claim

The driver reports `Citations` as the most the engine can return. What ctxt stores and shows is never above what it verified.

- **passage.** The engine's cited text must occur **exactly once** in the stored text of that source, after newline normalisation. If it occurs more than once, the engine's offsets break the tie: the occurrence that overlaps the reported offsets, accepted only for kinds whose offsets were measured to index the text (audio and pasted text). If still ambiguous, the citation is `item`. Offsets alone are never trusted: NotebookLM web-page offsets landed in a sidebar and did not index its own fulltext (measured).
- **Stored text, per kind.** For `text` sources: the exact string ctxt sent. For `audio-blob`, `youtube` and `web` sources: the text pulled back with `SourceText` and stored. For a web page that is the engine's rendition (103,642 characters including navigation, measured), so a match proves presence in the engine's text, not in the page as ctxt captured it.
- **What the check proves.** Only that the cited text is in the stored text. When the transcript is ctxt's own, that ties a quotation to text ctxt holds. When the transcript came from the engine, the check is circular: it shows the engine quoted its own text, not that the audio says it, and transcript accuracy (the sample was machine-made with errors) is unchecked.
- **item** (all of open-notebook, and any NotebookLM citation that fails the check): the engine's answer points at this source. The wording is "the engine pointed to this source", never "the source says". open-notebook's tags (`[source:<id>]`, `[source_insight:<id>]`, `[document_id:<id>]`) are written by the model; it tagged sources it called unrelated (measured). `SourceReliable` is true only when the id resolves to a real source in the notebook, and even then the tag is a pointer, not proof.
- **none**: no citation is shown.

An empty `Citations` list is normal: a NotebookLM follow-up that only rephrases returned none (measured). That is why every ask is independent. Storage is section i.

---

## What the measurements overturned

| Assumed before probing | Measured |
|---|---|
| Caps come from the engine's `usage` report | `usage` has no tier, source cap or daily counter. Caps are declared (below) |
| A direct audio URL can be added | NotebookLM rejects it and leaves a ghost row; `audio-url` is not a kind |
| An engine can supply timestamps | None in either engine; time-coded sections come from local transcription or from captions, never from an engine |
| open-notebook 1.16 with an optional password | 1.15.1 probed (1.16.0 was two days old); one shared password; auth off when unset |
| Collapsed source ids need title matching | Not reproduced on 0.8.6; `SourceReliable` stays as a guard, title matching is dropped |
| Citation offsets index the stored text | True for audio and pasted text (newlines aside); false for web pages |
| Follow-up turns keep citations | A rephrasing follow-up returns no references; each ask is independent |

## Open choices settled here

- **Caps for the hosted engine.** Options: read the account tier through the Python API (not used: outside the CLI contract); discover by failure (over-limit behaviour is unmeasured: reject or truncate); a user-declared tier. Chosen: the user declares `providers.notebook.notebooklm.tier` (`standard` default, `plus`, `pro`, `ultra20`, `ultra30`) with per-cap overrides. `standard` is the fail-safe default: ctxt shards sooner rather than later. The numbers are vendor figures with the provenance above, declarations and not measurements; the probe account's tier was never confirmed. The live brake is `usage`: an exhausted window or an action without quota is `ErrQuotaExhausted`.

## Consequences

- One interface fits three engines and the adopted media. Later media add kinds and caps, not methods.
- Hosted use is explicit, grant-gated, public-only, and audio is per feed. A private book can use only a self-hosted engine whose models are all local, and in this version only as ctxt-extracted text.
- ctxt needs a local transcription backend for the default transcript path. A three-hour episode costs local transcription time instead of a 93 s upload.
- A YouTube episode has time-coded sections when it has captions; one transcribed only by an engine has none.
- Hosted work depends on a human-seeded session and an unofficial CLI. A dead session pauses hosted work and asks for one command; it never loses queued work. The CLI's profile on the daemon host is an account credential.
- Daily caps are advisory until kit gains a persistable windowed count; subprocess offline enforcement is a driver check until kit covers it; a running daemon cannot be made offline by a client flag.
- Citations at item granularity are shown honestly weak.

## Alternatives considered

- **Google's official Enterprise API for the hosted driver.** No ask and no source text.
- **notebooklm-py's Python API.** It exposes the account tier, but needs a Python runtime inside the daemon and sits outside the CLI's `--json` and exit-code contract.
- **Master-token refresh to keep the session alive.** A durable full-account token for a convenience; refused.
- **Engine transcribes by default.** Loses timestamps, uploads audio, and repeats Whisper work on a self-hosted engine.
- **Config alone as the hosted opt-in.** Unaudited and unrevocable; consent grants give both.
- **Borrowing a data class from a gateway.** None exists; one two-valued class is defined here.
- **SurfSense as the self-hosted engine.** ADR-036 declined it, its project winds down, and it has no probe.
- **Adopting the ADR-065 adapter substrate.** It models one backend per protocol slot with fetch and serve semantics; a notebook driver is a request and response provider chosen by config, as the factory already does for other roles.
- **An installed pipeline step or plugin per engine.** ADR-078 rules out plugins, and drivers need the guard and the factory.
- **Forbid only URL kinds for private material, trusting file parsing.** Unverified for open-notebook; deferred behind a probe.

---

## Part 2: storage, collections, identity, lifecycle, re-derive, language, coach

Part 2 builds on code that is on the development branch (erasure, holds, expiry, tombstones, `doclang`) and on two pieces that are not yet on the development branch: **ADR-087** (Proposed) and the **claim work** it describes (the `claim` node, `Claim.Verify`, claim links). Each dependency on them is named where it arises.

### i. Answer and citation storage

On next, an object graph has node types `section`, `tag`, `entity_mention`, `decision`, `task`, `summary`, `code_block`, `open_question`, `artifact`, and its in-graph edges are `contains`, `references`, `resolves_to`, `derives_from`. A citation points from an answer to another object (the episode), so under every option it is a row of the `edges` table (ADR-049), with `from_type`, `from_id`, `to_type`, `to_id`, `edge_type` and JSON metadata. Link types `supports` and `supported-by` already exist in `internal/graph/linktypes.go`.

Facts the options turn on. `Claim.Verify` checks a claim's quote against the **claim's own object**; for an answer claim that object holds the engine's own sentence, so the check always passes and proves nothing about a source. The cited passage lives in the edge, so **both options need new passage-check code** (found in the episode text at the recorded offsets, with the part 1 rules). ADR-087 stores no answers as claims: its `compose` renders each statement's quote "from the claim node", so an answer stored as claims and fed to that renderer would show the engine's sentence as the evidence, credited to the answer object. Claim nodes are read by the claim listing (which reports them as kind `fact`, source-verified), by `claim_index` and the linker, and by `text.long` and `text.short`, which run `entity_extractor` and `claim_extractor` over an object that goes through them.

| | (i) `answer` object, statements as `section` nodes, `cites` links | (ii) answer statements as `claim` nodes with `supported-by` links |
|---|---|---|
| Statement node | existing `section`, with `role: statement` | `claim` (not yet on the development branch) |
| Link | `cites` (inverse `cited-by`) in the edges table: one new pair in `linktypes.go` | `supported-by` / `supports`, which exist |
| Passage check | new code in the notebook package | new code; `Claim.Verify` is no help |
| Keeps engine sentences out of knowledge | Structurally: no claim node exists, so the claim listing, `claim_index`, the linker and consolidation cannot see them | Only by exclusion rules in five places (extractor, listing, index, linker, seeds), each keyed on a stamp |
| Renderer | A new reader of `cites` edges that produces ADR-087's *evidence entries*; ADR-087 stores no answer shape, so nothing duplicates | Reuses the claim renderer, with a special case so the quote is not the engine's sentence |
| Depends on work not yet on the development branch | None | The claim node, `ClaimOf`, `claim_index`, `ClaimEdgeStore` |

**Decision: (i).** Engine sentences never become source knowledge by construction, with no dependency on work not yet on the development branch. **Decision needs owner confirmation:** (i) versus (ii); (ii) is the choice if the owner wants answers to be claims, at the cost of waiting for the claim work and holding five exclusions.

**Guarantee, for answer, protocol and experiment objects.**

- A closed set `DerivedTypes = {answer, protocol, experiment}` is defined once in `internal/storage`. No pipeline selector accepts those types (a registry test asserts it); the objects are written by the service, so no pipeline signature exists and re-derive and `upgrade run` have nothing to select. They are excluded, through that one set, from consolidation seeds, from `find` and search by default (an explicit type filter or their own list verbs show them), and from every claim path, because they hold no claim nodes. A test fails if a retrieval entry point does not take the set.
- They are never embedded as knowledge: the embedding step skips `DerivedTypes`.

**Shape.**

- An answer is an object typed `answer`. `RawContent` is the answer text as the engine returned it. Metadata: `driver`, engine version, notebook refs, collection id, `asked_at`, `question`, `redactions` (count), the source subset, `lang`, `shards`. ADR-076's `provider` is the driver name.
- Each statement is a `section` node with `role: statement`, `span_start` and `span_end` (rune offsets in `RawContent`), `lang`. A statement is the answer span a citation applies to (NotebookLM gives answer start and end per reference), else the sentence carrying a marker, else an uncited sentence.
- A citation is an `edges` row `cites` from the statement node (`from_type: section`) to the episode object (`to_type: object`). Metadata: `state`, `quote_start`, `quote_end` (rune offsets into the source string of section m), `section_id` (the episode's section node containing the passage start, when sections exist), `quote_hash`, `text_hash`, `engine_source`, `number`. The answer also gets a `derives_from` edge to each episode it cites at `passage` or `item`; erasure follows it (section l).
- Visibility: an edge is visible only when both ends are (ADR-080). An answer belongs to the profile that asked.

| State | Stored as | Meaning |
|---|---|---|
| `passage` | edge `state: passage` | The cited text passed the part 1 rule. Rendered as a quotation cut from the stored text by code at the recorded offsets, never as the engine typed it |
| `item` | edge `state: item` | The engine pointed at this source; no passage verified. Rendered "the engine pointed to this source", with no quote |
| `unresolved` | no edge; statement metadata `unresolved: [{engine_source, number}]` | The engine's id matched no source of the notebook. Shown as "uncited" |
| `stale` | computed on read | The edge's `text_hash` differs from the hash of the episode's current source string (section m). The edge is not rewritten |

`item` becomes `passage` only through a ctxt-side check against stored text. Recovering a passage for an item-level engine (a vector-search match of the cited sentence) is a later extension, not decided here.

**Several shards, one answer.** A collection ask (section j) runs one engine ask per notebook shard and stores **one answer object**. Its `RawContent` is the per-shard answers in order, each under a heading line naming the shard by the date range of its episodes (or its number when no dates are known). Statements and citations are per shard. Nothing is deduplicated or synthesised across shards: that would need a model call. A shard whose ask fails or is not asked is listed under `shards` with its status and appears as one heading line "not asked: <reason>".

### j. Collections and feed settings

A notebook belongs to a **collection**, not to a feed. A feed is one kind of collection; a hand-picked set of episodes (later talks, papers, books) is another. An episode is one knowledge object whatever collections hold it.

Tables, in the store with migrations on both drivers, so a store backup carries them (the signed config bundle holds config files only; `dpkms backup` handles SQLite only today). Four tables:

| Table | Key columns |
|---|---|
| `collections` | `id`, `profile_id`, `kind` (`feed`, `selection`; an open, validated set), `name`, `medium`, `feed_id` (set for kind `feed`, unique), `settings` (JSON), timestamps |
| `collection_items` | `collection_id`, `object_id`, `item_key` (section k), `home` (bool), `position`, `added_at`; unique on `(collection_id, item_key)` |
| `collection_notebooks` | `collection_id`, `driver`, `shard`, `key` (`<medium>:<collection id>:<n>`), `notebook_ref`, `state` (`active`, `delete_pending`) |
| `notebook_sources` | `notebook` (row of the table above), `object_id`, `engine_source`, `text_hash` (the hash of what was added), `current_hash` (the object's current source-string hash, kept so a scan for out-of-date copies is one query), `state` (`done`, `waiting`, `failed`, `refused`), `reason`, `retry_after`, `attempts`, `last_error`, `added_at` |

`collections.profile_id` is the profile of the feed's objects: every lookup in section k is per profile. A feed row is unchanged; `feed add` creates its collection. `feed_items` stays the feed's record of what it has seen (guid dedup, `UNIQUE(feed_id, guid)`); `collection_items` is the authoritative membership of a collection, and for a feed collection both rows are written together by feed sync. **Decision needs owner confirmation:** two membership tables (chosen) versus replacing `feed_items` by `collection_items`, which touches feed dedup.

Settings keys: `pipeline` (override), `engine` (`none`, `auto`, or a driver), `transcript` (`local` default, `engine`, or for YouTube `local_or_engine`; section d), `shard_limit`. The audio-upload permission is **not** a setting: it is the consent grant of part 1, subject = the collection id.

**One episode in several collections.** The object is ingested once; `collection_items` links it to each collection, so another collection costs a row. **Which collection's settings apply** to an episode in several: the settings that shape the item itself (`pipeline`, `transcript`) are read from its **home** collection, the one whose feed ingested it (or the first selection that added it, when no feed did); other collections decide only whether and where to add it to their own notebook (`engine`, `shard_limit`). **Audio upload is read only from the home feed collection's grant**: a hand-picked set can never upload audio its feed did not allow. Each notebook needs its own engine source, because a source lives inside one notebook: adding the episode to a second collection's notebook is one `AddSource` of the stored transcript text, with no download and no transcription.

**Source cap and rollover.** Options: refuse past the cap (a long show stops being askable); evict the oldest engine source (safe, since ctxt is the system of record, but past episodes leave the engine); open a new shard. Chosen: **a new shard**, with the notebook-count cap of part 1 in mind (a hosted account runs out of notebooks before sources on a long catalogue). When a notebook holds `MaxSourcesPerNotebook` sources (or `shard_limit`), `EnsureNotebook` is called with key `n+1` and nothing is evicted; new items go to the newest shard. A collection ask runs one engine ask per shard, newest first, up to three, then states how many older shards were not asked (at 50 asks a day, three shards allow about sixteen questions). **Decision needs owner confirmation:** shards with a fan-out of three (options: one shard, three, all) versus eviction.

**Backfill does not fill an engine.** A back-catalogue listing adds items to a feed collection as objects. An item reaches an engine notebook only when it is new since the subscription or explicitly selected. **Decision needs owner confirmation:** this default (alternative: fill up to the source cap on subscribe).

### k. Item identity for YouTube and podcasts

Measured: the Atom feed returns the newest 15 entries only, guid `yt:video:<id>`; a bounded `yt-dlp --flat-playlist` listing returns bare ids and URLs, no upload dates (about 0.8 s for five entries, 8 s for 861); feed dedup is `UNIQUE(feed_id, guid)`; the lateral identity-key helper lower-cases every segment, and video ids are case-sensitive, so it must not build these keys.

- **Feed guid is `yt:video:<id>`, case preserved, whichever path produced the item.** The listing path emits exactly that string.
- **Object `source_key` is `youtube:<id>`**, case preserved; the CLI already documents `youtube:<id>`. For an RSS episode, which has no source key, the key is `rss:` plus the first 32 hex characters of SHA-256 over the feed URL, a newline and the item guid. With keys on both, tombstones and erasure by source key reach podcasts.
- **The index is per profile.** The unique index on `source_key` is on `(source_key, profile_id)` (SQLite migration 055; PostgreSQL likewise), and the worker looks the key up only after the pipeline has run (`updateBySourceKey`), where a repeat counts as an update. So "same video, no second download or pipeline run" needs a new lookup before anything is enqueued.
- **The lookup.** `item_deduplicator` already holds the feed item store; it gains an object lookup (`Objects().GetBySourceKey`, with the collection's `profile_id`). An item whose key already names an object leaves `feed_items_new` and joins a `feed_items_known` list; feed sync writes its `feed_items` row pointing at the existing object, adds the `collection_items` row, and enqueues nothing. Unknown items continue to the enqueuer, whose `fanOutItem` gains a `SourceKey` field so the job carries the key to the worker.
- **One-off add.** A watch, `youtu.be`, shorts or embed URL is reduced to the 11-character id and submitted with `source_key: youtube:<id>`.
- **Dates.** A flat listing carries none. `published` stays empty until an Atom entry or a per-video fetch supplies it; nothing derives it from list order. Dedup skips a known guid, so a later Atom entry does not fill the date by itself (a later enhancement). The Atom parser drops `media:description`, so content is empty; mapping it is required for useful show notes.
- **Gap, proposed owner: the lateral strategies' identity-key package.** Its `normalize` lower-cases ids, which can merge distinct video ids. This ADR does not use or change it.

### l. Lifecycle and deletion

On next: `DeleteFeed` calls `Feeds().Delete`, removing only the `feeds` row. Hard-deleting an object goes through `blob.DeleteObject` / `DeleteObjectWithOptions` (used by `DELETE /objects/{id}`, prune, expiry and erasure); `EraseBySourceKey` deletes the object and the derived objects reached by `derives_from` and `discovered_by` edges, refuses all-or-nothing when any is held (`ErrObjectHeld`), and may write a tombstone keyed by source key; `EraseObject` erases by object id with no tombstone (expiry uses it).

**Decision: the engine copy is recorded by `notebook_sources`, and nothing forgets it until the engine confirms.**

- `notebook_sources` rows are **not removed with the object**. After a successful object delete, the delete path marks that object's rows `delete_pending`. A reconciliation sweep also selects rows whose object no longer exists, so a crash between the delete and the mark loses nothing. A hold refusal deletes nothing, so nothing is marked.
- The sweep calls `DeleteSource`; the row is removed only after the engine confirms or answers `NOT_FOUND`. An engine failure keeps the row with its attempt count and last error.
- **What re-triggers a pending deletion.** The job table has `max_retries` and no delay field, so retry is not left to it. The sweep runs at daemon start, when `Ready` passes after having failed, after each delete, and hourly while rows are pending.
- `EraseResult` and the delete response gain `engine_pending`: the engine copies not yet confirmed deleted, by driver and notebook, with a `hosted` flag. An erase that leaves a hosted copy is reported as such, not as complete.
- Deleting a feed deletes its collection, its items and notebook map: the `collection_notebooks` rows go `delete_pending` and the sweep calls `DeleteNotebook`. Episode objects stay, as they do today; removing them is a separate explicit command using the paths above. A selection collection behaves the same. Removing an episode from one collection deletes only that notebook's engine source.
- Erasure also deletes answers that cite the episode, through the answer's `derives_from` edge. An ordinary delete leaves answers: the `cites` edge goes with the object and the statement reads as uncited. **Decision needs owner confirmation:** this difference (alternative: an ordinary delete also deletes answers that cite only that episode).
- Deleting engine copies needs no consent grant (no content is sent) but honours offline and the breaker. If the backend is removed from config, rows stay and doctor reports them; ctxt does not call an engine the config no longer names.
- Tombstones are keyed by source key, so with the keys of section k they cover podcasts and YouTube. The add step checks a tombstone before sending anything, so an erased source is not re-sent. An object erased by id has none; expiry relies on this and nothing re-adds it.

### m. Re-derive and versioning

- **Automatic re-derive (ADR-086) never calls a hosted engine, never asks a question, and never adds a source to a hosted engine.** The engine steps run in their **own pipeline**, separate from the local pipelines that produce the transcript, sections and summaries, so ADR-086's per-pipeline rule defers only the engine pipeline when its driver's computed `Hosted` is true; a version bump in a local step still re-derives YouTube and podcast objects. On a self-hosted engine (computed `Hosted` false), automatic re-derive may replace a source whose stored text changed: delete, then add the stored text, no fetch and no transcription. **Decision needs owner confirmation:** automatic replacement on a self-hosted engine (alternative: report and replace only on an explicit command, as for hosted).
- **The hashed string.** The **source string** is the exact UTF-8 string sent to the engine as the `text` source, or returned by `SourceText` in `transcript: engine` mode. It is stored byte for byte as the `Content` of the transcript representation's root node; offsets in citations index its runes, and a table of segment start offsets maps them to the segments' `start_ms`. `text_hash` is SHA-256 of it.
- **Provenance keys.** ADR-076's table gains `text_hash` and `engine_version`; its `origin` gains the value `engine` for text pulled from an engine. `provider` already names the driver. This amends ADR-076's key table and adds no representation kind. Caption transcripts use the value ADR-076 already defines, `origin: sidecar`.
- **Changed text is a new representation.** A different hash writes a new representation node that supersedes the old one. The old node stays, stamped `superseded_by`; **`representation.Ordered`, the chunker and reanalysis must skip a superseded node** (a change to the representation package; today `Ordered` indexes every representation node and reanalysis replaces step-stamped nodes, so without that change the old text would be indexed or overwritten). A superseded node is kept while any edge's `text_hash` names it.
- **Old citations go stale.** A `cites` edge whose `text_hash` differs from the current source string's hash reads `stale`; the edge is untouched and the quotation shown remains the one verified then, labelled as from an earlier text. Re-verifying against new text creates a new edge and never upgrades the old.
- **Out-of-date engine copy.** `notebook_sources.text_hash` differing from `current_hash` marks the copy out of date: replaced automatically on a self-hosted engine (above), reported on a hosted one and replaced only by an explicit refresh command.

### n. Language

Measured: neither engine takes a per-ask or per-source language option, and NotebookLM answered a French question about an English source in French; open-notebook has only a global caption-language list its operator sets, which ctxt does not manage.

- The RSS `<language>` of a feed is stored on the collection. It is not sent to an engine, because none accepts it. It may go to the local `transcription` role as its existing language hint (`ProviderBackendConfig.Language`).
- The question is sent as written. The effective answer language is the request's `language`, else the instance `language` setting of ADR-087 (not yet on the development branch; until it lands the effective language is the question's own).
- Asks are slow and quota-limited, so there is no retry. The answer's body is checked once with `internal/doclang` (on next; it returns `unknown` on short or tied text, so a short answer is never flagged); a clear mismatch with the effective language adds `warnings: [language_mismatch]`. Quotations keep the source language.

### o. Coach shapes

`coach` adds no node type, no scheduler and no spaced repetition. Protocol and experiment are objects typed `protocol` and `experiment`, members of `DerivedTypes` (section i), so they carry the same by-construction exclusions.

**Protocol:**

| Part | Stored as |
|---|---|
| Goal | a `summary` node, `role: goal` |
| Recommendation | a `task` node, `role: recommendation`, with `cites` edges exactly as answer statements have |
| Provenance | `derives_from` edges to the answer object(s) it was drawn from |

**Where recommendations come from.** The caller, a person or a program, supplies each recommendation's text and names the answer statements whose citations it carries; `coach` copies those `cites` edges onto the recommendation and composes nothing itself. A recommendation therefore carries only citations an engine returned and ctxt verified.

A recommendation must have at least one citation that is **resolved and not stale**. The write refuses one with none; on read, one whose citations have all gone stale is flagged `needs_review`, not hidden. A recommendation resting only on `item` citations is flagged `pointer_only`, because an engine's tag is a pointer, not proof. **Decision needs owner confirmation:** whether `item` counts as resolved (alternative: require `passage`, which makes `coach` unusable on open-notebook until passage recovery exists).

**Experiment:**

| Part | Stored as |
|---|---|
| Hypothesis | an `open_question` node |
| Protocol reference | a `references` edge in the `edges` table to the protocol object, metadata naming the recommendation node ids it tests |
| Success criteria | `section` nodes, `role: criterion` |
| Timeframe | object metadata `starts_on`, `ends_on` |
| Status | object metadata `status`: `planned`, `running`, `done`, `abandoned` |
| Check-in log | append-only `section` nodes, `role: checkin`, `at` (date); existing check-ins are never edited |

The honest misfits: goal, criterion and check-in have no node type of their own and use `summary` or `section` with a `role` key, a convention and not a type. Check-ins are written when a person or a program writes one. Nothing schedules a reminder or recomputes an interval.

## Part 2 consequences

- Answers, protocols and experiments are a closed derived set; knowledge retrieval and claims never see them, and no pipeline runs on them.
- A second collection of the same episode costs a row and one engine add, not an ingest.
- Back-catalogue listings never fill a hosted notebook. A long show needs several shards and several asks, and a hosted account's notebook cap bounds how many shows it can hold.
- Engine copies are forgotten only when the engine confirms; a hosted copy can outlive its object by the length of an outage, and the delete result says so.
- Stale citations are computed, so a re-derive costs no edge rewrites; `current_hash` keeps the scan for out-of-date copies to one query.
- YouTube dates can stay empty after a backfill.

## Part 2 alternatives considered

- **Answer statements as claims.** Fair comparison in section i; chosen against on structure and dependency, kept as an owner choice.
- **Feed settings as columns on `feeds`.** Ties a notebook map and a selection to a feed.
- **Evicting the oldest engine source at the cap.** Past episodes stop being askable.
- **A guid per source (`yt:video:<id>` from Atom, bare id from the listing).** Duplicates every video both return.
- **Moving rows to a deletion queue before the object delete.** Forgets an engine copy that still exists if the delete fails.
- **Rewriting stale edges on re-derive.** Overwrites what was verified and costs a write per citation.
- **A scheduler for check-ins.** Outside this feature.

## Remaining unverified

- Whether the daemon's job contexts inherit the `--offline` marker set on its command context (section f.6).
- The endpoint names open-notebook exposes for reading its configured models, which drive the computed `Hosted` (f.1).
- The competition timing for a NotebookLM session; the probe used the default profile only (section e).
- Whether `answer`, `protocol` and `experiment` are accepted as object type strings by both stores.
- Whether the representation package can skip a superseded node as section m requires.
- The WebVTT subtitle-sidecar import, which the YouTube captions path depends on, is planned and not yet on the development branch (section d).

## Decisions awaiting owner confirmation

| # | Decision | Chosen default |
|---|---|---|
| 1 | Session keeper and interval (section e) | the daemon refreshes every 10 minutes; not a user scheduler |
| 2 | Class of a question (f.2) | user-typed is sendable once redacted; composed takes its inputs' highest class |
| 3 | Answer storage (i) | (i) a dedicated `answer` object with `cites` links, not claims |
| 4 | Collection membership tables (j) | `feed_items` and `collection_items` both kept |
| 5 | Rollover and fan-out (j) | new shard; ask at most three shards |
| 6 | Backfill (j) | never fills an engine unless selected |
| 7 | Ordinary delete versus erasure (l) | a plain delete keeps answers; erasure deletes them |
| 8 | Automatic replacement on a self-hosted engine (m) | allowed, from stored text |
| 9 | Coach citation threshold (o) | `item` counts as resolved, flagged `pointer_only` |
