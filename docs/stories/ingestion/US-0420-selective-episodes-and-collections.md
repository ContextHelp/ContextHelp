---
status: paper
---

# US-0420: Selective Episode Backfill, One-Off Capture, and Hand-Picked Collections

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md)

---

## User Goal

As a knowledge worker, I want to backfill only chosen episodes from a podcast or YouTube catalogue,
capture one-off episodes without subscribing to a full show, and group episodes into hand-picked
collections without duplicating downloads or transcripts, so I control local compute and scope.

---

## Context

Shows often carry hundreds of multi-hour episodes; subscribing must not auto-download an entire
back-catalogue. [ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md) models
collections with two tables (`collections` and `collection_items`) supporting `kind: feed` (owned
by a feed subscription) and `kind: selection` (hand-picked episodes across shows or one-off
captures).

Selective backfill (`--episodes <spec>`) lets users ingest specific episodes on subscribe or sync.
One-off capture normalizes YouTube watch/`youtu.be`/shorts/embed URLs to case-preserving
`youtube:<id>` or ingests single RSS episode audio directly. Because an episode is one knowledge
object keyed by `(source_key, profile_id)`, adding it to multiple `selection` collections costs one
`collection_items` row with zero re-download or re-transcription; `home: true` identifies which
collection owns ingest-shaping settings (`pipeline`, `language`).

---

## Acceptance Criteria

- [ ] Subscribing to a podcast or YouTube channel/playlist without `--episodes` creates the
  `kind: feed` collection and syncs only new episodes; full back-catalogue is never auto-ingested
- [ ] `ctxt feed add <url> --episodes <spec>` and `ctxt feed sync <show> --episodes <spec>`
  selectively ingest only episodes matching `<spec>` (latest count, 1-based ranges, or explicit
  IDs/guids); invalid specs fail loudly before enqueueing
- [ ] Selective YouTube backfill via `--flat-playlist` emits case-preserving `yt:video:<id>` guids
  and `youtube:<id>` `source_key` values, leaving `published` empty when dates are absent
- [ ] One-off YouTube capture (`watch`, `youtu.be`, `shorts`, `embed` URL) normalizes to 11-char ID
  with `source_key: youtube:<id>` (case preserved) and ingests captions without creating a feed
- [ ] One-off RSS/audio episode capture ingests a single episode URL directly via `BlobStore` and
  `podcast.local` without subscribing to the show
- [ ] `ctxt collection create <name>` creates a `profile_id`-scoped `kind: selection` collection
  with optional `settings` (`pipeline`, `language`); `collection list` and `show` cover both `feed`
  and `selection` kinds
- [ ] `ctxt collection add <collection> <object-or-url>...` inserts `collection_items` rows with
  `position` and enforces `UNIQUE(collection_id, item_key)`
- [ ] Adding an already-ingested episode (from a feed or another selection) to a `selection`
  collection creates one `collection_items` row pointing at the existing object; zero re-download,
  zero re-transcription, zero duplicate object
- [ ] `home: true` marks the ingesting feed collection (or first `selection` collection for one-off
  captures) as owner of `pipeline` and `language` settings; secondary collections never override
  `home` settings
- [ ] `ctxt collection remove <collection> <item>` deletes only that `collection_items` row; the
  episode object and memberships in other collections remain intact
- [ ] `ctxt collection delete <collection>` deletes `collections` and its `collection_items` rows
  while keeping episode objects searchable; `dpkms backup` round-trips both tables

---

## Spec Reference

Governed by [ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md): two-table
collections model, case-preserving identity, pre-enqueue dedup, and selective backfill.

---

## Implementation Notes

### CLI surface

```
ctxt feed add https://www.youtube.com/@example --episodes latest:5
ctxt feed sync <show> --episodes 1-3,7
ctxt capture https://youtu.be/dQw4w9WgXcQ
ctxt collection create sleep-research --language en
ctxt collection add sleep-research <object-id-1> <object-id-2>
ctxt collection list
ctxt collection show sleep-research
ctxt collection remove sleep-research <object-id-1>
ctxt collection delete sleep-research
```

### Schema

`collections` (`id`, `profile_id`, `kind`, `name`, `medium`, `feed_id`, `settings`, timestamps) and
`collection_items` (`collection_id`, `object_id`, `item_key`, `home`, `position`, `added_at`,
`UNIQUE(collection_id, item_key)`), migrated on both SQLite and PostgreSQL.

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0420_...` under `## E2E Tests`. External
feeds and `yt-dlp` invocations use local fixtures or `hop.top/xrr` cassettes.

---

## Related Stories

- [US-0419](./US-0419-podcast-subscription-local-transcripts.md) -- feed subscription & local ingest
- [US-0007](./US-0007-feed-ingestion-and-sync.md) -- feed polling and dedup
- [US-0421](../search/US-0421-cited-answers-across-episodes.md) -- scoped compose over collections

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)

---

## E2E Tests

- planned: `test/integration/us0420_collections_test.go::TestUS0420_SubscribeNoAutoBackfill`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_SelectiveEpisodesBackfillSpec`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_YouTubeBackfillCaseEmptyDates`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_OneOffYouTubeURLNormalization`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_OneOffRSSEpisodeCapture`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_CreateListShowSelection`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_AddItemsUniqueItemKey`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_SecondCollectionReusesEpisode`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_HomeCollectionOwnsSettings`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_RemoveItemPreservesObject`
- planned: `test/integration/us0420_collections_test.go::TestUS0420_DeleteCollectionAndBackup`
