---
status: paper
---

# US-0421: Ask a Show or a Collection and Get Cited Answers

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md)

---

## User Goal

As a knowledge worker, I want to ask a question across a whole show, or across a hand-picked set of episodes, and get a stored answer whose citations point at the cited place in each transcript, so that I can check what was actually said.

---

## Context

ctxt search finds objects; it does not answer a question across many long sources. A notebook engine can, with citations (ADR-088). What ctxt stores and shows is never above what it verified. A citation is a passage only if the cited text occurs exactly once in the stored transcript (ties broken by engine offsets only for kinds whose offsets were measured to index the text). Otherwise it is a pointer to the episode: "the engine pointed to this source", with no quote. A citation whose engine source matches no source in the notebook is unresolved and reported as uncited.

The quotation shown is cut from ctxt's stored text at the recorded offsets, never the engine's typed copy. Each ask is independent; there are no follow-up turns. When the transcript came from the engine, a passage check proves the engine quoted its own text and is described that way.

---

## Acceptance Criteria

- [ ] `ctxt ask <show> "<question>"` returns an answer and stores it, recording the question, driver, engine version, collection, time, and the episodes asked
- [ ] For each notebook the ask covers, one engine question is sent; the stored answer lists the notebooks asked, in order, and each notebook it did not ask with the reason
- [ ] A hand-picked collection can be asked; only its episodes are in scope, and an episode outside it is never cited
- [ ] `ctxt ask <collection> "<question>" --episode <episode-id>...` limits the ask to those episodes; if the engine cannot restrict an ask to a subset, the ask is refused with a message and is never widened to the whole notebook
- [ ] A passage citation shows the quotation cut from the stored transcript at the recorded offsets, and its offsets index the stored string exactly
- [ ] A stored passage citation names the episode object, the episode's section node that contains the passage, and the offsets; the stored text of that episode at those offsets equals the cited text; for a time-coded transcript the segment-offset table maps the offsets to a segment start time
- [ ] A cited text that occurs more than once, and cannot be settled by the engine's offsets, is stored and shown as a pointer to the episode with no quotation
- [ ] A pointer citation reads "the engine pointed to this source"; it names the episode object, carries no offsets and no quotation, and is never shown as a passage
- [ ] A citation whose engine source matches no source in the notebook is not dropped: it is reported as unresolved, the statement shows "uncited", and the answer output gives the count of unresolved citations
- [ ] An answer with no citations at all is stored and shown, marked "no citations", not as an error
- [ ] A notebook of the collection that is not asked is never silently omitted: it appears in the answer as "not asked: <reason>"
- [ ] The question is redacted before it leaves the machine; a secret typed into a question is absent from what the engine received, and the stored redaction count is nonzero
- [ ] With a hosted engine and no hosted-use grant, no call reaches the engine and the ask shows the refusal naming `dpkms consent grant ctxt.notebook.hosted_use --subject <driver>`
- [ ] An engine failure (signed out, over budget, unreachable) yields an error that gives the reason; no partial answer is stored as complete
- [ ] If the episode transcript later changes, the answer's citation reads as from an earlier text, and its stored quotation is unchanged
- [ ] The stored answer is marked as model-written, and is absent from default search and `find` results and from knowledge embeddings; its own list verb shows it
- [ ] A clear language mismatch between answer and requested language adds `language_mismatch` to the answer's warnings; a short answer is never flagged

---

## Spec Reference

Governed by ADR-088 (notebook engine provider): citations, answer and citation storage, collections, language.

---

## Implementation Notes

### CLI surface

```
ctxt ask <show-or-collection> "<question>"
ctxt ask <collection> "<question>" --episode <episode-id> --output json
ctxt answers list
ctxt answers show <answer-id>
```

### Citation states

`passage` (verified, quoted), `item` (pointer), `unresolved` (reported as uncited), and `stale` (computed on read).

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0421_...` under the E2E Tests list below. Engines are replaced by the stub backend or recorded cassettes.

---

## Related Stories

- [US-0016: Natural Language Search](./US-0016-natural-language-search.md) -- search over objects, which asks do not replace
- [US-0021: Search with Result Explanation](./US-0021-search-with-result-explanation.md) -- explanation of results
- [US-0420: Add Episodes to a Notebook Engine and Pull Back Transcript and Guide](../ingestion/US-0420-notebook-engine-episodes.md) -- the notebooks asked
- [US-0422: Turn a Goal into a Cited Protocol and Track Experiments](../composition/US-0422-protocols-and-experiments-from-goals.md) -- builds on stored answers

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)

---

## E2E Tests

- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_AskStoresAnswerWithContext`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_OneEngineAskPerNotebookCovered`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_HandPickedCollectionScopesAsk`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_NoSubsetSupportRefusedNotWidened`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_PassageQuoteCutFromStoredText`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_PassageNamesEpisodeSectionAndOffsets`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_AmbiguousPassageBecomesPointer`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_PointerNeverShownAsPassage`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_UnresolvedCitationReportedNotDropped`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_NoCitationsStoredAndMarked`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_UnaskedNotebookListedWithReason`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_QuestionRedactedBeforeSend`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_HostedWithoutGrantRefused`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_EngineFailureGivesReasonNoPartialAnswer`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_ChangedTranscriptMarksCitationEarlier`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_AnswerMarkedModelWrittenAndOutOfSearch`
- planned: `test/integration/us0421_cited_answers_test.go::TestUS0421_LanguageMismatchWarning`
