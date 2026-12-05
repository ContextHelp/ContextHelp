---
status: paper
---

# US-0422: Goal-to-Protocol Coaching Skill Over Scoped Compose

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md),
[Agents/LLMs/Tools](../../personas/agents-llms-tools.md)

---

## User Goal

As a knowledge worker, I want an agent skill (`skills/coach/`) that turns a goal into a protocol
where every recommendation cites a podcast or YouTube episode with verbatim quote and playback
timestamp, and hands off experiments and dated check-ins to external task tracking, without adding
custom coaching schema or binary subcommands to `ctxt`/`dpkms`.

---

## Context

Per [ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md), coaching is a
pure workflow skill under `skills/coach/` (with `catalog.json` following the catalog spec), not a
`dpkms` storage subsystem. There are zero `ctxt coach` binary verbs, zero custom `dpkms` coach
tables, and zero `DerivedTypes` (`protocol` / `experiment`) silos.

The skill drives `ctxt compose faq --about "<question>" --collection <show> --export json` and
`ctxt compose brief --about "<topic>" --collection <show> --export json` (via CLI or MCP
read-surface), enforces that every recommendation carries a verified quote and `[MM:SS]` or
`[HH:MM:SS]` anchor from compose output, flags missing evidence honestly, and delegates experiment
hypotheses, timeframes, and dated check-ins to external task tracking or user notes.

---

## Acceptance Criteria

- [ ] `skills/coach/` ships `SKILL.md` and `catalog.json` valid against
  `.github/catalog.schema.json`; zero `ctxt coach` binary subcommands, zero custom `dpkms` coach
  tables, and zero `DerivedTypes` silos exist
- [ ] Given a goal and target collection(s), the skill invokes `ctxt compose faq --about` and/or
  `ctxt compose brief --about` with `--collection <name>` and `--export json` (or MCP `compose`)
- [ ] Every protocol recommendation emitted by the skill cites at least one verified statement from
  compose JSON, including episode ID/title, verbatim quote, and `[MM:SS]`/`[HH:MM:SS]` anchor
- [ ] When compose returns zero verified statements for a goal sub-question, the skill reports the
  evidence gap explicitly and refuses to present uncited advice as grounded
- [ ] Multi-show goals query across named collections or a hand-picked `selection` collection while
  keeping each recommendation linked to its exact episode and timestamp
- [ ] Experiments (hypothesis, success criteria, timeframe, status) and dated check-ins delegate to
  external task tracking or user notes rather than custom `dpkms` object types
- [ ] Skill operates strictly through documented `ctxt` CLI (`--export json`) and MCP read-surface
  tools (ADR-068, ADR-077); zero private APIs or direct DB access
- [ ] Coach workflow schedules zero daemon background jobs and sends zero unsolicited notifications
- [ ] End-to-end agent run with `skills/coach/` against an indexed collection completes: goal ->
  scoped `compose --export json` -> timestamp-cited protocol -> external task handoff

---

## Spec Reference

Governed by [ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md) (`coach` as
pure skill, scoped compose); builds on US-0421, ADR-068, ADR-077.

---

## Implementation Notes

### Skill layout

```
skills/coach/
  catalog.json
  SKILL.md
```

### Driving commands

```
ctxt compose faq --about "sleep onset light exposure" --collection huberman-lab --export json
ctxt compose brief --about "caffeine cutoff protocol" --collection sleep-research --export json
```

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0422_...` under `## E2E Tests`.

---

## Related Stories

- [US-0421](../search/US-0421-cited-answers-across-episodes.md) -- scoped compose JSON output
- [US-0022](./US-0022-generate-brief-from-objects.md) -- native brief composition
- [US-0401](./US-0401-persistent-composed-pages.md) -- stored composed output

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Agents/LLMs/Tools](../../personas/agents-llms-tools.md)

---

## E2E Tests

- planned: `test/integration/us0422_coach_test.go::TestUS0422_SkillCatalogValidNoBinaryVerbs`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_SkillDrivesScopedComposeJSON`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_RecommendationsCiteQuoteTimestamp`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_EmptyEvidenceSurfacesGap`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_MultiShowSynthesisProvenance`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_ExperimentCheckinExternalHandoff`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_SkillUsesPublicCLIOrMCPOnly`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_NothingScheduledOrNotified`
- planned: `test/integration/us0422_coach_test.go::TestUS0422_EndToEndGoalToCitedProtocol`
