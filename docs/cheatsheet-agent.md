# ctxt Cheatsheet — Retrieval (Agent)

Quick reference for autonomous agents, scripts, and LLMs consuming the API or CLI.
Scannable in 30 seconds.

---

## Prerequisites

```bash
dpkms serve --name work --daemon     # REST :8080, gRPC :9090, detached daemon
curl http://127.0.0.1:8080/health    # → {"status":"ok"}
ctxt version                         # verify client

# Multiple instances: target by name or port
dpkms ps                             # list running instances (PID/PORT/GRPC/DB/UPTIME)
ctxt instance use work               # persist selection
ctxt --instance work stats           # per-call (overrides state file)
CTXT_INSTANCE=work ctxt stats        # env var (same precedence as flag)

# Lifecycle management
dpkms shutdown                       # graceful stop (drains in-flight jobs)
dpkms shutdown --port 8081           # stop specific instance
dpkms reboot                         # SIGUSR2 drain+exit (caller must re-launch)
dpkms reload                         # reload the profile section after a hand edit (SIGHUP)
```

---

## Agent Loop Contract

```
1. Ingest      →  ctxt analyze / POST /analyze
2. Poll        →  ctxt job status <id> / GET /jobs/{id}  (gate on "completed")
3. Retrieve    →  ctxt list --q "<rsql>" / GET /objects?q=  (deterministic first)
4. Fallback    →  ctxt find "<nlq>" / GET /objects  (hybrid FTS+vector; --fts or --semantic for single-mode)
5. Compose     →  ctxt compose ... / POST /compose
```

**DO:** poll before compose. **DON'T:** compose immediately after ingest.
**DO:** use RSQL for repeatable queries. **DON'T:** rely on semantic search for deterministic workflows.

### Inbox Triage (deferred-capture path)

Items captured via mobile share, PWA, or human quick-dump land in inbox with `status=inbox`.
An agent may triage them to kick off pipeline processing:

```bash
ctxt inbox list --output json        # enumerate pending items
ctxt inbox triage <id>               # → {"job_id":"<id>"} — then poll as normal
ctxt inbox discard <id> --confirm-token=<token>  # mark noise
ctxt inbox clear --confirm-token=<token>         # bulk-discard all

# REST equivalents
GET  /api/v1/inbox
GET  /api/v1/inbox/queue             # ?pending=true&failed=true&raw=true
POST /api/v1/inbox/{id}/triage       # body: {"pipeline":"<name>"}  (optional)
POST /api/v1/inbox/{id}/discard
POST /api/v1/inbox/clear             # → {"cleared": <n>}
```

Triage, discard and clear need an `admin` token (`process:inbox`); a `writer` or `reader` token exits 5. The token for `--confirm-token` is printed by the first refused run.

---

## Ingest

```bash
# CLI
ctxt analyze "content or URL" --type text|url|image|audio|video|feed
ctxt analyze --file ./doc.md --type text --wait   # --wait blocks; returns object ID

# REST
curl -X POST http://127.0.0.1:8080/analyze \
  -H "Content-Type: application/json" \
  -d '{"content":"...","type":"text","ttl":"7d","expiry_scope":"emails and phone numbers"}'
# → {"job_id":"<id>"}

# Expiry, holds & source-key erasure (REST)
PUT    /api/v1/objects/{id}/expiry   # {"ttl":"7d","expiry_scope":"pii"}
DELETE /api/v1/objects/{id}/expiry
# selective redaction leaves sections, decisions, tasks, graph and vectors; no scope erases the object
# irreversible: redacting content or a summary also deletes the captured original file
GET    /api/v1/holds
POST   /api/v1/holds                 # {"object_id":"...","reason":"..."}
DELETE /api/v1/holds/{hold_id}
DELETE /api/v1/objects/by-source?source_key=<key>&tombstone=true   # later captures of <key>: 410 source_erased
```

---

## Poll Jobs

```bash
ctxt job status <job_id>              # CLI
GET /jobs/{id}                       # REST
```

States: `pending` → `running` → `completed` | `failed` | `cancelled`

```bash
# Wait loop pattern
until ctxt job status "$JOB_ID" --format json | grep -q '"status": *"completed"'; do sleep 2; done

# Retry on failure
ctxt job retry <job_id>
POST /jobs/{id}/retry
```

---

## Retrieve: Deterministic (RSQL) — Use First

```bash
ctxt list --q "<rsql-expression>" [--limit N]
GET /objects?q=<rsql>&limit=N
```

### RSQL Operators

| Operator | Meaning | Example |
|----------|---------|---------|
| `==` | equals | `type==url` |
| `!=` | not equals | `type!=text` |
| `=in=` | in set | `tag=in=(checkout,pricing)` |
| `=out=` | not in set | `type=out=(image,video)` |
| `>` `>=` | greater / gte | `created_at>2026-01-01` |
| `<` `<=` | less / lte | `created_at<=2026-03-01` |
| `;` | AND | `type==url;tag==checkout` |
| `,` | OR | `tag==checkout,tag==pricing` |
| `(` `)` | grouping | `(tag==a,tag==b);type==url` |

### Queryable Fields

| Field | Notes |
|-------|-------|
| `type` | `text`, `url`, `image`, `audio`, `video`, `feed` |
| `subtype` | pipeline-assigned subtype |
| `pipeline` | e.g. `text.short`, `text.long`, `url.generic` |
| `source` | origin URL or file path |
| `tag` | supports `==`, `!=`, `=in=` |
| `mention` | supports `==` only (`@namespace.slug`) |
| `related` | graph traversal: objects sharing mention targets (`related==@ns.slug`) |
| `similar` | FTS match (`similar=="keyword"`) |
| `created_at` | ISO 8601 date/datetime |
| `updated_at` | ISO 8601 date/datetime |

### Examples

```bash
# All URLs ingested after Feb 2026
ctxt list --q "type==url;created_at>2026-02-01"

# Objects tagged checkout OR pricing
ctxt list --q "tag=in=(checkout,pricing)" --limit 20

# Decisions mentioning a specific entity
ctxt list --q "mention==@project.checkout-redesign;type==text"

# Exclude noisy types
ctxt list --q "type=out=(image,video);tag==incident"

# FTS keyword match
ctxt list --q "similar==\"authentication anomaly\""
```

---

## Retrieve: Semantic Fallback

Use only when RSQL returns empty or confidence is low.

```bash
ctxt find "recent checkout architecture decisions" --limit 10
GET /objects?search=<nlq>&limit=10

# Why was a result cut? Full candidate trace as JGF (CLI only; never opens a browser)
ctxt find "<nlq>" --graph --format json \
  | jq '.graph.nodes[] | select(.metadata.stage == "cut_limit" or .metadata.stage == "cut_threshold") | .metadata | {object_id, stage, rank, total: .score.total}'
```

---

## Inspect

```bash
ctxt open <object_id> --output json
GET /objects/{id}
```

---

## Entity Resolution

```bash
ctxt entity show <namespace.slug>
ctxt entity backlinks <namespace.slug>
GET /entities/{slug}
GET /entities/{slug}/related
```

---

## Compose

```bash
ctxt compose brief --tagged checkout,funnel --since 2026-02-01 --output-file agent-brief.md
ctxt compose plan  --mention @project.checkout-redesign --since 2026-02-01

POST /compose
Content-Type: application/json
{"type":"brief","tags":["checkout","funnel"],"since":"2026-02-01"}
```

Save artifact path **and** the source object IDs used — required for audit replay.

---

## System Stats

```bash
ctxt stats                           # objects, jobs, entities, feeds, profiles, reminders
ctxt stats --output json             # machine-readable (embed in monitoring workflows)
ctxt stats --watch                   # live 3s refresh
```

---

## Error Handling

| Condition | Handling |
|-----------|----------|
| Job stays `pending` | Check `dpkms serve` is running; `ctxt job list --state running` |
| Wrong instance targeted | `ctxt instance current`; use `--instance <name>` or `ctxt instance use` |
| Job `failed` | `ctxt job status <id>` (error) → fix input → `ctxt job retry <id>` |
| RSQL returns empty | Remove one clause at a time; verify with `ctxt list --type <t>` |
| Registry latency | Separate local-first and federated runs in agent policy |
| Compose before job complete | Gate composition on `completed` status — never compose immediately after ingest |

---

## KnowledgeObject Data Model (Key Fields)

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | stable UUID |
| `type` | string | `text`, `url`, `image`, `audio`, `video`, `feed` |
| `subtype` | string | pipeline-assigned, optional |
| `summaries` | []string | AI-generated summaries |
| `tags` | []`{label, weight, source}` | assigned tags |
| `mentions` | []string | `@namespace.slug` references |
| `decisions` | []`{title, status, impact}` | extracted decisions |
| `status` | string | `inbox`, `active`, `discarded` |
| `inbox_note` | string | capture-time note (inbox items only) |
| `pipeline` | string | pipeline that processed this object |
| `source` | string | origin (URL, file path, `stdin`, `argument`, `clipboard`) |
| `created_at` | ISO 8601 | ingestion timestamp |
| `updated_at` | ISO 8601 | last modification |
| `fts_indexed` | bool | full-text search ready |

---

## MCP Read-Surface (For AI Agents)

dpkms serves one read-only MCP endpoint: `http://<dpkms-host>:<port>/api/v1/mcp/` (streamable HTTP, JSON-RPC, protocol `2025-03-26`, `POST` only). Scope `read:mcp`; a private instance needs no token. There is no local `ctxd` server and no `ctxt mcp` command.

| Tool | Args | Use when |
|---|---|---|
| `search(query, top_k=10, mode=hybrid, profile?, min_score?, meta_type?, topic?, person?, source_type?, since?, until?)` | hybrid FTS+vector, scored; `executed_mode` shows a full-text fallback | Specific keywords (person, project, error, file path) |
| `schema()` | storage taxonomy: object kinds, edge types, pipelines | Constructing structured queries |

For anything else — a single object, entities, recent items, compositions — use the CLI with `--format json` (`ctxt show`, `ctxt entity`, `ctxt list`, `ctxt compose`) or the REST API.

`initialize` returns an `instructions` string telling the model to call these tools first when the user asks about their own work.

No tool mutates. Writes go through `ctxt capture` / `ctxt analyze` (HTTP: `POST /api/v1/analyze`).

Full reference: [`manual/workflows/mcp-agents.md`](manual/workflows/mcp-agents.md).
