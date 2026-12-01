# `ctxt compose`

Two modes. `--about "<question>"` asks dpkms to write the topic as a structured document in the instance's language: the statements of every related object in every language, each credited to its original passage quoted verbatim ([ref:object#claim]), contradictions shown with both sides and never resolved. Without `--about`, `brief`, `plan`, `summary` and `draft` are rendered locally from recent objects with inline `[ref:ID]` citations.

## Execution Profile

- **Side effect**: `write`
- **Idempotency**: `no` — the model's wording differs across runs; the quotes and credits do not.

## Usage & Flags

```bash
ctxt compose [<answer|brief|timeline|comparison|faq|decisions|conflicts>] --about "<question>" [flags]
ctxt compose <brief|plan|summary|draft> [flags]
```

### `--about` (written by the instance's language model)

| Flag | Default | Purpose |
|---|---|---|
| `--about <text>` | `""` | The question or topic; the structure is chosen from it by rule when none is named |
| `--language <code>` | instance's | Output language (`en fr es de it ar pt`) |
| `--budget <usd>` | `0.25` | Most to spend at a hosted model (`knowledge.compose.budget_usd`) |
| `--dry-run` | `false` | Plan and price with no model call: structure and why, entities, statements, calls, input tokens, model, cost, refusal |
| `--tagged`, `--since`, `--until` | | Narrow the search that seeds the set |

Exit 2: unknown structure, unsupported language, hosted model unpriced or over budget. Exit 70: no usable language model, or `local_only` with a hosted one (the fix is in the error). Exit 5: a hosted writer is denied for this viewer. Notices on stderr say what the document leaves out. `--format json` returns `text`, `statements` (with `evidence` quote and offsets), `threads`, `warnings`, `plan`, `model` and `cost_usd`.

### Local mode (no model)

| Flag | Default | Purpose |
|---|---|---|
| `--tagged <expr>` | `[]` | Tag filter (`+required,boost,-excluded`; repeatable, e.g. `--tagged +a,b,+c`) |
| `--mention <ref>` | `""` | Focus on one mention (`@ns.slug` or `ctxt://` URI) |
| `--since <expr>` | `""` | Start window (ISO date or relative duration, e.g. `30d`) |
| `--until <expr>` | `""` | End window (ISO date or relative duration) |
| `--output-file <path>` | `""` | Write composition to file |
| `--export <fmt>` | `markdown` | Output format: `markdown` or `json` (includes structured citations) |
| `--no-citations` | `false` | Disable inline `[ref:ID]` citations |

## Agent Recipes

```bash
# A fact lookup with its sources; structure chosen from the question
ctxt compose --about "How tall is the Eiffel Tower?"

# What changed, in French whatever the instance language
ctxt compose timeline --about "Eiffel Tower height" --language fr

# What would it do and cost?
ctxt compose conflicts --about "Louvre visitor figures" --dry-run

# Executive brief requiring tags a and c, ranking b first, last 30 days
ctxt compose brief --tagged +a,b,+c --since 30d --export json

# Action plan scoped to a mention
ctxt compose plan --mention @project.signup-redesign --output-file plan.md

# Draft exported as JSON with structured citations
ctxt compose draft --tagged launch --output-file launch.json --export json
```

## Gotchas & Next Steps

- Confirm ingestion jobs finished before composing (`ctxt job list --state running`, [job.md](job.md)).
- Keep citations enabled in agent workflows so claims trace to source object IDs. With `--about` they cannot be turned off: every quote and credit comes from the stored claims, not from the model.
- A contradiction prints both sides; read `warnings` and the `not checked for conflicts` line: links may not cover every claim.
- Next: verify underlying context ([find.md](find.md), [list.md](list.md)) or inspect output ([show.md](show.md)).
