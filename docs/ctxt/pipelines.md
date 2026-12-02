# Pipelines

Pipelines are the core processing units of ContextHelp. They transform raw, unstructured input into structured knowledge by applying ordered tasks such as inference, AI enrichment, metadata extraction, mention extraction, registry alignment, tagging, weighting, decision synthesis, and background job scheduling.

Pipelines are modular, deterministic and registry-aware. They execute inside the transactional **Jobs** system, ensuring resilience, traceability, and crash-safe resumption.

In addition to built-in pipelines, operators extend processing with pipeline overrides, custom pipelines and steps installed from registries (see [Extending pipelines](#extending-pipelines)). There is no plugin system ([ADR-078](../decisions/ADR-078-no-plugin-system.md)).

---

## Overview

A pipeline:

- Accepts a `PipelineContext` containing raw content, hints, mentions, registry state, and job metadata
- Executes a sequence of tasks (AI calls, heuristics, extraction routines)
- Produces a **Bookmark** (or additional `JobSteps`)
- Aligns output with taxonomies, entities, and weights from registries
- May enqueue follow-up background jobs
- Runs deterministically inside the jobs engine

```mermaid
flowchart TD
    A[PipelineContext] --> B[Ordered Tasks]
    B --> C[AI + Heuristic Enrichment]
    C --> D[Mention Extraction]
    D --> E[Registry Alignment<br/>Tags + Entities]
    E --> F[Bookmark Assembly]
    F --> G[Storage]
    G --> H[Optional Follow-Up Jobs]
```

---

## Pipeline Goals

- Normalize and structure multimodal inputs
- Extract and resolve **mentions** (`@entities`)
- Apply AI and heuristic enrichment
- Extract domain metadata, decisions, summaries, sections
- Align tags using taxonomies and weights
- Align mentions using entity registries
- Produce deterministic structured bookmarks
- Integrate tightly with the Jobs system
- Support localization/I18N

---

## Custom pipelines

A custom (stored) pipeline is a name and an ordered step list, built-in or installed:

```json
{"name": "notes.masked", "steps": [{"name": "textcleaner"}, {"name": "pii-mask", "config": {"mode": "strict"}}]}
```

- **Resolves like a built-in.** `ctxt analyze --pipeline notes.masked`, `POST /api/v1/pipelines/enqueue` and detectors name it; the worker runs its steps. Archiving or deleting it stops that. Objects it derives carry its own derivation signature, which changes when its steps change.
- **Names.** `text.*`, every built-in's name (a built-in left out on this host for a missing provider, such as `video.full`, included) and any name with `@` are refused at create. If a later release adds a built-in with a stored pipeline's name, the built-in runs and `dpkms serve` warns that the stored one is shadowed.
- **Installed steps run out of process under [ADR-058](../decisions/ADR-058-external-step-execution-protocol.md#amendment-2026-12-02-stored-pipelines)**, with the defaults of an `insert_steps` entry that sets nothing: isolation, timeout and resource limits from the step's own SKILL.md and registry trust level, `on_error` `fail`. `config` goes to the step and is checked against its `config_schema` at create. Built-in steps take no `config`.
- **Sandbox.** `sandbox` constrains installed steps only (built-in steps run in the daemon). Strictest wins, and nothing is silently ignored. An enabled sandbox runs each installed step under container isolation (the only runner that enforces these), with the network off whatever the step declares, a read-only root filesystem, and the stricter of the step's own and the sandbox's `max_memory`, `max_cpu` and `timeout`; a looser sandbox value never raises the step's. Create refuses what cannot be enforced or granted: `isolation_level: process` with an enabled sandbox, `filesystem.write_allowed: true`, `resource_limits`, `filesystem` or `isolation_level` while `enabled` is false, and any installed step with no `container_image` when the sandbox is enabled. Step `config` and `sandbox` are not part of the derivation signature.
- **Who may create one.** `admin:pipelines`; a pipeline that names an installed step also needs `admin:steps`, the scope that installs steps.
- **Pods.** With `jobs.executor: pod` the definition travels in the job. A pod has no installed steps, so a stored pipeline that needs one fails its job naming the step; run it with the local executor.
- A step installed or uninstalled while `dpkms serve` runs is seen at the next start; until then a pipeline naming a new step fails its job naming it.

### Detectors

`dpkms detector add --kind extension|url_pattern` routes input to a pipeline, built-in or custom. The kind, the pattern (a regexp for `url_pattern`) and the target pipeline are checked at add. Detectors load when `dpkms serve` starts and in each CLI run; a change reaches a running daemon at its next start. There is no content-test kind.

## Extending pipelines

Pipelines are extended without changing core code through:

- **Overrides**: `pipelines.overrides.<pipeline>` in config sets `providers`, `skip_steps` and `insert_steps` for a built-in pipeline. A repo URL capture routes to `url.github.repo` on its own and picks up its overrides; see [classify GitHub repos on capture](../manual/admin-extensibility/custom-steps.md#example-classify-github-repos-on-capture).
- **Custom pipelines**: `dpkms pipeline create <file>` (or `POST /api/v1/pipelines`) defines a new pipeline from built-in and installed steps. It is validated at create (unknown steps, a built-in's name, a `@` in the name, `config` on a built-in step, config or sandbox an installed step cannot run with are refused) and is enqueueable by name. A pipeline created, changed, archived or deleted reaches every process at its next lookup; a step installed after `dpkms serve` started reaches it at the next start. See [Custom pipelines](#custom-pipelines).
- **Installed steps**: `dpkms pipeline step install <name> --path <dir>` (or `--registry <url>`) installs a program that `insert_steps` runs out of process on every object ([ADR-058](../decisions/ADR-058-external-step-execution-protocol.md), [Add a custom step](../manual/admin-extensibility/custom-steps.md)).
- **Hooks** (accepted, not implemented yet): other applications will react before or after pipeline events through the external hook surface ([ADR-075](../decisions/ADR-075-external-hook-surface.md)).

---

## Relation Between Hints, Tags, and Mentions

**Hints**
- Influence pipeline behavior and weighting
- Never become tags
- Never become mentions automatically

**Tags**
- Emergent semantic classification
- Weighted, polarity-aware
- Normalized via taxonomies

**Mentions**
- Explicit canonical references
- Stored as stable entity slugs
- Resolved through registries
- Do not influence tag generation
- Represent identity, not classification

```mermaid
flowchart LR
    H[Hints] -- influence --> P[Pipeline Tasks]
    P --> T[Tags]
    P --> M[Mentions]
    T -- taxonomy --> R[Registry]
    M -- entity lookup --> R
```

---

## Pipeline Types

### Text Pipelines

- `text.short`
- `text.long`

Includes mention extraction, semantic classification, registry alignment, etc.

### URL Pipelines

- `url.generic`
- `url.repo`

Extracts HTML/markdown, repo metadata, license, mentions, etc.

### Image Pipelines

- `image.landing`
- `image.ui`
- `image.ocr`

Performs OCR, heuristics, and passes extracted text to text pipelines.

### Audio Pipelines

- `audio.transcript`

Produces transcript → feeds into text pipeline tasks.

### Video Pipelines

- `video.youtube`
- `video.local`

Extracts transcripts, overlays, diagrams → feeds into enrichment and mention extraction.

---

## Mention Extraction Stage

All pipelines include a standardized mention stage.

### Responsibilities

- Detect `@identifier`
- Validate slug + namespace rules
- Lookup entities in:
  - local registry
  - remote registries (if configured)
- Produce resolved and unresolved mentions

### Guarantees

- Deterministic resolution
- No influence on tagging
- No merging with hints
- Works identically for custom pipelines

---

## Pipeline Lifecycle

All pipelines, built-in and custom, execute inside the Jobs system.

```mermaid
sequenceDiagram
    participant Jobs
    participant Pipeline

    Jobs->>Pipeline: Execute Pipeline
    Pipeline->>Pipeline: Run Tasks
    Pipeline->>Pipeline: Mention Extraction
    Pipeline->>Pipeline: Registry Alignment
    Pipeline->>Jobs: Optionally Enqueue New Jobs
```

### Stages

#### Preprocessing

- type inference
- metadata extraction
- hint parsing

#### Task Execution

Tasks run in order:

- AI tasks
- heuristic tasks
- installed steps
- mention extraction
- weighting
- structural parsing

#### Registry Alignment

- tag normalization
- entity resolution
- taxonomy mapping

#### Follow-Up Jobs

Steps may schedule:

- feed ingestion
- entity graph operations
- deep scan jobs

---

## Pipeline Context

The `PipelineContext` contains:

- raw input
- inferred type/subtype
- hints
- resolved & unresolved mentions
- registry handles
- job metadata
- intermediate task outputs

---

## Lifecycle CLI

State-changing operations on pipelines run through `dpkms`:

| Subcommand | Purpose | `--note\|-n` |
|------------|---------|--------------|
| `dpkms pipeline create <file>` | Create from JSON/YAML/TOML config | optional |
| `dpkms pipeline remove <name>` | Delete a custom pipeline | **required** by default policy |
| `dpkms pipeline archive <name>` | Soft-disable a pipeline | **required** by default policy |
| `dpkms pipeline unarchive <name>` | Re-enable an archived pipeline | optional |

The `--note|-n` flag carries an audit explanation through the
`X-Ctxt-Note` HTTP header to the daemon, where the kit/runtime
policy engine evaluates it. Missing `--note` on a gated subcommand
returns exit code 4 (CONFLICT) with `POLICY_DENIED`.

See [policies.md](policies.md) for the rule schema, default bundle,
extension recipes, and how to override the gate temporarily.

---

## Testing Pipelines

Testing includes:

- built-in pipelines
- custom pipelines
- crash-recovery behavior
- deterministic replay tests

---

## Summary

Pipelines in ContextHelp:

- perform structured multimodal enrichment
- extract hints, tags, and mentions
- integrate with registries
- are deterministic and extensible through overrides, custom pipelines and installed steps
- schedule background jobs without core modification

Pipelines form the computational backbone of ContextHelp’s semantic engine.
