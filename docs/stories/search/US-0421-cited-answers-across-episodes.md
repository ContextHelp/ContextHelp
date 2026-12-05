---
status: paper
---

# US-0421: Cited Answers Across Episodes via Scoped Compose

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md),
[Agents/LLMs/Tools](../../personas/agents-llms-tools.md)

---

## User Goal

As a knowledge worker, I want to ask questions across a podcast show, YouTube channel, hand-picked
collection, or specific episodes via `ctxt compose --about` and get grounded answers with verbatim
quotes, rune offsets, and `[MM:SS]`/`[HH:MM:SS]` playback timestamps, so I can verify every claim.

---

## Context

`ctxt search` locates matching objects; answering a question across multi-hour transcripts needs
verified claim consolidation and scoped composition
([ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md), ADR-087). Long
transcripts run windowed entity extraction (`knowledge.entities.max_windows`) and long-media claim
budgets (`knowledge.claims.long_max_windows=60`, `knowledge.claims.long_max_claims=160`) so
passages hours into an interview become verified claim nodes.

`consolidate` and `compose --about "<question>"` accept `--collection <show-or-collection>` and
`--object <id>` across CLI, REST API, and MCP (ADR-068). Every rendered statement carries verbatim
passage quotes verified against stored transcript text (`Claim.Verify`) at recorded rune offsets,
mapped via the episode's segment-offset map to `[MM:SS]` or `[HH:MM:SS]` timestamp anchors.

---

## Acceptance Criteria

- [ ] `ctxt compose faq --about "<question>" --collection <show-or-collection>` (and `brief`)
  returns native ADR-087 statements grounded solely in episodes of that collection
- [ ] Strict collection scope: episodes outside the named `feed` or `selection` collection never
  enter retrieval or citations, even when textually relevant to the question
- [ ] `--object <id>` (repeatable) restricts `compose --about` to those episodes alone; unknown or
  out-of-collection object IDs fail loudly and never widen scope
- [ ] Every rendered statement cites a verbatim quote cut from stored transcript `Content` at
  recorded rune offsets and verified by `Claim.Verify`; uncited claims never render as verified
- [ ] Timestamp anchors: compose resolves each quote's rune offset through the segment-offset map
  into `[MM:SS]` (under 1 hour) or `[HH:MM:SS]` (1 hour+) alongside episode ID and title
- [ ] Long-transcript windowing: multi-hour episodes extract entities across
  `knowledge.entities.max_windows` and claims under `knowledge.claims.long_max_windows=60` /
  `long_max_claims=160`, making passages past hour 2 retrievable and citable
- [ ] `consolidate --collection <show-or-collection>` (and `--object <id>`) consolidates claims
  strictly within the requested collection or object set
- [ ] `--export json` outputs structured statements with verbatim quotes, episode object IDs,
  rune offsets (`quote_start`, `quote_end`), `start_ms`, and formatted timestamp anchors
- [ ] REST API (`/api/v1/compose`, `/api/v1/consolidate`) and MCP `compose` tool accept
  `collection` and `object` scope filters with identical isolation and timestamp output
- [ ] Caption-less episodes (`no_transcript`) and empty collections return honest empty-evidence
  output with zero fabricated quotes
- [ ] Re-derivation (ADR-086) supersedes changed transcript representation nodes (`superseded_by`);
  `representation.Ordered`, chunker, and reanalysis skip superseded nodes while keeping prior
  hashes and offsets auditable
- [ ] Cross-language compose respects `doc_language` and effective output language (ADR-087) while
  keeping verbatim quotes in their original transcript language

---

## Spec Reference

Governed by [ADR-088](../../decisions/ADR-088-podcast-youtube-ingest-and-collections.md) (long
transcript extraction, collection-scoped consolidate/compose, timestamp anchors) and ADR-087.

---

## Implementation Notes

### CLI surface

```
ctxt consolidate --collection huberman-lab
ctxt compose faq --about "morning light viewing protocol" --collection huberman-lab
ctxt compose brief --about "caffeine timing" --collection sleep-research --export json
ctxt compose faq --about "adeno-receptor timing" --collection huberman-lab --object <ep-id>
```

### REST & MCP parity

- `POST /api/v1/compose` and `POST /api/v1/consolidate` accept `collection` and `objects[]`.
- MCP `compose` tool (ADR-068) exposes matching `collection` and `object` filter parameters.

---

## E2E Test Checklist

One planned test per criterion, in order, named `TestUS0421_...` under `## E2E Tests`.

---

## Related Stories

- [US-0016](./US-0016-natural-language-search.md) -- object search
- [US-0419](../ingestion/US-0419-podcast-subscription-local-transcripts.md) -- timed ingest
- [US-0420](../ingestion/US-0420-selective-episodes-and-collections.md) -- `feed` & `selection`
- [US-0422](../composition/US-0422-protocols-and-experiments-from-goals.md) -- coach skill

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Agents/LLMs/Tools](../../personas/agents-llms-tools.md)

---

## E2E Tests

- planned: `test/integration/us0421_compose_test.go::TestUS0421_ComposeAboutCollectionGrounded`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_CollectionScopeExcludesOutside`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_ObjectFilterRestrictsScope`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_VerbatimQuoteMatchesOffsets`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_TimestampAnchorsMMSSAndHHMMSS`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_LongTranscriptCitesLatePassages`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_ConsolidateRespectsScope`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_ExportJSONOffsetsAndTimestamps`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_RESTAndMCPParityForScope`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_EmptyOrNoTranscriptEmptyEvidence`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_SupersededTranscriptSkipped`
- planned: `test/integration/us0421_compose_test.go::TestUS0421_CrossLanguageKeepsQuoteLang`
