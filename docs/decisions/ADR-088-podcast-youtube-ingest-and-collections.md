# ADR-088 – Native Podcast & YouTube Ingest, Collections, and Scoped Compose

> **Status:** Proposed
> **Date:** 2026-12-02
> **Author:** jadb
> **Applies to:** dPKMS, ctxt: feed sync, media pipelines, collections, knowledge, compose, skills
> **Supersedes:** None
> **References:** ADR-007 (outbox), ADR-017 (composition), ADR-036 (SurfSense not adopted),
> ADR-049 (edges), ADR-068 (MCP read-surface), ADR-076 (media representations),
> ADR-077 (ctxt API client), ADR-078 (no plugins), ADR-080 (visibility),
> ADR-086 (automatic re-derive), ADR-087 (consolidated cross-language knowledge, Proposed)

---

## Context

Podcasts (RSS audio enclosures) and YouTube channels/playlists are long spoken sources. Two gaps
exist: ingesting shows into time-coded, entity/claim-rich knowledge objects without external
services, and answering questions scoped to one show or curated episode set with verifiable passage
citations and playback timestamps.

External notebook engines (`notebooklm-py` 0.8.6, `open-notebook` 1.15.1, SurfSense v2) were probed
on 2026-12-01 and rejected on security, citation fidelity, latency, and maintenance grounds (see
Alternatives Considered). `ctxt` stays sole system of record and derivation engine (ADR-076,
ADR-087): local STT and YouTube WebVTT captions produce time-coded text, native windowed extraction
builds claims and entities, and collection-scoped `compose --about` renders verbatim passage quotes
anchored to `[MM:SS]`/`[HH:MM:SS]` timestamps.

---

## Decision

**Podcast and YouTube shows ingest through native local pipelines (`podcast.local`,
`youtube.captions`, `subtitle.import`), organize via a two-table `collections` / `collection_items`
model with case-preserving `source_key` pre-enqueue dedup, extract windowed entities/claims for
multi-hour transcripts, and answer scoped questions via `consolidate` and `compose --about`
(`--collection` / `--object`) with timestamp anchors. Coaching ships as a pure skill
(`skills/coach/`), adding zero custom `dpkms` coach schema or binary verbs.**

### a. Native local ingest: RSS podcasts and YouTube captions

#### RSS podcast enclosures (`podcast.local`)

- Feed items with audio enclosures download once into `storage.BlobStore` (ADR-076 §3), capped by
  `feeds.enclosure_max_bytes` (default `500 MB`, `524288000` bytes). Oversized enclosures fail
  loudly with a size error; no partial blob stored.
- Transcribed locally through `transcription` provider role (`podcast.local` pipeline; shares
  `audio.transcribe` STT contract).
- Feed `<language>` stored in collection `settings.language` and passed as
  `ProviderBackendConfig.Language` hint to local STT.
- Transcript stored as ADR-076 text representation: segments carry `start_ms` and `end_ms`; a
  rune-offset segment map indexes every rune offset of stored transcript `Content` to segment start
  time.
- Missing local STT backend fails loudly with `no local transcription backend` configuration error.
  Zero silent fallback to any external service (ADR-076 §0).

#### YouTube captions (`youtube.captions` + `subtitle.import`)

- **Zero media download:** `ctxt` never downloads YouTube audio or video. `yt-dlp` runs strictly for
  flat channel/playlist listing (`--flat-playlist`) and caption fetch
  (`--skip-download --write-subs --write-auto-subs`). Measured 2026-12-01 (`yt-dlp` 2026.11.23):
  3-hour interview English WebVTT arrived in ~5 s with cue times; zero media files written.
- **Track choice:** publisher-uploaded track > automatic track; collection/feed `language` when set
  > video original language; auto-translated tracks never selected.
- **Storage:** WebVTT parsed by ADR-076 subtitle-sidecar importer (`subtitle.import`, shared step;
  no second parser). Cue times become `start_ms` / `end_ms` plus rune-offset segment map; stored
  with `origin: sidecar`.
- **Show notes:** Atom parser maps `media:description` into episode content so YouTube show notes
  are preserved.
- **Caption-less videos:** stored as objects carrying metadata (title, video ID, URL) and visible
  `no_transcript` state with `reason: no_captions`. Listed, never skipped, zero time-coded sections.

### b. Two-table collections model and feed settings

Collections live in instance storage with SQLite and PostgreSQL migrations so `dpkms backup` carries
them alongside objects and feeds.

| Table | Columns and constraints |
|---|---|
| `collections` | `id`, `profile_id`, `kind` (`feed` \| `selection`, open validated set), `name`, `medium`, `feed_id` (set and unique for `kind: feed`), `settings` JSON (`{pipeline, language}`), `created_at`, `updated_at` |
| `collection_items` | `collection_id`, `object_id`, `item_key`, `home` (bool), `position`, `added_at`; `UNIQUE(collection_id, item_key)` |

- `feeds` table stays unchanged; `ctxt feed add` creates its `kind: feed` collection.
- `feed_items` stays feed-sync dedup (`UNIQUE(feed_id, guid)`); `collection_items` is authoritative
  collection membership. Feed sync writes both rows together.
- **Multi-collection membership:** one knowledge object per episode regardless of collection count.
  `home: true` marks the collection owning ingest-shaping settings (`pipeline`, `language`) — the
  subscribing feed collection, or first `selection` collection for one-off captures. Adding a known
  episode to another `selection` collection costs one `collection_items` row; zero re-download, zero
  re-transcription.
- **Deletion:** deleting a feed or `selection` collection removes its `collections` and
  `collection_items` rows; episode objects stay intact and searchable. Removing one item from a
  collection removes only its `collection_items` row.

### c. Case-preserving item identity, pre-enqueue dedup, and selective backfill

Measured 2026-12-01: YouTube Atom feeds return newest 15 entries only (`yt:video:<id>`); bounded
`yt-dlp --flat-playlist` returns bare IDs and URLs with no upload dates (~0.8 s for 5 entries, ~8 s
for 861). Lateral identity-key normalization lower-cases segments, which collides case-sensitive
YouTube IDs and MUST NOT build these keys.

| Medium | Feed `guid` | Object `source_key` | Notes |
|---|---|---|---|
| YouTube | `yt:video:<id>` | `youtube:<id>` | Case preserved across Atom, flat listing, and one-off URL capture |
| RSS podcast | Item `<guid>` | `rss:<hex32>` | `<hex32>` = first 32 hex chars of `SHA-256(feed_url + "\n" + guid)` |

- **Pre-enqueue dedup:** unique index is `(source_key, profile_id)`. `item_deduplicator` gains
  `Objects().GetBySourceKey(ctx, sourceKey, profileID)`. Known items move from `feed_items_new` to
  `feed_items_known`; feed sync records `feed_items` + `collection_items` pointing at existing
  object and enqueues nothing. Unknown items continue to enqueuer (`fanOutItem.SourceKey` carries
  key to worker).
- **Tombstones & erasure:** with `source_key` set on both mediums, `EraseBySourceKey` and tombstones
  cover podcasts and YouTube uniformly.
- **Selective backfill (`--episodes <spec>`):** subscribing or syncing supports explicit episode
  selection (latest count, index ranges, or explicit IDs) instead of auto-downloading full
  back-catalogues. Flat listings carry no upload dates: `published` stays empty until Atom or
  per-video metadata supplies it — never derived from list order.
- **One-off capture & `selection` collections:** watch, `youtu.be`, shorts, and embed URLs reduce to
  the 11-char ID with `source_key: youtube:<id>`. Single RSS episode URLs ingest directly. Users
  group episodes from any source into hand-picked `selection` collections.

### d. Native long-transcript knowledge pipeline and scoped compose

- **Knowledge extraction wiring:** `doc_language`, `entity_extractor`, `entity_resolver`, and
  `claim_extractor` wire into `audio.transcribe`, `podcast.local`, `youtube.captions`, and
  `subtitle.import`.
- **Multi-window entity extraction:** `knowledge.entities.max_windows` scans long transcripts in
  bounded windows so 1–3 hour episodes do not lose entities after the opening window.
- **Long-media claim budgets:** `knowledge.claims.long_max_windows=60` and
  `knowledge.claims.long_max_claims=160` size extraction for multi-hour spoken transcripts, feeding
  verified claims into ADR-087 consolidation.
- **Collection and object scoping:** `--collection <name-or-id>` and `--object <id>` scope both
  `consolidate` and `compose --about "<question>"` across CLI, REST API (`/api/v1/consolidate`,
  `/api/v1/compose`), and MCP read-surface (ADR-068). Episodes outside the requested collection or
  object set never enter retrieval or citations.
- **Verbatim citations and timestamp anchors:** native ADR-087 statements carry verbatim passage
  quotes verified against stored transcript text (`Claim.Verify`) at recorded rune offsets. Compose
  maps each quote's rune offset through the transcript segment-offset table into `[MM:SS]` (under
  1 hour) or `[HH:MM:SS]` (1 hour+) anchors alongside episode ID and title.
- **Re-derive and staleness:** local steps participate in ADR-086 automatic re-derive. Changed
  transcripts write new representation nodes (`superseded_by` on prior nodes;
  `representation.Ordered`, chunker, and reanalysis skip superseded nodes) so prior hashes and
  offsets remain verifiable.

### e. `coach` as a pure skill (`skills/coach/`)

- Goal-to-protocol and experiment workflows live strictly in `skills/coach/` (with `catalog.json`
  per catalog spec).
- Skill drives `ctxt compose faq --about "<question>" --collection <name> --export json` and
  `ctxt compose brief --about "<topic>" --collection <name> --export json`, enforces grounded quotes
  and `[MM:SS]`/`[HH:MM:SS]` anchors from compose JSON, and delegates experiments and dated
  check-ins to external task tracking or user notes.
- Zero custom `dpkms` coach tables or schema, zero `DerivedTypes` (`answer` / `protocol` /
  `experiment`) exclusion sets, zero `ctxt ask` or `ctxt coach` binary verbs.

---

## Consequences

- **Local-first and sovereign:** all transcripts, claims, and composed answers stay on the user's
  machine with zero external cookie exposure, account risk, or third-party shard caps.
- **Verifiable timestamps:** every quote maps from verified rune offsets to `[MM:SS]` / `[HH:MM:SS]`
  playback positions — impossible with probed external notebook engines.
- **Unified graph and surfaces:** podcast and YouTube episodes flow through standard entities,
  claims, consolidation, search, compose, REST, and MCP with zero parallel storage silos.
- **Local STT compute cost:** transcribing 3-hour RSS audio locally costs machine time (measured
  ~0.5x realtime for `whisper-small` on loaded CPU host) rather than cloud upload.
- **Caption-less YouTube episodes:** stay without transcript (`no_transcript` / `no_captions`) by
  design because zero YouTube media is downloaded.
- **Dependencies:** YouTube caption ingest depends on ADR-076 `subtitle.import`; claim-backed
  `compose --about` depends on ADR-087 claims and consolidation.
- **Backfill dates:** `yt-dlp --flat-playlist` omits upload dates, so `published` stays empty until
  Atom or per-video metadata populates it.

---

## Alternatives Considered

On 2026-12-01, external notebook engines were probed to evaluate adding a `notebook` provider role,
`DerivedTypes` storage silos, `ctxt ask`, and `ctxt coach`. Measured results rejected all three
engines and the parallel architecture:

- **`notebooklm-py` 0.8.6 (hosted Google NotebookLM CLI):** unofficial undocumented web endpoints
  (monthly breakage risk; service renamed "Gemini Notebook" Jul 2026). Profile stores 26
  full-account Google cookies (`SID`, `__Secure-1PSID`, `__Secure-3PSID` across `google.com` and
  `accounts.google.com`); competing clients kill sessions in 10–30 min. Direct `.mp3` URL rejected
  (exit 1, `UNCONFIRMED_WRITE`), leaving URL-titled ghost row. Zero timestamps in any returned text;
  no language option; `usage --json` omits tier, source cap, and daily counter. `standard` tier
  caps 50 sources/notebook and 100 notebooks (861-video channel = 18 shards) with ghost-row
  reconciliation tax. Web-page citation offsets indexed sidebar, not fulltext; follow-up turns
  dropped citations.
- **Google NotebookLM Enterprise API (`v1alpha`):** official docs confirm no ask endpoint and no
  source full text; cannot serve cited Q&A or transcripts.
- **`open-notebook` 1.15.1 (self-hosted REST):** duplicates entire PKMS stack (separate DB,
  embeddings, CPU Whisper ~0.5x realtime, insights). Measured 179 s/ask on 4B local model.
  Unversioned REST API (`info.version` constant) with single shared bearer password (auth off when
  unset). Default web fetch routed via third-party reader (`URL Source:` / `Markdown Content:`).
  Citations are model-written pointer-only tags (`[source:<id>]`, `[source_insight:<id>]`,
  `[document_id:<id>]`) with zero offsets, zero passage text, zero timestamps, and measured
  hallucinations tagging sources the model itself called unrelated. No ask-subset support.
- **`SurfSense` v2:** declined in ADR-036 (Python/TS/Postgres/Redis/Celery stack mismatch). Company
  wind-down announced 2026-11-27; REST and MCP stack moved to `legacy` branch.
- **`notebook` provider role, `DerivedTypes` silos, `ctxt ask`, `ctxt coach`:** rejected because
  consent grants, auth latches, shard tables, deletion sweeps, `answer`/`protocol`/`experiment`
  exclusion filters, and custom `dpkms` coach schema duplicate native ADR-087 claims, scoped
  `compose --about --collection`, and pure `skills/coach/` + external task tracking.

| Rejected Design Choice | Why Rejected |
|---|---|
| Feed settings as columns on `feeds` | Blocks hand-picked `selection` collections and multi-collection membership. |
| Replacing `feed_items` with `collection_items` | Couples feed sync guid dedup to user collection membership edits. |
| Auto-backfilling full catalogue on subscribe | Unbounded audio/compute cost; `--episodes <spec>` makes backfill explicit. |
| Lateral identity-key helper for YouTube IDs | Normalizer lower-cases segments, colliding case-sensitive video IDs. |
