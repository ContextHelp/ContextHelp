---
status: paper
---

# US-0420: Add Episodes to a Notebook Engine and Pull Back Transcript and Guide

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md), [Operations](../../personas/operations.md)

---

## User Goal

As a knowledge worker, I want my show's episodes added to a notebook engine so that the transcript and a per-episode guide come from it, with the engine named as their origin, and I want to see why work is waiting when the engine is over budget, signed out, or unreachable, so that nothing is silently lost and nothing leaves my machine without my say-so.

---

## Context

ADR-088 adds a `notebook` provider role with drivers for a hosted engine (Google NotebookLM through the user's own account) and a self-hosted one (open-notebook). ctxt stays the system of record: whatever an engine returns is stored as text representations with provenance, so an engine or account can vanish without knowledge loss.

By default ctxt transcribes RSS audio itself and adds that text to the engine as a text source; a per-show `transcript: engine` setting hands the engine the audio instead. A YouTube episode's transcript comes first from its captions (US-0419) and is added to the engine as text; an engine fetches a YouTube transcript from the URL only when the show's `transcript` setting is `engine`, or is `local_or_engine` and the video has no captions. Engine transcripts carry no timestamps.

An engine is hosted unless every model endpoint it uses is local. A hosted engine needs the hosted-use grant, receives only public material, and is refused while the daemon is offline; audio upload needs its own grant for the show, and only in `transcript: engine` mode. Work that cannot run now waits in a recorded state and resumes by itself (ADR-088, waiting work); it is never dropped.

---

## Acceptance Criteria

- [ ] With a self-hosted engine configured and ready, a new episode is added to the show's notebook as a text source holding exactly the stored transcript string
- [ ] An episode is stored as transcript only once its engine source is `ready`; while it is `pending` or `processing` no empty transcript is stored
- [ ] The per-episode guide is stored with provenance naming the driver (`provider`), the engine version, and `origin: engine`
- [ ] In `transcript: engine` mode the text pulled back is stored with provenance `origin: engine`, a `text_hash`, and no time-coded sections
- [ ] With the default `transcript` setting, a YouTube episode with captions is added to the engine as a text source holding the caption transcript, and no URL is sent to the engine
- [ ] With `transcript: local` (the default) a YouTube video with no captions is stored with the no-transcript state and the reason `no captions`, and no engine call is made
- [ ] With `transcript: local_or_engine` a YouTube video with no captions is added to the engine by URL (a hosted engine also needs the hosted-use grant); the pulled-back transcript has `origin: engine` and no time-coded sections; a video the engine cannot fetch stays unprocessed and shows the engine's reason (`fetch_failed` or `unknown`)
- [ ] With `transcript: local_or_engine`, a hosted engine, and no hosted-use grant, a caption-less video is stored with the no-transcript state and the reason `no hosted-use grant`; with the daemon offline the reason is `offline`
- [ ] A failed source shows its reason code (`too_large`, `fetch_failed`, `unsupported_kind`, `unconfirmed`, `unknown`) in the episode's status
- [ ] With a hosted engine and no hosted-use grant, no call reaches the engine and the episode shows state `refused` with the command `dpkms consent grant ctxt.notebook.hosted_use --subject <driver>`
- [ ] In `transcript: engine` mode, audio is never uploaded to a hosted engine without the audio-upload grant of that show's own feed collection; with only the hosted-use grant, the transcript is added as text and the audio stays local
- [ ] An object of class `private`, or carrying a content class, is never sent to a hosted engine; the episode shows the refusal
- [ ] An open-notebook configured with a cloud model endpoint is treated as hosted and needs the same grants; with all endpoints local it needs none
- [ ] The backend value `auto` never selects the hosted engine
- [ ] While the daemon is offline, no URL source is added to any engine (a loopback one included) and no hosted call is made; the episode shows state `waiting` with the reason `offline`
- [ ] Over budget: when the engine reports quota exhausted, the episode's recorded state is `waiting` with the reason `quota_exhausted` and `retry_after` set to the reset time; `ctxt feed episodes` shows them; the work is not recorded as skipped
- [ ] Signed out: when the hosted session is dead, the episode's state is `waiting` with the reason `session_expired` and the command to run; hosted calls stay refused until a readiness check passes
- [ ] Unreachable: when the engine cannot be reached, the episode's state is `waiting` with the reason `engine_unreachable`, `attempts` increases, and the next try is no sooner than 2^attempts minutes, capped at one hour; no engine copy is left half-recorded
- [ ] The recorded state survives a daemon restart: after a restart the `waiting` rows are still present with their reasons
- [ ] Resuming: after the condition clears, the sweep re-enqueues each `waiting` row without re-submission, on any of its triggers (daemon start, a passing readiness check after a failure, a recorded grant, the earliest `retry_after`, or the hourly tick); the episode then reaches `done`
- [ ] A `refused` row is not retried by the hourly tick; recording the missing grant re-enqueues it
- [ ] After an unconfirmed write, the driver lists the notebook's sources before any retry, and a source that landed is not added twice
- [ ] If transcription is configured as `local` and no local backend exists, the episode is `failed` with the reason `configuration`; the engine is not asked to transcribe instead
- [ ] An episode held by a second show's notebook costs one source add of the stored transcript, with no download or transcription
- [ ] Engine output is never stored as knowledge without provenance: no stored representation from an engine lacks `provider`, `origin`, and `text_hash`

---

## Spec Reference

Governed by ADR-088 (notebook engine provider): driver interface and typed errors, transcript source, authentication, egress and consent, and collections.

---

## Implementation Notes

### Configuration

```yaml
providers:
  notebook:
    backend: open-notebook   # or notebooklm; none by default
```

### Grants

Grants live with the daemon, and `ctxt` is an API-only client, so they are recorded on the daemon host:

```
dpkms consent grant ctxt.notebook.hosted_use --subject notebooklm
dpkms consent grant ctxt.notebook.audio_upload --subject <show-collection-id>
dpkms consent revoke ctxt.notebook.audio_upload --subject <show-collection-id>
dpkms consent list
```

### Status

`ctxt feed episodes <show>` lists each episode with state (`done`, `waiting`, `failed`, `refused`) and a reason (`quota_exhausted`, `session_expired`, `engine_unreachable`, `offline`, an engine reason code, or `configuration`).

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0420_...` under the E2E Tests list below. Engines are replaced by the stub backend or recorded exec and HTTP cassettes; no live engine is used.

---

## Related Stories

- [US-0419: Subscribe to a Podcast and Get Transcribed Episodes Locally](./US-0419-podcast-subscription-local-transcripts.md) -- the engine-free path
- [US-0007: Feed Ingestion and Sync](./US-0007-feed-ingestion-and-sync.md) -- subscription and sync
- [US-0421: Ask a Show or a Collection and Get Cited Answers](../search/US-0421-cited-answers-across-episodes.md) -- asks over the same notebooks

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Operations](../../personas/operations.md)

---

## E2E Tests

- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_EpisodeAddedAsTextSource`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_NoTranscriptStoredUntilReady`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_GuideProvenanceNamesEngine`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_EngineTranscriptHasNoTimes`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_YouTubeCaptionsAddedAsText`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_YouTubeNoCaptionsStaysLocalByDefault`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_YouTubeNoCaptionsLocalOrEngine`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_YouTubeNoCaptionsNeedsGrantAndOnline`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_FailedSourceShowsReason`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_HostedWithoutGrantRefused`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_AudioNeedsOwnGrant`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_PrivateNeverReachesHosted`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_CloudModelEngineCountsAsHosted`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_AutoNeverPicksHosted`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_OfflineRefusesEngineCalls`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_OverBudgetWaitsAndSaysWhy`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_SignedOutWaitsWithCommand`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_UnreachableWaitsAndSaysWhy`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_WaitingStateSurvivesRestart`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_WaitingWorkResumesUnprompted`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_RefusedRowResumesOnGrant`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_UnconfirmedWriteListsBeforeRetry`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_LocalTranscriptNeverFallsBackToEngine`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_SecondShowReusesStoredTranscript`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_EngineOutputAlwaysHasProvenance`
