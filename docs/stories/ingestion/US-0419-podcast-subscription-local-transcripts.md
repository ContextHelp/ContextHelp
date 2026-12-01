---
status: paper
---

# US-0419: Subscribe to a Podcast and Get Transcribed Episodes Locally

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md)

---

## User Goal

As a knowledge worker, I want to subscribe to a podcast (an RSS feed with audio enclosures, or a YouTube channel or playlist) and have each new episode arrive as a knowledge object with transcript sections, using only my own machine, so that spoken material becomes searchable without any outside service.

---

## Context

Podcasts and YouTube shows are long, spoken, and unsearchable until transcribed. US-0007 already turns feeds into ingestion jobs and US-0004 turns audio into time-coded text; this story joins them for shows. No notebook engine is configured: nothing leaves the machine, and the local `transcription` role does the work.

For RSS, the enclosure is downloaded, kept in the blob store, and transcribed locally; the transcript is stored as a text representation whose segments carry `start_ms` and `end_ms`, and the object gets sections from it. For YouTube, media is never downloaded; the video's captions are fetched instead and become the transcript, with cue times as `start_ms` and `end_ms`. A publisher-uploaded track is preferred over an automatic one; the language is the show's or feed's language when set, else the video's original language; an auto-translated track is never used. Parsing the caption file is the subtitle-sidecar import ADR-076 describes, which is planned and not yet on the development branch; this story depends on it for YouTube. A video with no captions arrives as an object with its metadata and an explicit "no transcript" state, never skipped and never sent to an engine unless the show's `transcript` setting permits it (US-0420).

Identity must be stable: a YouTube episode is `youtube:<id>` with the id's case preserved, an RSS episode is `rss:` plus a digest of feed URL and item guid. A video seen through both the feed and a channel listing is one object.

---

## Acceptance Criteria

- [ ] `ctxt feed add <rss-url>` for a feed whose items carry audio enclosures creates a subscription for a show; the show is a collection of kind `feed`
- [ ] `ctxt feed add <youtube-channel-or-playlist-url>` creates a subscription for a show; a channel or playlist URL that resolves to nothing is rejected with a message, and no subscription is stored
- [ ] A new RSS episode is downloaded once, its audio is kept in the blob store, and an object exists with transcript sections after the job completes
- [ ] Transcript segments carry `start_ms` and `end_ms`, and a segment-offset table maps each character offset of the stored transcript string to a segment time
- [ ] The RSS `<language>` of the feed is stored on the show and passed to the local transcription role as its language hint
- [ ] A new YouTube episode with captions creates an object with title, video id and URL and a transcript built from the captions, with `origin: sidecar` and segments carrying `start_ms` and `end_ms`; no audio or video file is downloaded
- [ ] Caption track choice: a publisher-uploaded track is used when both it and an automatic one exist; the show's or feed's language is used when set, else the video's original language; an auto-translated track is never used
- [ ] A new YouTube episode with no captions creates an object with title, video id and URL, and the visible state "no transcript" with the reason `no captions`; it is listed, not skipped, carries no time-coded sections, and no engine is called
- [ ] Episode identity: the RSS key is `rss:` plus the first 32 hex characters of SHA-256 over feed URL, a newline, and the item guid; the YouTube key is `youtube:<id>` with case preserved, for items found through the feed and through a listing alike
- [ ] An episode already known by key is not downloaded, transcribed, or enqueued a second time on a later sync; the show gains a membership row pointing at the existing object
- [ ] A listing that carries no upload dates leaves `published` empty; it is never derived from list order
- [ ] If no local transcription backend is available, the episode is reported as a configuration error with the reason "no local transcription backend"; the job stays visible, and no other service is used instead
- [ ] With no notebook engine configured, a test double standing in for every engine records zero calls during subscribe, sync and transcription
- [ ] Removing the subscription keeps its episode objects searchable

---

## Spec Reference

Governed by ADR-088 (notebook engine provider), sections on transcript source and item identity; builds on US-0004 and US-0007.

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

feed.sync --> deduplicator (known keys leave the new list) --> enqueuer (job carries the source key) --> download enclosure to blob store --> local transcription --> transcript representation --> sections.

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0419_...` under the E2E Tests list below.

---

## Related Stories

- [US-0004: Audio Transcription and Indexing](./US-0004-audio-transcription-and-indexing.md) -- local transcription and segment timing
- [US-0007: Feed Ingestion and Sync](./US-0007-feed-ingestion-and-sync.md) -- subscription, polling, deduplication
- [US-0420: Add Episodes to a Notebook Engine and Pull Back Transcript and Guide](./US-0420-notebook-engine-episodes.md) -- the same show with an engine configured

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)

---

## E2E Tests

- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_SubscribeRSSCreatesShow`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_SubscribeYouTubeChannelAndPlaylist`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_RSSEpisodeDownloadedAndSectioned`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_TranscriptSegmentsCarryTimes`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_FeedLanguageStoredAndHinted`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_YouTubeCaptionsBecomeTimedTranscript`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_YouTubeEpisodeWithoutCaptionsListedNotSkipped`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_EpisodeSourceKeys`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_KnownEpisodeNotReprocessed`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_PublishedNeverDerivedFromOrder`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_NoLocalTranscriptionReportedNotFallback`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_NoEngineCalledWithoutEngine`
- planned: `test/integration/us0419_podcast_subscription_test.go::TestUS0419_UnsubscribeKeepsEpisodes`
