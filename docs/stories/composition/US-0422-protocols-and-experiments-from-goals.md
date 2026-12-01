---
status: paper
---

# US-0422: Turn a Goal into a Cited Protocol and Track Experiments

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md), [Agents/LLMs/Tools](../../personas/agents-llms-tools.md)

---

## User Goal

As a knowledge worker, I want to turn a goal into a protocol in which every recommendation cites an episode, and track each recommendation as an experiment with dated check-ins, so that I can act on what I learned and see what worked. As an agent driven by a skill, I want to do all of it through the command line with structured output.

---

## Context

A protocol is a goal plus recommendations. The caller, a person or a program, supplies each recommendation's text and names the answer statements (US-0421) whose citations it carries; `coach` copies those citations onto the recommendation and composes nothing itself. A recommendation without a returned, verified source is opinion, so a recommendation must carry at least one resolved citation that is not stale; the write is refused otherwise. A recommendation whose citations have all gone stale is flagged `needs_review`, not hidden.

An experiment tests one or more recommendations: a hypothesis, success criteria, a timeframe, a status, and an append-only log of check-ins. Nothing schedules a reminder or computes a review interval; a check-in exists when a person or a program writes one. Protocols, experiments and answers are a closed derived set: never embedded as knowledge, absent from default search, and no pipeline runs on them (ADR-088).

The agent flow is skill-driven: a skill calls the CLI, reads JSON, and writes check-ins. It uses no private interface.

---

## Acceptance Criteria

- [ ] `ctxt coach protocol create --goal "<goal>" --recommendation "<text>" --cites <answer-id>:<statement>...` creates a protocol that stores the goal and the recommendation, and links to the answers named
- [ ] Every recommendation in the stored protocol carries the citations copied from the answer statements it named, and `protocol show` lists the cited episode and the passage or pointer state of each
- [ ] A recommendation whose named statements carry no citation, or only unresolved ones, is refused at write time, and the protocol is not stored in a partial state
- [ ] A recommendation whose citations have all gone stale is flagged `needs_review` on read, and remains listed
- [ ] A recommendation that rests only on item-level pointer citations, if stored, carries the flag `pointer_only` when shown; one with a passage citation does not
- [ ] `ctxt coach experiment create --protocol <id> --tests <recommendation-id>...` creates an experiment that references the protocol and names the recommendations it tests
- [ ] An experiment stores hypothesis, success criteria, `starts_on`, `ends_on`, and a `status` limited to `planned`, `running`, `done`, `abandoned`; any other status is rejected
- [ ] `ctxt coach checkin <experiment-id> --note "<text>"` appends a check-in with its date; the dated check-ins list in order
- [ ] An existing check-in is never edited or removed; a second check-in on the same day is a new entry
- [ ] Creating an experiment or a check-in schedules nothing and sends no notification
- [ ] Protocols and experiments are absent from default search and `find` results, are never embedded as knowledge, and show in their own list verbs
- [ ] Every `coach` verb accepts `--output json`; errors are structured with a stable code, and a refusal exits nonzero with no partial write
- [ ] An agent, run from a skill with only CLI access, completes the cycle: create protocol, create experiment, append a check-in, read the experiment back with its check-ins in order

---

## Spec Reference

Governed by ADR-088 (notebook engine provider): `coach` shapes, derived types, and citations.

---

## Implementation Notes

### CLI surface

```
ctxt coach protocol create --goal "sleep better" --recommendation "<text>" --cites <answer-id>:<statement>
ctxt coach protocol show <protocol-id> --output json
ctxt coach experiment create --protocol <id> --tests <rec-id> --starts-on 2026-12-08 --ends-on 2027-01-05
ctxt coach checkin <experiment-id> --note "week 1: ..."
ctxt coach experiment show <experiment-id> --output json
```

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0422_...` under the E2E Tests list below.

---

## Related Stories

- [US-0421: Ask a Show or a Collection and Get Cited Answers](../search/US-0421-cited-answers-across-episodes.md) -- the answers a protocol is drawn from
- [US-0022: Generate Brief from Objects](./US-0022-generate-brief-from-objects.md) -- composition from objects
- [US-0401: Persistent Composed Pages](./US-0401-persistent-composed-pages.md) -- stored composed output

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Agents/LLMs/Tools](../../personas/agents-llms-tools.md)

---

## E2E Tests

- planned: `test/integration/us0422_coach_test.go::TestUS0422_ProtocolStoresGoalAndAnswerLinks`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_EveryRecommendationCitesEpisode`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_UncitedRecommendationRefusedNoPartialProtocol`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_AllStaleFlaggedNeedsReview`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_PointerOnlyRecommendationFlagged`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_ExperimentReferencesProtocolAndRecommendations`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_ExperimentFieldsAndStatusVocabulary`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_CheckinAppendsWithDate`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_CheckinsAppendOnly`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_NothingScheduledOrSent`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_DerivedTypesOutOfSearchAndEmbedding`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_JSONOutputAndStructuredErrors`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_AgentCycleThroughCLI`
