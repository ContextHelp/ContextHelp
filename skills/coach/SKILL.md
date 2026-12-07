---
name: coach
description: Turn goals into timestamp-cited protocols from scoped ctxt collections.
---

# Coach

Pure coaching workflow over ingested `ctxt` collections. Produces protocols where every
recommendation cites a verified passage quote and playback timestamp, and hands off experiments
and dated check-ins to external task tracking or user notes.

## Operating Surface

Use ONLY documented public `ctxt` CLI commands (`--format json` / `--export json`) or MCP
read-surface tools (`compose`, `consolidate`, `search`, `schema`).

| Stage | CLI Command | MCP Read-Surface Tool |
|---|---|---|
| Confirm corpus | `ctxt collection list --format json`, `ctxt collection show <name> --format json`, `ctxt feed list --format json` | `schema`, `search` |
| Goal interview | `ctxt compose faq --about "<goal>" --collection <name> --export json` | `compose` (`structure: "faq"`) or `consolidate` |
| Protocol synthesis | `ctxt compose brief --about "<goal + constraints>" --collection <name> --export json` | `compose` (`structure: "brief"`) |
| Multi-show scope | Repeat `--collection <a> --collection <b>` or target a `selection` collection | `compose` (`collections: ["a", "b"]`) |

Valid `--about` structures: `answer`, `brief`, `timeline`, `changes`, `comparison`, `faq`,
`decisions`, `conflicts`. Never invoke custom coaching binary verbs or undocumented endpoints.

## Workflow

### 1. Confirm Corpus

Verify the target show(s) or hand-picked `selection` collection exist and hold indexed episodes:

```bash
ctxt feed list --format json
ctxt collection list --format json
ctxt collection show <name-or-id> --format json
```

- Check member episode count before composing.
- Flag any caption-less episode (`no_transcript`) up front so the user knows its transcript is
  absent.
- For cross-show goals, confirm each named collection or verify a curated `selection` collection.
  Narrow to specific episodes with repeatable `--object <id>` when requested.

### 2. Goal Interview

Elicit the user's concrete goal, baseline, and constraints (schedule, equipment, exclusions).
Ground clarifying questions in the scoped corpus rather than generic coaching advice:

```bash
ctxt compose faq --about "<user goal>" --collection <name> --export json
```

Or via MCP `compose`:

```json
{"about": "<user goal>", "structure": "faq", "collection": "<name>"}
```

- Inspect `statements[]` and `threads[]` in the JSON output to identify key variables, caveats,
  and disagreements in the corpus.
- Ask 2–5 focused follow-up questions tied to those variables before drafting the protocol.

### 3. Cited Protocol Synthesis

Synthesize the protocol by running `brief` over the goal plus the user's constraints:

```bash
ctxt compose brief \
  --about "<goal + constraints>" \
  --collection <show-a> \
  --collection <show-b> \
  --export json
```

Or via MCP `compose`:

```json
{
  "about": "<goal + constraints>",
  "structure": "brief",
  "collections": ["<show-a>", "<show-b>"]
}
```

Apply these strict grounding rules to every statement in `statements[]`:

1. **Mandatory citation:** every protocol recommendation MUST cite at least one verified
   `statements[].evidence[]` item containing:
   - Episode ID and title (`object_id`, `title`)
   - Verbatim passage quote (`quote`, verified at `quote_start`..`quote_end`)
   - Citation ref marker `[ref:<objectID>#<claimNodeID>]` (or `[ref:<objectID>]` when `claim_id`
     is empty)
   - Playback timestamp anchor `[MM:SS]` or `[HH:MM:SS]` (`timestamp`)
2. **Preserve multi-show provenance:** keep each recommendation tied to its exact source episode
   ID, title, quote, and timestamp. Never conflate quotes or timestamps across episodes or shows.
3. **Preserve conflicts:** when `threads[]` reports contradicting or updated claims, present both
   sides with each side's episode citation and timestamp; never fabricate a resolution.
4. **Honest evidence gaps:** if compose returns zero verified statements (`statements: []` or
   `warnings` contains `empty_set`) for the goal or any sub-question, state the evidence gap
   explicitly and refuse to emit uncited advice as grounded.

### 4. External Experiment & Check-In Handoff

Convert grounded protocol steps into time-bounded experiments handed off outside `ctxt`/`dpkms`:

- Define each experiment with:
  - `hypothesis`: testable prediction linked to protocol step(s)
  - `success_criteria`: observable metric or pass/fail threshold
  - `timeframe`: start date, duration, and end date
  - `status`: `planned` | `active` | `completed` | `paused`
  - `citations`: exact `[ref:<objectID>#<claimNodeID>]` and `[MM:SS]`/`[HH:MM:SS]` anchors from
    the composed protocol
  - `check_ins`: dated review milestones (e.g., Day 7, Day 14) with review prompts
- Write experiments and dated check-ins to the user's external task tracker (CLI task manager,
  issue tracker, calendar) or plain Markdown notes.

## Hard Boundaries

- **Zero custom storage:** do not create custom `dpkms` coach tables, protocol/experiment object
  types, or `DerivedTypes` exclusion silos.
- **Zero background scheduling:** schedule zero daemon background jobs, zero `dpkms` reminders,
  and send zero unsolicited notifications.
- **Read-only substrate:** read strictly via documented `ctxt` CLI flags (`--format json`,
  `--export json`) and MCP read-surface tools (`compose`, `consolidate`, `search`, `schema`).
  Never access storage files directly or call undocumented internal routes.
