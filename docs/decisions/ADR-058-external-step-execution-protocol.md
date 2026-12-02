# ADR-058 – External Step Execution Protocol

> **Status:** Accepted (amended 2026-10-14: see [Amendment](#amendment-2026-10-14-implementation); amended 2026-11-19: see [Amendment](#amendment-2026-11-19-additive-ops); amended 2026-12-02: see [Amendment](#amendment-2026-12-02-stored-pipelines))
> **Date:** 2026-02-18
> **Author:** @jadb
> **Applies to:** dPKMS
> **Supersedes:** None
> **Superseded by:** N/A

---

## Context

Pipeline steps are executable code that process knowledge objects. Steps may be:

**Local steps** (built into dPKMS or installed via registry):
- Go code compiled into dPKMS binary
- Direct function calls with `*KnowledgeObject` in/out
- Execute in dPKMS process or container sandbox

**External steps** (future capability):
- Executables or scripts on local filesystem (Go, Python, shell, etc.)
- Standalone processes spawned by dPKMS
- Communicate via stdin/stdout or files
- Execute in sandbox for isolation

**Why external steps?**
- Plugin authors can write in any language (Python, Node.js, Rust, etc.)
- Steps can be developed and tested independently of dPKMS
- Steps can be versioned and updated without recompiling dPKMS
- Registry can host compiled binaries or scripts
- Lower barrier to entry for plugin developers

**Problem 1: No protocol defined for external step communication**
- How does dPKMS send input to external step?
- How does external step return output to dPKMS?
- What format should input/output be in?
- How are errors reported?

**Problem 2: Sandbox integration for external steps**
- Process isolation: how to enforce resource limits?
- Container isolation: how to mount inputs and collect outputs?
- How to pass sandbox configuration to external step?

**Problem 3: Step metadata for external steps**
- How to declare supported languages?
- How to declare required resources (memory, CPU)?
- How to declare input/output schema?
- How to declare minimum isolation level?

**The question:** What protocol should external pipeline steps follow to communicate with dPKMS, and how should sandboxing be integrated?

---

## Decision

**External steps communicate via stdin/stdout with JSON protocol. Input is `KnowledgeObject` (or partial subset), output is `StepResult` with updated `KnowledgeObject` or error. Sandbox configuration is passed via environment variables.**

### Communication Protocol

#### Input Format (stdin)

dPKMS sends JSON-serialized knowledge object to step's stdin:

```json
{
  "id": "ko-abc123",
  "type": "text",
  "subtype": "article",
  "raw_content": "The quick brown fox...",
  "content_type": "text/plain",
  "metadata": {"source": "https://example.com/article"},
  "summaries": ["A fox and a dog..."],
  "sections": [],
  "tags": [],
  "mentions": [],
  "pipeline": "text.short",
  "source": "cli"
}
```

**Notes:**
- All fields from `KnowledgeObject` are included
- External step may read any field it needs
- External step should not modify `id`, `created_at`, `updated_at`
- External step should only modify fields it's responsible for (follow ADR-004 step separation principle)

#### Output Format (stdout)

External step writes JSON-serialized `StepResult` to stdout:

**Success:**
```json
{
  "object": {
    "type": "text",
    "subtype": "article",
    "raw_content": "The quick brown fox...",
    "summaries": ["A fox and a dog..."],
    "tags": ["animal", "dog", "fox"]
  },
  "error": null
}
```

**Error:**
```json
{
  "object": null,
  "error": {
    "code": "STEP_FAILED",
    "message": "Failed to process content: malformed input",
    "details": {"line": 42, "column": 10}
  }
}
```

**Schema:**
```go
type StepResult struct {
    Object *KnowledgeObject `json:"object,omitempty"`
    Error  *StepError      `json:"error,omitempty"`
}

type StepError struct {
    Code    string                 `json:"code"`
    Message string                 `json:"message"`
    Details map[string]any        `json:"details,omitempty"`
}
```

### Environment Variables

dPKMS passes sandbox configuration and execution context via environment variables:

```bash
# Sandbox configuration
SANDBOX_ENABLED=true
SANDBOX_ISOLATION_LEVEL=process
SANDBOX_MAX_MEMORY=512MB
SANDBOX_MAX_CPU=50%
SANDBOX_TIMEOUT=30s
SANDBOX_NETWORK=false

# Execution context
DPKMS_STEP_NAME=tagger
DPKMS_PIPELINE_NAME=custom-pipeline
DPKMS_STEP_CONFIG_PATH=/tmp/step-config.json
```

### Step Config File

Optional per-step configuration (passed via path in `DPKMS_STEP_CONFIG_PATH` env var):

```json
{
  "model": "legal-v2",
  "min_confidence": 0.85,
  "language": "en"
}
```

### Step Metadata (SKILL.md)

External steps must provide `SKILL.md` with frontmatter declaring execution requirements:

```markdown
---
name: legal-classifier
description: Classifies legal documents by document type
version: 1.2.0
author: Example Legal AI <legal@example.com>
license: MIT
supported_languages: ["python", "shell"]
execution:
  type: external
  executable: scripts/classify.py
  config_schema:
    type: object
    properties:
      model:
        type: string
        description: Model version to use
      min_confidence:
        type: number
        description: Minimum confidence threshold
  minimum_isolation: process
  resource_requirements:
    max_memory: 512MB
    max_cpu: 50%
    timeout: 30s
---
```

**Key fields:**
- `execution.type: external` – indicates external step
- `execution.executable` – path to script or binary (relative to step directory)
- `execution.config_schema` – JSON Schema for step config validation
- `execution.minimum_isolation` – required isolation level (`process` or `container`)
- `resource_requirements` – default resource limits (can be overridden by pipeline sandbox config)

### Execution Flow

**Process isolation (default):**

```
dPKMS (Go process)
    ↓
1. Read step metadata (SKILL.md)
2. Validate minimum_isolation <= pipeline isolation level
3. Merge resource_requirements with pipeline sandbox config
4. Spawn subprocess: exec.Command(step.Executable)
5. Set environment variables (SANDBOX_*, DPKMS_*)
6. Write JSON input to subprocess stdin
7. Apply resource limits (RLIMIT_*)
8. Read JSON output from subprocess stdout
9. Parse StepResult
10. Return object or error to pipeline
```

**Container isolation (Docker):**

```
dPKMS (Go process)
    ↓
1. Read step metadata (SKILL.md)
2. Validate minimum_isolation <= pipeline isolation level
3. Check Docker availability
4. Create container with:
   - Image: step metadata or default (e.g., alpine:3)
   - Cmd: step.Executable
   - Env: SANDBOX_*, DPKMS_*
   - Mounts: read-only bind mounts for step files, read-only for inputs, writeable for output
5. Start container
6. Write JSON input to container stdin (or mount as file)
7. Wait for container completion
8. Read JSON output from container stdout (or mounted output file)
9. Parse StepResult
10. Return object or error to pipeline
```

### Example: External Step in Python

**File: `steps/legal-classifier/scripts/classify.py`**

```python
#!/usr/bin/env python3

import json
import sys
import os

def main():
    # 1. Read input from stdin
    input_json = sys.stdin.read()
    input_obj = json.loads(input_json)

    # 2. Read step config (optional)
    config_path = os.environ.get('DPKMS_STEP_CONFIG_PATH')
    config = {}
    if config_path and os.path.exists(config_path):
        with open(config_path, 'r') as f:
            config = json.load(f)

    model = config.get('model', 'default-model')
    min_confidence = config.get('min_confidence', 0.8)

    # 3. Process content
    content = input_obj.get('raw_content', '')
    document_type = classify(content, model, min_confidence)

    # 4. Update knowledge object
    output_obj = input_obj.copy()
    output_obj['subtype'] = document_type

    # 5. Write output to stdout
    result = {
        'object': output_obj,
        'error': None
    }
    sys.stdout.write(json.dumps(result))

def classify(content, model, min_confidence):
    # Mock classification logic
    return 'contract' if 'contract' in content.lower() else 'other'

if __name__ == '__main__':
    main()
```

**SKILL.md:**
```markdown
---
name: legal-classifier
description: Classifies legal documents by document type
version: 1.2.0
supported_languages: ["python"]
execution:
  type: external
  executable: scripts/classify.py
  config_schema:
    type: object
    properties:
      model:
        type: string
        default: default-model
      min_confidence:
        type: number
        default: 0.8
        minimum: 0.0
        maximum: 1.0
  minimum_isolation: process
  resource_requirements:
    max_memory: 256MB
    max_cpu: 25%
    timeout: 30s
---
```

### Example: Containerized External Step

**Dockerfile:**
```dockerfile
FROM python:3.11-slim

WORKDIR /app
COPY scripts/classify.py .
RUN chmod +x classify.py

CMD ["python", "classify.py"]
```

**SKILL.md:**
```markdown
---
name: python-ner-extractor
description: Named entity recognition using Python spaCy
version: 2.0.0
supported_languages: ["python"]
execution:
  type: external
  executable: classify.py
  container_image: python-spacy:2.0.0
  minimum_isolation: container
  resource_requirements:
    max_memory: 1GB
    max_cpu: 100%
    timeout: 60s
---
```

---

## Rationale

### Alternatives Considered

#### 1. gRPC Protocol (Rejected)

Reject because:
- Requires step to implement gRPC server (complex for simple scripts)
- Requires network port (even for local execution)
- Overkill for single-request/response pattern
- Not accessible to shell scripts without gRPC library

#### 2. HTTP Protocol (Rejected)

Reject because:
- Requires step to implement HTTP server
- Requires network port (even for local execution)
- Overhead of HTTP for local IPC
- Not accessible to shell scripts without HTTP library

#### 3. File-Based Communication (stdin/out, but with temp files) (Rejected)

Reject because:
- More complex than direct stdin/stdout
- Requires cleanup of temp files
- Slower due to file I/O
- No clear advantage over stdin/stdout

#### 4. Custom Binary Protocol (Rejected)

Reject because:
- Requires parsing logic in dPKMS for each protocol version
- Not human-readable (difficult to debug)
- Language-specific (not cross-language compatible)
- JSON is more flexible and widely supported

### Benefits of Chosen Approach

- **Simple:** stdin/stdout is universal (all languages support it)
- **Flexible:** JSON is schema-optional, allows future fields
- **Debuggable:** Can pipe JSON to/from step manually for testing
- **Language-agnostic:** Works with any language that can read stdin and write stdout
- **Stateless:** Each invocation is independent (no persistent state)
- **Sandbox-compatible:** stdin/stdout works in both process and container isolation
- **Resource-limits compatible:** Environment variables pass sandbox config clearly

---

## Consequences

### Positive

- Plugin authors can write steps in any language
- Steps can be developed and tested independently
- Protocol is simple (stdin/stdout + JSON)
- Debugging is easy (pipe JSON manually)
- Sandbox integration via environment variables
- Step metadata declares requirements clearly

### Negative

- JSON serialization/deserialization overhead (negligible for typical object sizes)
- No streaming (entire object in memory)
- Step must read entire input before processing (not streaming)
- External step must be executable on host OS (or container must provide compatible OS)

### Neutral

- Environment variables are simple but not structured (could use JSON file instead)
- Step config is optional (some steps may not need config)
- Container image field in metadata is optional (defaults to base image)

---

## Implementation Notes

### Timeout Handling

If step exceeds timeout (from `SANDBOX_TIMEOUT` env var):
- dPKMS kills subprocess/container
- Returns error: "Step timeout exceeded: 30s"
- Step responsible for cleanup (killed, no graceful shutdown)

### Error Handling

If step writes invalid JSON to stdout:
- dPKMS returns error: "Step output is not valid JSON"
- Includes stdout/stderr in error details for debugging

If step exits with non-zero status:
- dPKMS reads stdout (may contain partial JSON)
- Returns error: "Step exited with status 1"

### Security Considerations

- External steps run in sandbox (process or container isolation)
- Steps cannot write directly to storage (only dPKMS ingestion manager commits)
- Steps have read-only filesystem access to step files
- Steps cannot access dPKMS internal state

### Validation

dPKMS validates before executing external step:
1. `execution.minimum_isolation` ≤ pipeline `sandbox.isolation_level`
2. `executable` file exists and is executable
3. `config_schema` (if provided) is valid JSON Schema
4. Step metadata is parseable (valid YAML frontmatter)

---

## References

- **ADR-004** – Step-Based Pipeline Architecture (defines pipeline step interface)
- **ADR-055** – Sandbox Isolation Levels (defines process and container isolation)
- **ADR-027** – Plugin Isolation and Sandboxing (general plugin security requirements)
- **US-0107** – Discover Local Steps (user story for step discovery)
- **US-0108** – Install Step from Registry (user story for step installation)

---

## Amendment (2026-10-14): implementation

Installed steps now run in pipelines. This amendment records where the implementation departs from or pins down the decision above, and why. Where the two disagree, this amendment wins. Operator walkthrough: [Add a custom step (PII masking)](../manual/admin-extensibility/custom-steps.md).

### Placement

- Steps run where `pipelines.overrides.<pipeline>.insert_steps` puts them: before or after a named step, or appended. `extra_steps` (append only) is gone. A masking step must run before indexing, embedding, and provider steps, which appending cannot do.
- Unknown pipelines, steps, `skip_steps` names, and anchors are errors at `dpkms serve` start and in `dpkms config validate`. They are never ignored and never a panic.
- An installed step resolves through the built-in step registry, so the worker runs it like any step. Custom pipelines (`dpkms pipeline create`) still do not run installed steps.

### Input and output

- Stdin is the knowledge object JSON (as decided). The earlier implementation's `{"config": ..., "object": ...}` envelope is dropped; config comes only through `DPKMS_STEP_CONFIG_PATH`.
- The output object is a patch: a field it omits keeps its value. The decision's own example omitted `id`; with replace semantics every step would have to echo the whole object.
- Writable fields: `type`, `subtype`, `raw_content`, `text_content`, `content_type`, `metadata`, `summaries`, `sections`, `tags`, `mentions`, `decisions`, `tasks`, `graph`, `inbox_note`. Every other field (identity, provenance, lifecycle) may be repeated but not changed. An unknown field or a changed read-only field fails the object. "Should not modify id" was advice; it is now enforced.
- `error` is an object `{code, message, details}` as decided, plus optional `retryable` (default false). The earlier implementation's string error is dropped.
- Stdout is capped by `resource_requirements.max_output` (default 64MB). Stderr is never parsed or stored; its tail goes to the debug log.

### Failure

- Fail closed: any failure fails the object, nothing is stored, and the job fails. Protocol violations, oversized output, a reported error, and a changed executable are permanent. A crash or timeout follows the job's retries; `retryable: true` asks for a retry.
- `on_error: continue` per insert is the only way to pass an object on after a failure.
- Default timeout 30s; `insert_steps[].timeout` overrides SKILL.md.

### Environment and isolation

- The step gets only the protocol variables (`SANDBOX_*`, `DPKMS_*`). Under process isolation it also gets `PATH=/usr/bin:/bin`, `LC_ALL=C`, and `HOME` and `TMPDIR` pointing at a private working directory that is removed after the run. Nothing from dpkms's environment is inherited, because that environment holds provider keys.
- Process isolation sets rlimits in the child through `/bin/sh` before exec: CPU seconds, open files, file size, and address space on Linux only (macOS rejects `RLIMIT_AS`). The earlier implementation set them on the dpkms process itself. `max_cpu` is a share, which no rlimit expresses, so it applies to containers only. Process isolation enforces neither filesystem nor network policy; `SANDBOX_NETWORK` is advisory there.
- Container isolation needs `container_image` in SKILL.md; there is no default image (the decision suggested `alpine:3`). Choosing a base image for third-party code is the step author's call. The container runs with `--network none` unless SKILL.md sets `network: true`, read-only root and step mount, all capabilities dropped, `no-new-privileges`, user 65534, a pids limit, and the step's memory and CPU limits. The image name the earlier implementation invented (`contexthelp/step-<name>`) is dropped.
- Effective isolation is the strictest of SKILL.md `minimum_isolation`, the registry trust level (`sandboxed` forces container, and no network), and `insert_steps[].isolation`. There is no per-pipeline `sandbox.isolation_level` to compare against.

### Packaging and install

- A step is a directory: SKILL.md (with the `execution` block, `executable` relative to the directory) plus its files. `config_schema` is under `execution` and is enforced at serve start against the insert's `config`.
- Local install sends the directory as a gzipped tar (`dpkms pipeline step install <name> --path <dir>`); the server unpacks it into `steps.path/<name>`.
- Registry manifest steps declare `archive` (relative to the registry URL) and `sha256`, replacing `path` to a bare SKILL.md, which installed nothing runnable. Install verifies the digest before unpacking.
- Registry `trust_level` gates install: `untrusted` (the default) is refused rather than queued for approval. The approval queue holds inert data and approving code needs a decision about the registry, which is config. `sandboxed` installs for container isolation only; `trusted` installs as is.
- Install records the executable's sha256; each run refuses an executable that no longer matches.
- Uninstall deletes the step directory and its record, and is refused while `insert_steps` names the step.

### Not covered

- The job record keeps the submitted content after the job completes, `ctxt analyze --raw` bypasses pipelines, and media providers see the original media. A step cannot mask those.

---

## Amendment (2026-11-19): additive ops

The replace form drops what a step does not echo: a step returning `tags` replaces every tag, user hints included, so two steps cannot each add a tag without each echoing the other's. The output gains an additive form. Where this amendment and the sections above disagree, this amendment wins.

### Output

```json
{
  "object": {"raw_content": "..."},
  "ops": [
    {"op": "add_tags", "value": ["alpha", {"label": "beta", "weight": 0.8, "source": "my-step"}]},
    {"op": "remove_tags", "value": ["draft"]},
    {"op": "merge_metadata", "value": {"repo": {"stars": 10}, "stale": null}}
  ]
}
```

- `ops` sits beside `object`. Either, or both, may be present; with neither (and no `error`) the output is invalid. `"ops": []` is a no-change output.
- Precedence: `object` (replace form, per the 2026-10-14 amendment) applies first, then `ops` run in array order on the result. An `add_tags` after an `object` that replaced `tags` adds to the replaced set.
- The replace form is unchanged, and so are its checks: a read-only field in `object` still fails the object.
- Each op is `{"op", "value"}`; any other key fails.

### Operations

- `add_tags`: `value` is an array of label strings or `{label, weight, source}` objects. A bare string becomes weight 1.0, source `step`. Labels are trimmed; empty labels drop. A label that matches an existing tag, trimmed and case-insensitive (the tagger's dedup), is not added: the existing tag keeps its weight, source and spelling. Added tags go after existing ones, in order.
- `remove_tags`: `value` is an array of label strings, matched trimmed and case-insensitive. A label that matches nothing is not an error.
- `merge_metadata`: `value` is an object, merged into `metadata` as an RFC 7386 JSON Merge Patch: deep. Objects merge recursively, scalars and arrays replace, `null` deletes the key. A shallow merge (replace per top-level key) is `object.metadata` with the full value.

### Failure

An unknown `op`, a missing `op`, a `value` of the wrong shape, an unknown key in an op, or `ops` that is not an array fails the object, permanently, like any protocol violation. The error names the step, the op's index and kind, never its values. Ops apply to a copy: a failure stores nothing.

### Not added

No ops for other fields (`summaries`, `mentions`, `graph`, ...): replace remains their only form until a step needs more.

---

## Amendment (2026-12-02): stored pipelines

This amendment supersedes the 2026-10-14 line "Custom pipelines (`dpkms pipeline create`) still do not run installed steps". A stored pipeline (`dpkms pipeline create`, `POST /api/v1/pipelines`) names built-in and installed steps and runs both.

- **Resolution.** On a registry miss the daemon, the CLIs and the worker read the pipelines store, build the pipeline through the path a built-in uses and cache it until its definition changes. A pipeline created, changed, archived or deleted by any process takes effect on the next lookup in every other; nothing is reloaded. Archived and deleted pipelines do not resolve. A step installed after the process started is seen at its next start.
- **Names.** A built-in's name always wins, including a built-in left out on this host for a missing provider. A stored pipeline created under a built-in's name is refused (`text.*` is reserved), and so is a name with `@`; one a later built-in takes the name of stops resolving, and `dpkms serve` names it at start.
- **Signature.** A stored pipeline is signed like a built-in: over its own steps (name, step versions, models), not the policy injections (dedup, class rules), which run in it as in a built-in. Editing its steps changes the signature, so re-derive covers it. A step's `config` and the pipeline's `sandbox` are not signed: changing either does not make objects stale.
- **Installed-step defaults.** A stored pipeline's step has the defaults of an `insert_steps` entry that sets nothing: isolation, limits and timeout come from the step's own manifest (SKILL.md `execution`, the registry's `trust_level`), `on_error` is `fail`. The step's `config` goes to `DPKMS_STEP_CONFIG_PATH`, checked against its `config_schema`. A built-in step takes no config. The pipeline's `sandbox` applies to installed steps and only tightens: enabled, it forces container isolation, cuts the network, keeps the root read-only and takes the stricter of the manifest's and the sandbox's memory, CPU and timeout. Create refuses what the runner cannot enforce or grant (process isolation with an enabled sandbox, `filesystem.write_allowed`, limits with the sandbox disabled, container isolation with no `container_image`), and checks `config` against the step's `config_schema`, so a pipeline that cannot run is not stored.
- **Scope.** Creating a stored pipeline that names an installed step takes `admin:steps` (the scope that installs a step) as well as `admin:pipelines`: the pipeline runs that step's code. Policy rules see the names as `request_attrs.installed_steps`. A pipeline of built-in steps keeps `admin:pipelines` alone.
- **Pods.** A job for a stored pipeline carries the definition in its request (`pipelines`); the pod builds it with no store. A pod has no installed steps, so a stored pipeline that names one fails the job, permanently, naming the step. A `next_pipeline` hop to a stored pipeline is not followed in a pod.
