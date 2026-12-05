---
status: paper
---

# US-0419: Subscribe to a Podcast or YouTube Show and Ingest Local Transcripts

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md)

---

## User Goal

As a knowledge worker, I want to subscribe to an RSS podcast or YouTube channel/playlist and have
each new episode arrive as a knowledge object with time-coded transcript sections, entities, and
claims using only my own machine, so spoken material becomes searchable without external services.

---

## Context

Podcasts and YouTube shows are long spoken material unsearchable until transcribed. US-0007 turns
feeds into ingestion jobs and US-0004 turns audio into time-coded text; this story joins them for
shows under [ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md).

For RSS, audio enclosures download once into `BlobStore` (`feeds.enclosure_max_bytes`, default
500 MB) and transcribe locally via `podcast.local` using the `transcription` role. Segments carry
`start_ms` / `end_ms` and a rune-offset segment map. For YouTube, zero media is downloaded:
`youtube.captions` fetches WebVTT captions (`yt-dlp --skip-download --write-subs --write-auto-subs`)
and parses them through ADR-076's `subtitle.import` (`origin: sidecar`, `start_ms` / `end_ms`,
rune-offset map). Publisher-uploaded tracks beat automatic ones; show/feed language beats video
original; auto-translated tracks are never used. Caption-less videos store metadata with visible
`no_transcript` state and `reason: no_captions`.

Identity stays stable and case-preserving: YouTube guid `yt:video:<id>` and `source_key`
`youtube:<id>`; RSS `source_key` `rss:<first-32-hex-sha256(feed_url + "\n" + guid)>`. All transcript
pipelines wire `doc_language`, `entity_extractor`, `entity_resolver`, and `claim_extractor`.

---

## Acceptance Criteria

- [ ] `ctxt feed add <rss-url>` for a feed with audio enclosures creates a subscription and a
  `kind: feed` collection
- [ ] `ctxt feed add <youtube-channel-or-playlist-url>` creates a subscription and `kind: feed`
  collection; an unresolvable URL is rejected with a message and stores nothing
- [ ] New RSS episode downloads enclosure once into `BlobStore` (capped by
  `feeds.enclosure_max_bytes`, default 500 MB; oversized fails loudly) and produces transcript
  sections via `podcast.local`
- [ ] Transcript segments carry `start_ms` and `end_ms`, and a rune-offset segment map indexes
  every rune offset of stored transcript `Content` to segment start time
- [ ] Feed RSS `<language>` stores in collection `settings.language` and passes to local
  `transcription` role as `ProviderBackendConfig.Language` hint
- [ ] New YouTube episode with captions fetches WebVTT (`--skip-download`) and parses via
  `subtitle.import` (`origin: sidecar`, `start_ms`/`end_ms`, rune-offset map); zero media
  downloaded; Atom `media:description` maps to content
- [ ] Caption track priority: publisher-uploaded > automatic; collection/feed language > video
  original; auto-translated tracks never selected
- [ ] Caption-less YouTube episode creates object with title, video ID, URL, visible
  `no_transcript` state, and `reason: no_captions`; listed, never skipped, zero time-coded sections
- [ ] Episode identity: RSS `source_key` is `rss:<first-32-hex-sha256(feed_url+"\n"+guid)>`;
  YouTube guid is `yt:video:<id>` and `source_key` is `youtube:<id>`, case preserved across Atom
  and flat listing
- [ ] Pre-enqueue dedup: episode known by `(source_key, profile_id)` via `GetBySourceKey` leaves
  `feed_items_new`, writes `feed_items` + `collection_items` pointing at existing object, and
  enqueues zero jobs
- [ ] Flat listing without upload dates leaves `published` empty; never derived from list order
- [ ] Missing local STT backend fails loudly with `no local transcription backend` configuration
  error; job stays visible; zero external fallback
- [ ] `audio.transcribe`, `podcast.local`, `youtube.captions`, and `subtitle.import` run
  `doc_language`, `entity_extractor`, `entity_resolver`, and `claim_extractor` on transcripts
- [ ] Removing subscription deletes its `collections` and `collection_items` rows while keeping
  episode objects searchable

---

## Spec Reference

Governed by [ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md) (local
ingest, collections, item identity, knowledge wiring); builds on US-0004, US-0007, ADR-076, ADR-087.

---

## Implementation Notes

### CLI surface

```
ctxt feed add https://shows.example.com/feed.xml
ctxt feed add https://www.youtube.com/@example
ctxt feed sync <url-or-id>
ctxt feed list
```

### Flow

`feed.sync` -> `item_deduplicator` (`GetBySourceKey` moves known keys to `feed_items_known`) ->
`item_enqueuer` (`fanOutItem.SourceKey`) -> `podcast.local` (enclosure -> `BlobStore` -> local STT)
or `youtube.captions` (WebVTT -> `subtitle.import`) -> `doc_language` -> `entity_extractor` ->
`entity_resolver` -> `claim_extractor` -> sections + embeddings.

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0419_...` under `## E2E Tests`.

---

## Related Stories

- [US-0004](./US-0004-audio-transcription-and-indexing.md) -- local transcription & segment timing
- [US-0007](./US-0007-feed-ingestion-and-sync.md) -- feed subscription, polling, deduplication
- [US-0420](./US-0420-selective-episodes-and-collections.md) -- `--episodes` backfill & collections
- [US-0421](../search/US-0421-cited-answers-across-episodes.md) -- scoped compose & timestamps

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)

---

## E2E Tests

- planned: `test/integration/us0419_podcast_test.go::TestUS0419_SubscribeRSSCreatesShow`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_SubscribeYouTubeChannelPlaylist`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_RSSEpisodeDownloadedAndSectioned`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_TranscriptSegmentsCarryTimes`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_FeedLanguageStoredAndHinted`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_YouTubeCaptionsTimedTranscript`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_CaptionTrackPriorityNoAutoTranslate`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_YouTubeNoCaptionsListedNotSkipped`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_EpisodeSourceKeys`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_KnownEpisodeNotReprocessed`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_PublishedNeverDerivedFromOrder`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_NoLocalSTTFailsLoudly`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_TranscriptPipelinesExtractKnowledge`
- planned: `test/integration/us0419_podcast_test.go::TestUS0419_UnsubscribeKeepsEpisodes`
