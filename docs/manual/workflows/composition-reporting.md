# Workflow: Composition and Reporting (named types)

## Goal

Convert retrieved knowledge into usable deliverables (briefs, plans, summaries, drafts) with clear provenance.

`ctxt content` is the one generation command. This chapter covers its named types. A free instruction is in [`content-free-prompt.md`](./content-free-prompt.md) and a template in [`content-template-fill.md`](./content-template-fill.md). `ctxt compose` is a permanent alias of `ctxt content`: same flags, no deprecation notice.

A named type is written by the model of `providers.content` (`providers.llm` when that is unset) on the dpkms instance, from the objects the scope selects, citing each claim as `[ref:ID]`. With no usable model, or when the model cannot be reached or fails, the type falls back to a deterministic listing of the sources, marked degraded on stderr with the reason. `--no-llm` asks for that listing on purpose.

| Type | What the model is asked for |
|---|---|
| `brief` | the decisions made and the open items, in short sections |
| `plan` | ordered actions, each with an owner when the sources name one |
| `summary` | a faithful condensation that adds no claim |
| `draft` | publish-ready prose |

## Scope

- Briefs, plans, timelines, stakeholder analysis, impact assessments, recommendations
- Export and sharing
- Custom templates

## Primary stories

- `US-0022` to `US-0026`
- `US-0056` to `US-0060`
- `US-0024`, `US-0040`

## Prerequisites

1. Relevant content is already ingested and searchable.
2. You can identify source scope via `ctxt list`/`ctxt find`.
3. You know the output type required (`brief`, `plan`, `summary`, `draft`).
4. A scope: at least one of `--tagged`, `--mention`, `--since`/`--until`, `--source`, `--session`, `--id`, `--query`. A command with none is a usage error (exit 2); there is no silent "everything".

## Procedure

### Step 1: Define source scope before composing

Identify candidate content:

```bash
ctxt find "checkout redesign decisions" --limit 10
ctxt list --q "tag=in=(checkout,decision)" --limit 20
```

Inspect key objects:

```bash
ctxt open <object_id>
```

### Step 2: Generate the right composition type

Brief:

```bash
ctxt content brief --tagged checkout,pricing --since 2026-02-01
```

Plan:

```bash
ctxt content plan --mention @project.checkout-redesign --since 2026-02-01
```

Summary:

```bash
ctxt content summary --tagged onboarding --since 2026-02-01
```

Draft:

```bash
ctxt content draft --tagged launch --since 2026-02-01
```

### Step 3: Write output to artifacts

```bash
ctxt content brief --tagged checkout,pricing --since 2026-02-01 --output-file checkout-brief.md
ctxt content plan --mention @project.checkout-redesign --since 2026-02-01 --output-file checkout-plan.md
```

A listing without the model, for scripts that read the old `## <id>` sections:

```bash
ctxt content brief --tagged checkout --no-llm
```

### Step 4: Validate provenance and coverage

1. Check that major claims map back to known source objects.
2. Verify coverage of key stakeholders, decisions, and actions.
3. Regenerate with tighter filters if content is too generic.

### Step 5: Share or convert output

Primary output is Markdown via `--output-file`.

If PDF is required and your environment has conversion tooling:

```bash
pandoc checkout-brief.md -o checkout-brief.pdf
```

## Iteration pattern

1. Compose from broad scope.
2. Review and identify weak sections.
3. Tighten source filters (`--tagged`, `--mention`, `--since`).
4. Regenerate and compare.

## Outputs to validate

- Provenance links for each major claim
- Output format compatibility (Markdown/PDF)
- Stakeholder and decision coverage completeness
- Deliverable is actionable for target audience

## Common failure modes

### Output is too generic

- Narrow source scope with stronger filters.
- Compose separately per subtopic instead of one broad document.

### Missing key stakeholder or decision

- Add mention-based filters and regenerate.
- Validate source ingestion and enrichment completeness first.

### Inconsistent output style across runs

- Standardize profile, time window, and tag set before each run.
- Persist command invocations in team runbooks for repeatability.

## Related references

- [`content-free-prompt.md`](./content-free-prompt.md) — a free instruction, formats, `--save`, privacy
- [`content-template-fill.md`](./content-template-fill.md) — fill a template from your knowledge
- [`../reference/api-cli-reference.md`](../reference/api-cli-reference.md)
- [`./search-retrieval.md`](./search-retrieval.md)
- [`../troubleshooting/faq.md`](../troubleshooting/faq.md)
