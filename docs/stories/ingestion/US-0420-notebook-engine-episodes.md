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

By default ctxt transcribes RSS audio itself and adds that text to the engine as a text source; a per-show `transcript: engine` setting hands the engine the audio instead. YouTube episodes have no local path, so the engine fetches the transcript from the URL. Engine transcripts carry no timestamps.

An engine is hosted unless every model endpoint it uses is local. A hosted engine needs two explicit grants (hosted use; audio upload per show), receives only public material, and is refused while the daemon is offline. A dead session, an exhausted quota or an unreachable engine pauses work; it never drops it.

---

## Acceptance Criteria

- [ ] With a self-hosted engine configured and ready, a new episode is added to the show's notebook as a text source holding exactly the stored transcript string
- [ ] An episode is stored as transcript only once its engine source is `ready`; while it is `pending` or `processing` no empty transcript is stored
- [ ] The per-episode guide is stored with provenance naming the driver (`provider`), the engine version, and `origin: engine`
- [ ] In `transcript: engine` mode the text pulled back is stored with provenance `origin: engine`, a `text_hash`, and no time-coded sections
- [ ] A YouTube episode is added by URL; its transcript comes from the engine with `origin: engine` and no time-coded sections; a video the engine cannot fetch stays unprocessed and shows the engine's reason (`fetch_failed` or `unknown`)
- [ ] A failed source shows its reason code (`too_large`, `fetch_failed`, `unsupported_kind`, `unconfirmed`, `unknown`) in the episode's status
- [ ] With a hosted engine and no hosted-use grant, no call reaches the engine and the episode shows a refusal naming the command that records the grant
- [ ] Audio is never uploaded to a hosted engine without the audio-upload grant of that show; with only the hosted-use grant, the transcript is added as text and the audio stays local
- [ ] An object of class `private`, or carrying a content class, is never sent to a hosted engine; the episode shows the refusal
- [ ] An open-notebook configured with a cloud model endpoint is treated as hosted and needs the same grants; with all endpoints local it needs none
- [ ] The backend value `auto` never selects the hosted engine
- [ ] While the daemon is offline, no URL source is added to any engine and no hosted call is made; the episode shows "offline" as its reason
- [ ] Over budget: when the engine reports quota exhausted, the episode shows state "waiting", the reason "engine quota exhausted", and the reset time; the work is not recorded as skipped
- [ ] Signed out: when the hosted session is dead, the episode shows state "waiting", the reason "engine session expired", and the one command to run; queued work stays queued, and hosted calls stay refused until a readiness check passes
- [ ] Unreachable: when the engine cannot be reached, the episode shows state "waiting" with the reason; no engine copy is left half-recorded
- [ ] Once the condition clears, waiting episodes complete without being re-submitted
- [ ] After an unconfirmed write, the driver lists the notebook's sources before any retry, and a source that landed is not added twice
- [ ] If transcription is configured as `local` and no local backend exists, the episode is reported as a configuration error; the engine is not asked to transcribe instead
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

```
ctxt consent grant ctxt.notebook.hosted_use
ctxt consent grant ctxt.notebook.audio_upload --subject <show-id>
```

### Status

`ctxt feed episodes <show>` lists each episode with state (`done`, `waiting`, `failed`, `refused`) and a reason string.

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
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_YouTubeFetchedByEngine`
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
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_WaitingWorkResumesUnprompted`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_UnconfirmedWriteListsBeforeRetry`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_LocalTranscriptNeverFallsBackToEngine`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_SecondShowReusesStoredTranscript`
- planned: `test/integration/us0420_notebook_episodes_test.go::TestUS0420_EngineOutputAlwaysHasProvenance`
