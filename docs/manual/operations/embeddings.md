# Operate Embedding Models

Use this page to run the embedding models behind semantic search on a dpkms instance: register a model, fill its vectors, make it the default, switch to another one, and retire the old one. It also covers the notice `ctxt find` prints when it falls back to full-text search, and near-duplicate detection, which runs on the same vectors.

Setting up semantic search for the first time is shorter: [Turn on semantic search](../workflows/semantic-search.md).

## How it fits together

| Command | What it changes |
|---|---|
| `ctxt embeddings register <id>` | Adds a model. From now on every new capture is embedded with it too. |
| `ctxt embeddings migrate --to <id>` | Queues a background job in dpkms that embeds existing objects missing a vector for the model. |
| `ctxt embeddings set-default <id>` | Makes the model the one queries use, once it covers enough objects. |
| `ctxt embeddings deprecate <id>` | Stops embedding new captures with the model from a date on. |
| `ctxt embeddings purge <id>` | Deletes a deprecated model's vectors, index and registry entry after a grace period. |
| `ctxt embeddings list` / `provider` | Read-only: models with their coverage and objects waiting to be embedded; the provider a command resolves to. |

Every registered model that isn't deprecated is embedded on every capture, so each one costs one provider call per capture. Deprecate models you are done with.

The `ctxt embeddings` commands open the instance's database directly: `storage.path`, or the database of the instance named by `--instance` or `ctxt instance use`. Run them where that database can be opened. They go through the same gates as dpkms's own direct opens ([Direct database access](direct-access.md)): a protected or public instance refuses them, and `list` and `provider` open the database read-only.

The writes (`register`, `migrate`, `set-default`, `deprecate`, `purge`) take the database lock, so they cannot run while `dpkms serve` holds it. Stop the daemon, run the write, then start the daemon again:

```bash
dpkms shutdown --port 8080
ctxt embeddings register ...
dpkms serve
```

While the daemon runs, a write exits 6 and its fix names these commands, with the daemon's port. A `--dry-run` of any of them only reads: it opens the database read-only and runs beside the daemon. The `migrate` job itself runs in dpkms: `ctxt embeddings migrate` only queues it, and the restarted daemon runs it. Capture (`ctxt analyze`, `ctxt capture`) or daemon-side ingest, `find` and `ctxt upgrade status` need the daemon running. `ctxt ingest` writes the database directly, like the embeddings writes, so it is refused beside the daemon.

### How much of an object is embedded

The Ollama provider embeds up to the model's context length, read once per process from the model's metadata (`ollama show <model>`, `*.context_length`): 8,192 tokens for `snowflake-arctic-embed2`, 2,048 for `nomic-embed-text`. Each request asks Ollama for that context (`num_ctx` and `num_batch`); with Ollama's defaults (4,096 and 2,048 tokens) longer text fails with `the input length exceeds the context length`.

- Text longer than the context length minus 8, counted in bytes, is cut there, never inside a character: at most 8,184 bytes for `snowflake-arctic-embed2`, 2,040 for `nomic-embed-text`. A token almost always covers at least one byte, so the cut text fits.
- Ollama is told not to truncate. Text that still overflows, such as a long run of characters its tokenizer expands, fails the object instead of being cut silently. It shows up as a failed object in `migrate`.

## When embedding fails at capture

A capture never fails because a model can't embed it. The object is stored, and dpkms queues it to be embedded again. This covers a provider call that fails (an error, a timeout, an open circuit breaker) or answers with an all-zero vector, and a vector that can't be stored. An all-zero vector is never stored: it counts as a failed call.

Re-analysis and body replacement differ:

- When the call for the unmasked text fails, the run fails and writes nothing, so nothing is queued.
- When only the call for the masked text fails, or a vector can't be stored, the result is written and the object is queued.
- A raw body replacement deletes the object's vectors and embeds nothing, so nothing is queued. Run `migrate --to <model_id>` to embed it.

- A retry replaces vectors left from an earlier text of the object.
- The retry is an `embeddings:migrate` job that names the objects. Later failures join the model's pending job, so a model usually has one. `ctxt job list` shows it, and it survives a dpkms restart.
- The first attempt runs after 1 minute. While attempts embed nothing, the wait grows: 4 minutes, 16 minutes, about 1 hour, about 4 hours, then 6 hours. An attempt stops after 3 failures in a row and leaves the rest for the next one. A failure that joins a pending job waits for that job's next attempt, and does not start the delays again.
- An object is given up after 8 failed attempts of its own. For a single object that is about a day when nothing answers. It takes longer when many objects wait, because a run stops after 3 failures in a row and the rest wait for the next one. dpkms then logs `WARN embeddings repair: gave up`. Once the provider answers, run `migrate --to <model_id>`.
- A dpkms runs one retry or `migrate` run at a time. A retry that finds one running goes back to the queue for a minute. A running retry stops after the object in hand when a `migrate` is waiting. An embedding call that gives no answer within 10 minutes counts as failed.
- A dpkms that logged `embedding model registry unavailable` at start runs neither. The job stays pending and `ctxt job status <id>` says why.
- If the job itself fails, because the model was deprecated or removed, or storage errors outlast its 3 retries, dpkms logs `WARN embeddings repair: job failed` with the model and the number of objects. Fix the cause, then run `migrate --to <model_id>`.
- Cancelling the job drops its objects from the queue; `migrate --to` still embeds them.
- `ctxt embeddings list` shows the number of objects queued per model under `Waiting` (`waiting` with `--format json`).

Besides objects from another instance (below), only objects whose embedding was attempted and failed are queued. Objects that are never embedded, such as raw captures, entity pages or objects without text, are not. An encrypted capture isn't queued either: its vectors come from the plaintext, which a retry doesn't have. dpkms logs a warning for it.

## Objects from another instance

Vectors don't travel between instances. An object that arrives through `federation.pull` or a federation push is stored, then queued to be embedded here under every model a capture is embedded with. It is one `embeddings:migrate` job for the objects of a page or a push, which runs within about a minute, and a failure is retried as above. Until it runs, the object is found by its words only. An object edited by a publisher you pull from loses its earlier vectors and is embedded again.

- The text goes to the same providers as your captures: with a hosted model registered, what you receive is sent to it too.
- Raw captures, entity pages and encrypted objects are not embedded.
- A push into the database of a stopped instance leaves the job there. Its dpkms runs it at the next start.
- Objects that arrived before dpkms queued them this way, or while it was killed, have no vector. Run `ctxt embeddings migrate --to <model_id>` once.

## Switch to another model

This walks an instance from `ollama-nomic-embed-text@2026-09-26` (the current default) to `ollama-snowflake-arctic-embed2@2026-09-26`. Search keeps using the old model until the flip in step 4. Run steps 1, 2, 4, 5 and 6 with `dpkms serve` stopped and start it again after each (their `--dry-run` previews run beside it); step 3 needs it running, since the daemon runs the migration.

**1. Register the new model.** Name the model with a flag, so the config file's provider stays as it is:

```bash
ctxt embeddings register ollama-snowflake-arctic-embed2@2026-09-26 \
    --embedding-model snowflake-arctic-embed2 --dimension 1024
```

```text
Registered ollama-snowflake-arctic-embed2@2026-09-26

╭─────────────┬─────────────────────────┬──────────╮
│ Setting     │ Value                   │ Source   │
├─────────────┼─────────────────────────┼──────────┤
│ backend     │ ollama                  │ default  │
│ model       │ snowflake-arctic-embed2 │ flag     │
│ endpoint    │ http://localhost:11434  │ default  │
│ api_key_env │ (unset)                 │ default  │
│ dimension   │ 1024                    │ measured │
╰─────────────┴─────────────────────────┴──────────╯
Index: ready
Not the default model. Promote it with: ctxt embeddings set-default ollama-snowflake-arctic-embed2@2026-09-26
```

New captures are now embedded with both models.

**2. Fill its vectors for existing objects.**

```bash
ctxt embeddings migrate --to ollama-snowflake-arctic-embed2@2026-09-26
```

**3. Wait for coverage.** Follow the job with `ctxt upgrade status --watch` ([Follow a migration](#follow-a-migration)), then confirm with `ctxt embeddings list`:

```text
Embedding models (2)

╭───────────────────────────────────────────┬──────────┬──────┬─────────┬──────────┬─────────┬──────────────────────┬────────────╮
│ Model ID                                  │ Provider │ Dim  │ Default │ Coverage │ Waiting │ Registered           │ Deprecated │
├───────────────────────────────────────────┼──────────┼──────┼─────────┼──────────┼─────────┼──────────────────────┼────────────┤
│ ollama-nomic-embed-text@2026-09-26        │ ollama   │ 768  │ *       │ 1.00     │ 0       │ 2026-09-26T19:55:53Z │            │
│ ollama-snowflake-arctic-embed2@2026-09-26 │ ollama   │ 1024 │         │ 1.00     │ 0       │ 2026-09-26T19:56:26Z │            │
╰───────────────────────────────────────────┴──────────┴──────┴─────────┴──────────┴─────────┴──────────────────────┴────────────╯
```

**4. Flip the default.** Preview with `--dry-run`, then run it:

```bash
ctxt embeddings set-default ollama-snowflake-arctic-embed2@2026-09-26 --dry-run
ctxt embeddings set-default ollama-snowflake-arctic-embed2@2026-09-26
```

```text
Default embedding model is now ollama-snowflake-arctic-embed2@2026-09-26 (was ollama-nomic-embed-text@2026-09-26).
Coverage: 1.0000 (minimum 0.9900)
The previous default keeps receiving vectors until deprecated: ctxt embeddings deprecate ollama-nomic-embed-text@2026-09-26
```

The next query in any process, dpkms included, uses the new model. Nothing needs a restart. The old model keeps its vectors, so flipping back is another `set-default`, as long as its coverage is still above the minimum.

**5. Stop writing the old model.** Deprecation is guarded by a typed token. Run the command once to get the token, then again with it:

```bash
ctxt embeddings deprecate ollama-nomic-embed-text@2026-09-26
ctxt embeddings deprecate ollama-nomic-embed-text@2026-09-26 --confirm-token <token>
```

```text
Deprecated ollama-nomic-embed-text@2026-09-26 from 2026-09-26T19:56:48Z: ingest stops writing its vectors then.
Purge allowed from 2026-10-26T19:56:48Z (grace period 720h0m0s): ctxt embeddings purge ollama-nomic-embed-text@2026-09-26
```

**6. Purge it after the grace period** (30 days by default):

```bash
ctxt embeddings purge ollama-nomic-embed-text@2026-09-26 --confirm-token <token>
```

```text
Purged ollama-nomic-embed-text@2026-09-26: deleted 30 embedding rows, its index and its registry entry.
```

Purging can't be undone. Until then the old model is your way back.

## Commands

### `register`

```bash
ctxt embeddings register <model_id> [--embedding-provider B] [--embedding-model M] [--embedding-endpoint URL] [--dimension N]
```

- The provider is resolved like every embedding command: flags, `CTXT_EMBEDDING_*`, `-c providers.embedding.*`, the config file, the defaults. Preview it with `ctxt embeddings provider` and the same flags.
- Register embeds one fixed string and records the vector's length as the model's dimension. If the provider can't be reached, nothing is registered.
- `--dimension N` is a check: when the measured dimension differs, the command fails with exit code 4 and registers nothing. `providers.embedding.dimension` in config (or `-c`) is checked the same way when it applies to the model being registered; `--dimension` wins when both are set.
- The registry entry stores the backend, model, endpoint and `api_key_env` (the variable's name, never the key). Backend and model are fixed from then on; endpoint and `api_key_env` stay overridable per run.
- A model ID may use letters, digits and `. _ : @ / + -`, must start with a letter or digit, and has at most 200 characters. It names one vector space: to register a different model, use a new ID, such as a later date.
- The dimension limit is 8192 on SQLite and 2000 on Postgres.
- Registering never changes the default. It builds the model's vector index right away (`Index: ready`).
- `--dry-run` resolves the provider, probes the dimension and runs every check a real run does, then prints what would be registered. It writes nothing: no registry entry, no index. With `--format json` the output has `"dry_run": true` and `"index": "skipped"`.

### `list`

`ctxt embeddings list` shows every model: dimension, the default (`*`), coverage, objects waiting to be embedded, and when it was registered and deprecated. Coverage is the fraction of objects with a vector for the model; an empty database reports `1.00`. Waiting counts the objects queued because [their embedding failed](#when-embedding-fails-at-capture) or because they [came from another instance](#objects-from-another-instance). `--format json` gives the same fields for scripts.

### `provider`

`ctxt embeddings provider [model_id]` prints the backend, model, endpoint, `api_key_env` and dimension a command would use, with the layer each came from. It accepts the same `--embedding-*` flags, env and `-c` as the other commands and never prints a key. With a `model_id` it resolves the way a command targeting that model does: backend, model and dimension show as "fixed by registry". Details: [Check what a command will use](https://github.com/ContextHelp/ContextHelp/blob/next/docs/environment-variables/ai-providers.md#check-what-a-command-will-use).

### `migrate`

```bash
ctxt embeddings migrate --to <model_id> [--rate-limit N/s] [--batch N] [--dry-run]
```

- Queues an `embeddings:migrate` job for the instance's dpkms. The job embeds every object that has no vector for the model, using only that model's provider. If no dpkms is running, the job starts when dpkms does.
- It keeps going after `ctxt` exits and resumes after a dpkms restart. A re-run never embeds an object twice, since it only looks at objects still missing a vector.
- One dpkms runs the job at a time, even when several share a database: the one running it holds a lease, renewed every 10 seconds. If that dpkms dies without shutting down, the job resumes, on any dpkms serving the database, once the 30-second lease runs out (within about a minute and a half).
- `--rate-limit` caps provider calls per second (default: no cap). `--batch` sets objects per page (default 100, at most 1000).
- `--dry-run` prints how many objects lack a vector and queues nothing.
- A model that answers an object with an all-zero vector has failed it.
- An object edited, or given new classes, while it was being embedded has failed: the vectors of its earlier text are deleted. Run `migrate` again.
- While a `migrate` job for the model is queued or running, another `migrate` reports it and queues nothing. A [retry job](#when-embedding-fails-at-capture) doesn't count. A model that is complete queues nothing.
- dpkms applies its own runtime overrides to the job. To run it against a remote Ollama, start dpkms with `CTXT_EMBEDDING_ENDPOINT=http://127.0.0.1:11555`.
- There is no cost cap (`--budget-usd`) and no pause. To stop a run, cancel the job; to continue, run `migrate` again.
- `ctxt upgrade run --budget` charges the embedding step's calls too. An embedding model on a remote Ollama server is unpriced, so `--budget` refuses any selection whose pipelines embed with it. A host given by name counts as remote even when it resolves to a private address; only `localhost`, loopback and private IP addresses count as local. See [AI providers](../../environment-variables/ai-providers.md).

#### Follow a migration

```bash
ctxt upgrade status
```

```text
Upgrade state: in_progress
  Bucket:    embeddings_migrate
  Target:    ollama-snowflake-arctic-embed2@2026-09-26
  Progress:  9/30 (30%)
  ETA:       6s
  Started:   2026-09-26T19:56:26Z
```

- `ctxt upgrade status` reads the instance ctxt resolves: `--instance`, `CTXT_INSTANCE` or `ctxt instance use`, else the first `server.urls` entry, with its token. Pass `--server` for any other URL. It exits 70 when nothing answers there.
- `--watch` refreshes until the state is idle. `--format json` returns the `/healthz` upgrade envelope: `state`, `bucket` (`embeddings_migrate`), `target` (the model ID), `done`, `total`, `failed`, `eta_seconds`, `last_error`.
- While a job runs, a `ctxt` command that calls the instance's API prints a one-line `ℹ ctxt: upgrading embeddings_migrate; …` banner on stderr, once per command. It comes from the `X-Dpkms-Upgrade` response header, so it shows for a remote instance too. `--quiet`, `--no-hints`, or a stderr that is not a terminal, hides it.
- When a run ends it goes back to `idle`, unless objects failed.

#### When objects fail

An object the provider rejects is counted, skipped, and left for the next run. A run that ends with failures, or is cancelled, leaves the state at `failed`, and `ctxt upgrade status` exits 1:

```text
Upgrade state: failed
  Bucket:    embeddings_migrate
  Target:    ollama-nomic-embed-text@2026-09-26
  Progress:  30/30
  Failed:    30 objects
  Last error: 30 of 30 objects not embedded under ollama-nomic-embed-text@2026-09-26; re-run `ctxt embeddings migrate --to ollama-nomic-embed-text@2026-09-26` to retry them (first: 033b3eca-dac3-4ac0-b3e7-7383fa3a29cc: embed: ollama show (model nomic-embed-text): Post "http://127.0.0.1:11555/api/show": dial tcp 127.0.0.1:11555: connect: connection refused)
```

The `failed` state stays until the next `migrate` run starts. Fix the cause (here dpkms reached Ollama through a tunnel that was down), then run the same `migrate` again: it retries exactly the objects still missing.

#### Stop a migration

```bash
ctxt job list --state running
ctxt job cancel <job-id> --confirm-token=<token>
```

`cancel` needs an `admin` token; run it once without `--confirm-token` and the refusal prints the token. The run stops after the object in flight and the status turns `failed` ("stopped after 22 of 30 objects"). Vectors written so far are kept; `ctxt embeddings migrate --to <model_id>` continues from there.

### `set-default`

```bash
ctxt embeddings set-default <model_id> [--min-coverage F] [--dry-run]
```

- Refused unless the model's coverage is at least `embeddings.min_coverage` (default `0.99`). `--min-coverage` overrides it for one call, from `0` to `1`.
- A deprecated model, or one that isn't registered, is refused too.
- A refusal exits with code 4 and changes nothing: `CONFLICT: set-default: <id> covers 0.00 of the corpus, below the minimum 0.99; the default is unchanged`.
- The flip is one transaction: there is never more than one default, and a concurrent flip waits. Promoting the current default is a no-op.
- There is no recall check before the flip; compare results yourself before flipping.

Coverage drifts down as new objects arrive that no embedding pipeline touches, such as entity pages. Before a flip, run `migrate --to` for the candidate once more.

### `deprecate`

```bash
ctxt embeddings deprecate <model_id> [--on DATE] --confirm-token <token>
```

- From the date on, new captures are no longer embedded with the model, and it can't become the default. Its vectors and index stay until `purge`.
- `--on` takes `2026-10-01` (start of that day, local time), a local date-time `2026-10-01T09:00:00`, or RFC 3339 `2026-10-01T09:00:00Z`. Without it, the deprecation takes effect now. A date in the past is refused, because it would shorten the grace period.
- The default model can't be deprecated. Promote its successor first.
- Deprecating again without `--on` keeps the date; with `--on` it reschedules.
- `--dry-run` shows the effective date and when purge becomes possible, without the token.

### `purge`

```bash
ctxt embeddings purge <model_id> --confirm-token <token>
```

- Deletes the model's vectors, its vector index, its index signature and its registry entry. This can't be undone.
- Refused, deleting nothing, unless the model is deprecated and `embeddings.grace_period` (default `720h`, 30 days) has passed since the deprecation took effect. The default model is never purged.
- To purge sooner, shorten the grace period for one run: `-c embeddings.grace_period=0s`.
- `--dry-run` reports how many vectors would be deleted.

- A refusal exits with code 4.

`deprecate` and `purge` print their token when run without one.

## Search fallback notice

A query that can't use the default model's index still answers from full-text search, and `ctxt find` says so on stderr. dpkms embeds the query with the provider settings where it runs, so fix a `provider_error` there (`dpkms.yaml`, or `CTXT_EMBEDDING_*` in the `dpkms serve` environment):

```text
notice: semantic search unavailable (<status>): <detail>; results are full-text only
```

With `--format json` the same report is under `diagnostics.semantic` (`status`, `model_id`, `detail`, `notice`).

| Status | Meaning | Fix |
|---|---|---|
| `ok` | The semantic leg ran; no notice. | — |
| `no_default_model` | No model is the default: none registered yet, or none promoted. | `register`, `migrate --to`, `set-default`. |
| `provider_error` | The default model's provider failed: unreachable, no vector or an all-zero one returned, or an override tried to change its backend or model. | `ctxt embeddings provider <default id>` shows what was used; fix the endpoint or drop the override. |
| `dimension_mismatch` | The provider returned vectors of another length than the model's registered dimension; a different model is answering at that endpoint. | Point the endpoint at the registered model, or register the new one under a new ID and switch. |
| `index_missing` | The default model has no measured dimension, or has no vector index even though opening the database rebuilds every missing index. | No index: the open skipped the model and logged why just before the notice (`embedding index skipped`), usually stored vectors whose length differs from the registered dimension. Restarting doesn't help. For either cause, register the model under a new model_id (register measures the dimension), `migrate --to` it, then `set-default`. |
| `low_coverage` | The default model's index holds no vectors at all. | `ctxt embeddings migrate --to <default id>`. |

With `search.fallback_to_fts: false` in ctxt's config, `find` sends `fallback_to_fts: false` and fails instead when the status isn't `ok`: dpkms answers 422 `SEMANTIC_UNAVAILABLE` and `find` exits 2. The default is `true`.

## Troubleshooting

### Ollama answers all-zero vectors

**Symptom.** `returned an all-zero vector` for a text that fails every time, then for most other texts until the model is unloaded. Seen with `qwen3-embedding` on Ollama 0.40.25 on an Apple GPU; it did not happen on the CPU.

**Cause.** A fault in the model server. There is no setting to change.

**What ctxt does.** With the Ollama provider, ctxt unloads the embedding model it just called (`keep_alive: 0`), which also unloads it for other users of that Ollama. It unloads no other model.

- Embedding a stored text (capture, re-analysis, `migrate`, retry): ctxt reloads and asks again, then reloads and asks with a space in front of the text. The stored text is not changed. Ollama unloads a model once it has finished the requests it is serving, so ctxt waits for that, up to 30 seconds, before it asks again. A reload takes seconds, within the 10-minute limit of the call.
- A search question or a related-items lookup doesn't wait: it gets `provider_error` (search falls back to full text), and the model is unloaded for the next call.
- After 3 texts in a row that stayed all zero despite the reloads, ctxt logs that and stops asking again for 10 minutes, or until the model answers with a vector. In that time it unloads the model at most once a minute. A text that stayed all zero because the model was too busy to unload does not count.

A reloaded model loses a per-request `keep_alive` that kept it in memory on purpose. `OLLAMA_KEEP_ALIVE` is not affected.

ctxt logs a warning when a text only embedded with the space, and when no attempt worked. A text that still fails is [retried](#when-embedding-fails-at-capture) like any failed call.

## Duplicates

Duplicate detection runs in dpkms at capture time, so its settings go in `dpkms.yaml`:

```yaml
duplicates:
  policy: warn              # warn | keep | drop
  check_exact: true         # same content hash or source key
  check_similar: false      # near-duplicates by vector similarity
  similarity_threshold: 0.95
```

- **Exact duplicates** (same content hash or source key) are checked when content is submitted, before a job is queued.
- **Near-duplicates** are off by default. With `check_similar: true`, a `dedup` step runs right after the embedding step in every pipeline that embeds. It compares the new object's vector under the default model with that model's index. A cosine similarity at or above `similarity_threshold` makes it a near-duplicate. Without a default model the check is skipped.

What each policy does:

| Policy | Exact duplicate | Near-duplicate |
|---|---|---|
| `warn` (default) | Queued as usual; the server logs a warning. | Stored and recorded on the new object; warning logged. |
| `keep` | Queued as usual. | Stored and recorded on the new object. |
| `drop` | Not queued; submitting answers with the existing object's ID. | Not stored; the job completes with the existing object's ID. dpkms logs `INFO jobs: near-duplicate dropped, not stored job=… duplicate_of=…`. |

A near-duplicate is recorded in the new object's metadata. dpkms logs `WARN dedup: near-duplicate detected object=… duplicate_of=… similarity=… model_id=…` under `warn`.

Every dedup decision (exact or near) is also written to the audit log as `dedup.exact` or `dedup.similar`, with the duplicate's ID, similarity, policy and model, and no content. List them with `ctxt audit list --event-type dedup.similar`.

```bash
curl -s http://localhost:8080/api/v1/objects/<id> | jq '.metadata | {duplicate_of, duplicate_similarity, duplicate_kind}'
```

```json
{
  "duplicate_of": "fad40b89-0e1d-4339-a205-dca4958b126b",
  "duplicate_similarity": 0.9898723559454083,
  "duplicate_kind": "similar"
}
```

To turn the near-duplicate check off for one pipeline while keeping it elsewhere, skip its `dedup` step:

```yaml
pipelines:
  overrides:
    text.short:
      skip_steps: [dedup]
```

## Settings

| Key | Default | Used by |
|---|---|---|
| `providers.embedding.backend` / `model` / `endpoint` / `api_key_env` | `ollama` / `nomic-embed-text` / `http://localhost:11434` / unset | `register`, and ingest and `find` queries on the dpkms host when no model is registered ([reference](https://github.com/ContextHelp/ContextHelp/blob/next/docs/environment-variables/ai-providers.md#embedding-provider)) |
| `providers.embedding.dimension` | unset | Shown by `provider`; `register` checks it against the measured dimension |
| `providers.embedding.query_prefixes` | built-in per model | `find` questions on the dpkms host ([question prefix](https://github.com/ContextHelp/ContextHelp/blob/next/docs/environment-variables/ai-providers.md#question-prefix)) |
| `embeddings.min_coverage` | `0.99` | `set-default` |
| `embeddings.grace_period` | `720h` | `purge` |
| `duplicates.policy` / `check_exact` / `check_similar` / `similarity_threshold` | `warn` / `true` / `false` / `0.95` | Capture in dpkms |
| `search.fallback_to_fts` | `true` | `find` when the semantic leg can't run (ctxt config; sent with each query) |

A per-pipeline `pipelines.overrides.<name>.providers.embedding` is ignored with a warning: each registered model's own entry decides its provider.

## Related

- [Turn on semantic search](../workflows/semantic-search.md)
- [Embedding provider settings](https://github.com/ContextHelp/ContextHelp/blob/next/docs/environment-variables/ai-providers.md#embedding-provider)
- [Runbook](./runbook.md)
