# Workflow: Podcasts, YouTube, Collections, and Scoped Compose

## Goal

Subscribe to RSS podcasts and YouTube channels or playlists, backfill selected episodes, organize
shows and hand-picked collections, compose collection-scoped briefs and FAQs with verbatim quotes
and playback timestamps, and run cited coaching workflows via `skills/coach/`.

## Scope

- RSS podcast subscribe and local transcription (`podcast.local`)
- YouTube channel and playlist subscribe with WebVTT captions only (`youtube.captions`)
- Selective backfill (`--backfill`, `--episodes`) and one-off episode capture
- `feed` and `selection` collections (`ctxt collection`, `ctxt feed set`)
- Automatic GitHub repository mention extraction from transcripts and show notes
- Collection- and object-scoped consolidation (`ctxt find --consolidate`) and composition
  (`ctxt compose --about`) with `[MM:SS]` / `[HH:MM:SS]` citations
- Pure skill-based goal-to-protocol coaching (`skills/coach/`)

## Primary stories

- `US-0419`: Subscribe to RSS podcasts and YouTube channels/playlists
- `US-0420`: Selective episode backfill, one-off capture, and hand-picked collections
- `US-0421`: Collection-scoped consolidation and composition with timestamp anchors
- `US-0422`: Goal-to-protocol coaching skill pack over scoped collections

## Prerequisites

1. Running `dpkms serve` reachable by `ctxt`.
2. For RSS podcasts (`podcast.local`): local `providers.transcription` backend configured in
   `dpkms.yaml` and `storage.blob` enabled. Missing local STT fails loudly (`no local transcription
   backend`) rather than calling a hosted API.
3. For YouTube channels, playlists, and videos (`youtube.captions`): `yt-dlp` on `PATH` for the
   `dpkms` process. Only WebVTT caption tracks are fetched (`yt-dlp --skip-download`); audio and
   video streams are never downloaded.
4. For entity/claim extraction and `ctxt compose --about`: configured `providers.llm` backend.

## Procedure

### Step 1: Subscribe to RSS podcasts (`podcast.local`)

Add a podcast RSS feed to create a `feed` collection (`medium: podcast`) and inherit RSS
`<language>` into `collections.settings.language`:

```bash
ctxt feed add https://feeds.example.com/neuroscience.xml
ctxt feed sync https://feeds.example.com/neuroscience.xml
```

What happens during sync:

- Known episodes are pre-deduplicated by `RSSSourceKey(feedURL, itemGUID)` before downloading audio.
- Audio enclosures stream into `BlobStore`, bounded by `feeds.enclosure_max_bytes` (default
  `524288000` bytes / 500 MB).
- Local speech-to-text transcribes audio into timestamped transcript segments, followed by language
  detection, multi-window entity extraction (`knowledge.entities.max_windows`, default `12`), entity
  resolution, and long-transcript claim extraction (`knowledge.claims.long_max_windows`, default
  `60`; `knowledge.claims.long_max_claims`, default `160`).
- Transcripts and episode show notes automatically extract `github.com/<owner>/<repo>` mentions onto
  the episode graph alongside spoken entities and claims.

Override per-feed settings when needed:

```bash
ctxt feed set <feed-url-or-id> --language fr-CA
ctxt feed set <feed-url-or-id> --pipeline podcast.local
```

Unsubscribe without losing ingested knowledge:

```bash
ctxt feed delete <feed-url-or-id> --confirm-token=<sha>
```

Deleting a feed removes the subscription and its `feed` collection while keeping all ingested
episode objects searchable.

### Step 2: Subscribe to YouTube channels and playlists (`youtube.captions`)

Pass a channel URL, `@handle`, or playlist URL. `dpkms` resolves it to the canonical YouTube Atom
feed (`medium: youtube`) and runs `youtube.captions`:

```bash
ctxt feed add https://www.youtube.com/@ExampleChannel --backfill 25
ctxt feed add "https://www.youtube.com/playlist?list=PL1234567890"
```

Caption rules:

- `youtube.captions` runs `yt-dlp --skip-download` and imports WebVTT cues through
  `subtitle.import` (zero video or audio download).
- Publisher-authored caption tracks take precedence over auto-generated captions. Auto-translated
  tracks are never selected.
- Videos without usable captions are recorded cleanly with `no_transcript` / `no_captions` metadata
  rather than failing the rest of the feed.
- `--backfill N` uses `yt-dlp` flat listing to ingest up to `N` recent videos beyond the Atom
  feed's 15-entry window.

### Step 3: Backfill selected episodes (`--episodes`)

Filter episodes at subscribe time or on later syncs with `--episodes` (preview with `--dry-run`):

```bash
ctxt feed add https://feeds.example.com/show.xml --episodes "-5" --dry-run
ctxt feed sync <feed-url-or-id> --episodes "2025-01-01..2025-03-31"
ctxt feed sync <feed-url-or-id> --episodes '1-3,7,"sleep"'
```

Supported `--episodes` tokens (comma-separated union):

| Token | Meaning |
|---|---|
| `-10` | 10 most recent episodes |
| `10` | 10 oldest episodes |
| `1-3,7` | 1-based positions (newest-first) |
| `2025-05-12` or `05/12/2025` | Episodes published on that date (use `YYYY-MM-DD` when ambiguous) |
| `2025-01-01..2025-03-31` | Inclusive date range (open bounds supported: `7d..`, `..2025-06-01`) |
| `"sleep"` | Quoted keyword match against episode title or description |

For YouTube feeds whose Atom entries lack older publish dates, date selectors perform bounded
per-video date lookups via `yt-dlp`.

### Step 4: One-off episode capture and `selection` collections

Create a named `selection` collection for cross-show topics or curated episode lists:

```bash
ctxt collection create sleep-protocol --medium podcast --language en
ctxt collection list --kind selection --format json
ctxt collection show sleep-protocol --format json
```

Add one-off episodes directly into a collection (YouTube `youtu.be`, `shorts`, and `watch` URLs
normalize automatically):

```bash
ctxt capture https://youtu.be/dQw4w9WgXcQ --collection sleep-protocol --wait
ctxt collection add sleep-protocol <episode-url-or-object-id>
ctxt collection remove sleep-protocol <item-key>
```

Interactive terminals suggest close matches when a `--collection` name is misspelled; non-TTY runs
require an exact collection name or ID.

### Step 5: Collection-scoped consolidation and composition

Restrict `ctxt find --consolidate` or `ctxt compose --about` strictly to one or more collections
and/or specific object IDs (both flags are repeatable):

```bash
ctxt find "morning light protocol" --consolidate \
  --collection neuroscience-show --format json

ctxt compose brief --about "morning light protocol" \
  --collection neuroscience-show --dry-run

ctxt compose faq --about "morning light protocol" \
  --collection neuroscience-show \
  --collection sleep-protocol \
  --export json

ctxt compose brief --about "caffeine timing" \
  --collection neuroscience-show \
  --object <episode-object-id> \
  --export json
```

Valid `--about` structures: `answer`, `brief`, `timeline`, `changes`, `comparison`, `faq`,
`decisions`, `conflicts`.

Grounding and isolation guarantees:

- **Strict scope:** consolidation and 1-hop `followLinks` stay inside the resolved collection and
  object set; out-of-scope episodes never leak into answers.
- **No superseded transcripts:** superseded transcript revisions are skipped automatically.
- **Verbatim citations and timestamps:** every cited statement carries `[ref:<objectID>#<claimID>]`,
  the verbatim quote (`quote`, `quote_start`, `quote_end`), and playback timestamp anchor `[MM:SS]`
  or `[HH:MM:SS]` (`[00:00]` preserved).

### Step 6: Goal-to-protocol coaching via `skills/coach/`

The `coach` skill ([`skills/coach/SKILL.md`](../../../skills/coach/SKILL.md)) turns user goals into
timestamp-cited protocols using only public `ctxt` CLI (`--format json`, `--export json`) or MCP
read-surface tools (`compose`, `consolidate`, `search`, `schema`):

1. **Confirm corpus:** verify show/selection collections via `ctxt collection list --format json`
   and `ctxt collection show <name> --format json`, noting any `no_transcript` episodes.
2. **Goal interview:** run `ctxt compose faq --about "<goal>" --collection <name> --export json`
   and ask 2-5 corpus-grounded clarifying questions.
3. **Cited protocol synthesis:** run `ctxt compose brief --about "<goal + constraints>"` across one
   or more `--collection` scopes. Every recommendation cites episode ID, title, verbatim quote,
   `[ref:<objectID>#<claimID>]`, and `[MM:SS]`/`[HH:MM:SS]`. Disagreements stay visible; empty
   evidence is reported honestly.
4. **External experiment handoff:** emit time-bounded experiments (`hypothesis`, `success_criteria`,
   `timeframe`, `status`, `citations`, `check_ins`) to an external task tracker or Markdown notes.
   Zero custom `dpkms` tables or daemon reminders are created.

## Outputs to validate

- `ctxt collection show <name> --format json` lists ingested episode objects and
  `settings.language`.
- Episode graph nodes include transcript cues, extracted entities, GitHub repo mentions (when
  present in transcript or show notes), and grounded claims.
- `ctxt compose brief --about "<topic>" --collection <name> --export json` returns `statements[]`
  with non-empty `quote`, `object_id`, `claim_id`, `start_ms`, and `timestamp` (`[MM:SS]` or
  `[HH:MM:SS]`), with zero citations from objects outside the requested scope.

## Common failure modes

### `no local transcription backend` on RSS podcast sync

- Configure a local backend under `providers.transcription` in `dpkms.yaml` and restart
  `dpkms serve`. `podcast.local` never silently falls back to a hosted STT API.

### Enclosure rejected as too large

- Raise `feeds.enclosure_max_bytes` in `dpkms.yaml` (default `524288000` bytes / 500 MB) and
  validate with `dpkms config validate`.

### YouTube episode ingested without transcript (`no_transcript`)

- The video has no publisher or auto-generated WebVTT captions in a supported language. Auto-
  translated captions are intentionally skipped; check `ctxt collection show <name> --format json`
  or the episode metadata to confirm.

### Long multi-hour episode misses late-episode entities or claims

- Tune `knowledge.entities.max_windows` (default `12`), `knowledge.claims.long_max_windows`
  (default `60`), and `knowledge.claims.long_max_claims` (default `160`) in `dpkms.yaml`. See
  [`config-and-permissions.md`](../reference/config-and-permissions.md).
