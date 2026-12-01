# Configuration

`ctxt` and `dpkms` read YAML config files that share one schema: the
`Config` type in `internal/config/config.go`. Loading a config never writes
a file. This page covers the layers, the template, and the sections that
need more than a one-line comment. File locations, which binary reads which
key, and the full key list: [../configuration-structure.md](../configuration-structure.md).

---

# Configuration Layers

Each binary reads its own file: `ctxt` reads `ctxt.yaml`, `dpkms` reads
`dpkms.yaml`. Lowest to highest:

1. **Defaults** (compiled into the binary)
2. **System config** (`/etc/contexthelp/<bin>.yaml`)
3. **User config** (`$XDG_CONFIG_HOME/contexthelp/<bin>.yaml`)
4. **Project config** (nearest `.contexthelp/<bin>.yaml`)
5. **`-c <path>` files**
6. **Bound environment variables** (e.g., `CH_STORAGE_TYPE=sqlite`)
7. **`-c key=value` overrides**
8. **Command flags**, on commands that prefer them (e.g., `dpkms serve --port 8181`)

`CTXT_CONFIG=<path>` replaces layers 2–4 with that one file. Values are
literal: `${VAR}` is not expanded. Full detail:
[cli-flag-binding.md](cli-flag-binding.md).

Only the variables listed in
[cli-flag-binding.md](cli-flag-binding.md#environment-variables-bound-to-config-keys)
map to config keys; every env var is in
[../environment-variables/README.md](../environment-variables/README.md).
Registry tokens are not environment variables: `ctxt registry login <name>`
stores them in the OS keychain.

Keys the schema does not declare are ignored on load, so a misspelled key
leaves its setting at the default. `ctxt config validate` lists them as
warnings.

---

# Template

[`config/config.example.yaml`](../../config/config.example.yaml) lists the
keys either binary acts on, each commented out with its default and, for
enum keys, the accepted values. Copy it to `ctxt.yaml`, `dpkms.yaml` or
both, and uncomment what you need:

```bash
cp config/config.example.yaml ~/.config/contexthelp/dpkms.yaml
$EDITOR ~/.config/contexthelp/dpkms.yaml
CTXT_CONFIG=~/.config/contexthelp/dpkms.yaml ctxt config validate
```

[`config/config.minimal.yaml`](../../config/config.minimal.yaml) holds the
few settings people change first. A test decodes every `config/*.yaml`
strictly and validates it, so the templates hold only real keys.

Declared but not read by any command: `retrieval`,
`conventions`, `inbox`, `audit`, and the `i18n` keys other than
`languages` (printed by `ctxt config show`, used nowhere else). Setting
them has no effect.

---

# Storage Configuration

```yaml
storage:
  type: sqlite                          # sqlite | postgres
  data_dir: /srv/contexthelp            # default: $XDG_DATA_HOME/contexthelp
  path: /srv/contexthelp/db.sqlite      # default: <data_dir>/db.sqlite
```

- `type`: `sqlite` (default) or `postgres`. There is no other backend.
- `data_dir`: holds `run/` (pidfiles, `ctxt instance use` selection,
  upgrade state) and the default database and blob paths. Set it with
  `CTXT_DATA_DIR` or `dpkms --data-dir` too. `ctxt` finds local instances
  in its own `<data_dir>/run`, so `ctxt` and `dpkms serve` must share it.
- `path`: the SQLite file, or the PostgreSQL connection string.

Paths are used as written; `~` is not expanded.

---

# Blob Storage Configuration

Externalizes oversized object content out of the database into a blob
store. Above the threshold, the object's raw content is replaced with a
`blob://<hash>` reference and read back on demand; at or below it,
content stays inline.

The keys live under `storage.blob`. `dpkms serve` and every command that
opens the store use this blob store. With nothing configured it is the
`local` backend in `blobs/` under the data directory. An unknown backend,
or `local` with an empty `local.path`, stops the command at startup.

```yaml
storage:
  blob:
    backend: local                 # local | s3 | garage
    threshold: 65536               # bytes; 0 disables externalization
    local:
      path: /srv/contexthelp/blobs # default: <data_dir>/blobs
    s3:
      endpoint: ""                 # custom endpoint for non-AWS providers
      region: us-east-1
      bucket: ""                   # required for s3 and garage
      prefix: ""                   # key prefix within the bucket
      use_path_style: false        # true for MinIO and many self-hosted stores
      presign_expiry: 1h
      max_retries: 3
```

## Backends

| Backend | When to use |
|---------|-------------|
| `local` | Default. Single machine; sharded directory under `local.path`. |
| `s3` | AWS S3 or any S3-compatible store (R2, B2, Spaces, MinIO, ...), with an optional custom `endpoint`. |
| `garage` | [Garage](https://garagehq.deuxfleurs.fr), a self-hosted S3-compatible store. Sets `use_path_style: true` and, when `region` is empty, `region: garage`. Requires `s3.endpoint`. |

## Credentials

Config files do not expand `${VAR}`: `s3.access_key` and `s3.secret_key`
would be the literal credentials. Leave both unset and export
`CTXT_BLOB_S3_ACCESS_KEY` and `CTXT_BLOB_S3_SECRET_KEY`, which override the
file. Container deployments: [../deployment/docker.md#blob-storage-and-providers](../deployment/docker.md#blob-storage-and-providers).

```yaml
storage:
  blob:
    backend: s3
    s3:
      endpoint: http://minio:9000
      bucket: ctxt-blobs
      use_path_style: true
```

To stand up a single-node Garage for development, see
[`test/integration/blob_garage_test.go`](../../test/integration/blob_garage_test.go),
which embeds a complete `garage.toml` and bootstrap sequence.

## Key layout

`{prefix}/{hash[0:2]}/{hash[2:4]}/{hash}`, with a `.meta.json` sidecar per
blob holding its content type, size and content hash. The hash covers the
content and its source.

## Behavior at the threshold

- Content of `threshold` bytes or less is stored inline.
- Larger content goes to the blob store (idempotent: the same hash is
  stored once); the object keeps `blob://<hash>` and the metadata keys
  `blob_key`, `blob_original_size`, `blob_content_type`.
- `threshold: 0` disables externalization: all content stays in the
  database.

Reads (API, MCP, direct store) return the content, not the reference: a
single object whole, list and search results at most `threshold` bytes
with `metadata.content_truncated` set.

---

# Server Configuration

`dpkms serve` settings (listener ports, `workers`, `access`, `auth`,
`allowed_hosts`, `ui.session`, `quotas`) are covered in
[../manual/reference/config-and-permissions.md](../manual/reference/config-and-permissions.md#server-settings).
A `protected` or `public` instance needs `server.auth`, or serve refuses to
start.

## Client endpoints (ctxt)

`ctxt` talks to exactly one dpkms instance per command. `server.urls`
lists the instances it knows; `server.token` is the default bearer token.

```yaml
server:
  token: <default token>
  urls:
    - name: home                         # optional, unique; select with --instance home
      url: https://dpkms.example.ts.net:8080
      token: <token for home>            # overrides server.token for this entry
    - http://127.0.0.1:8080              # bare URL: no name, no own token
```

Without `--server`, `--instance`, `CTXT_INSTANCE` or `ctxt instance use`,
commands use the first entry and never fall back to another. See
[`ctxt instance`](api-cli.md#ctxt-instance) for the resolution order.
Tokens come only from config, never from flags.

---

# Federation Configuration

Push replication between dPKMS instances.

### Outbound peers (`federations`)

Each entry describes one remote dPKMS instance to push to.

```yaml
federations:
  - name: home-server
    url: https://home.example.com:8080
    token: <home-server-token>   # literal; keep this file 0600
    sync_mode: async
    interval: 5m

  - name: local-replica
    url: file:///mnt/backup/dpkms.db
    sync_mode: inline
    blob:                        # optional; file targets only
      backend: local
      local:
        path: /mnt/backup/blobs
```

| Field | Type | Description |
|-------|------|-------------|
| `name` | string | Unique local identifier |
| `url` | string | Remote HTTP endpoint or `file://` path |
| `token` | string | Bearer token sent to the remote instance, written literally (config files do not expand `${VAR}`) |
| `sync_mode` | string | `async` (scheduled) or `inline` (immediate) |
| `interval` | duration | How often to sync; required for `async` |
| `blob` | object | File targets only: the target instance's blob store, same keys as `storage.blob` (`backend`, `threshold`, `local.path`, `s3.*`). A local push copies each pushed object's blob into it. Unset, or `local` without `local.path`: `blobs/` beside the target database. `ctxt config validate` checks it like `storage.blob`; set on an `http(s)` target it is an error |

Each `async` tick pushes only the objects changed since the target's
watermark: the change sequence of the last object the target
acknowledged. The store stamps every object insert and update with the
next change sequence, so an import, a restore or an object a receiver
forwards on is pushed whatever `updated_at` it carries. A `file://` target keeps its watermark in its own database,
an `http(s)` target's watermark lives in the source's, both under `name`.
Objects go 100 per batch; to an `http(s)` target, in requests of at most
4 MiB of objects, content inline; a larger object goes alone. A refused
batch leaves the watermark where it was and is re-sent on the next tick.
An object that fails 3 ticks in a row on its own — its source blob is
gone, or the receiver answers 413 to it sent alone (over the receiver's
`federation.max_request_bytes` or a proxy's limit) — is skipped: dpkms
logs `federation: skipping object after repeated push failures` with its
id, and the rest of the batch goes through. Only a blob the source store
reports missing counts: a store that cannot be read (network, timeout,
S3 5xx or access denied) fails the tick and the next one retries, however
long it lasts. Editing the object sends it again. Renaming an entry starts its watermark over.

### Inbound auth (`federation`)

```yaml
federation:
  token: <accept-token>        # literal; keep this file 0600
  max_request_bytes: 268435456 # default (256 MiB)
```

Set `token` to require a Bearer token on incoming push requests.
Empty = accept any token (use only in trusted network environments).

`max_request_bytes` caps one push request body; a larger one gets
`413 PAYLOAD_TOO_LARGE`. Unset or `0` is 256 MiB; the minimum is 4 MiB,
the objects a pusher batches per request. An object over the pusher's
4 MiB cap goes alone with its raw and text content inline, so the
default takes the largest object a pipeline reads (50 MB file) with
room for JSON escaping. An object captured directly (CLI or API), which
nothing caps, can exceed it: the pusher skips it after 3 ticks. Raise
the limit on the receiver to take it.

---

# Daemon Runner Configuration

Both `ctxt` (ambient daemon) and `dpkms` (`serve`, `ps`, `shutdown`) accept an
opt-in `daemon` block to launch daemons on an existing pod via the standalone
`pod` CLI:

```yaml
daemon:
  runner: local                      # local (default) | pod
  pod:
    name: dev-pod
    autostart: true
    timeouts:
      probe: 10s
      query: 15s
      exec: 90s
      lifecycle: 5m
    ctxd_bin: ctxd                   # ctxt only
    server_url: https://dpkms.example.net # ctxt only
    dpkms_bin: dpkms                 # dpkms only
    data_dir: /workspace/contexthelp # dpkms only; required for runner=pod
    dpkms_port: 8080                 # dpkms only
    local_port: 0                    # 0 picks a free loopback port
```

- When `daemon.runner` is `local` (default), `pod` is never probed or invoked.
- Project-layer config files (`.contexthelp/ctxt.yaml`, `.contexthelp/dpkms.yaml`)
  may not set `daemon.*` keys; commands refuse with exit code `2` naming the file.
- Full lifecycle and flag reference: [../pod-runner.md](../pod-runner.md).

---

# Job Executor Configuration

`dpkms serve` defaults to in-process job execution (`jobs.executor: local`),
never probing `pod`. To offload heavy Stage 1 ingestion pipelines to ephemeral
pods, configure `jobs.executor: pod` and `jobs.pod.*` in user config:

```yaml
jobs:
  executor: local                 # local (default) | pod
  pod:
    provider: ""                  # empty defers to pod's own config
    image: ctxt-pod-worker:local
    dpkms_bin: dpkms
    max_inflight: 4               # set server.workers >= max_inflight
    max_pods_per_hour: 120        # 0 = unlimited
    max_pod_duration: 5m          # must be < jobs.stale_timeout
    fallback_local: false
```

- Project-layer `.contexthelp/dpkms.yaml` files may not set `jobs.executor` or
  `jobs.pod.*` (refused with exit code `2`).
- Topic routing, cost controls, and benchmark break-even guidance:
  [../pod-job-execution.md](../pod-job-execution.md).

---

# Instance language

```yaml
language: fr             # en (default) | fr | es | de | it | ar | pt
i18n:
  languages: [en, ar]    # the other languages the instance handles (default empty)
  translate: false       # reserved: no effect yet
  tags: false            # reserved: no effect yet
```

`language` is the instance's main language, the one it writes in: answers,
briefs and consolidated knowledge, and the fixed headings and markers around
them (Sources, Conflicts, `[conflict]`, "not checked"). Every instance has
one. It is an ISO 639-1 code from the languages `doclang` can detect (`en fr
es de it ar pt`), so the output language can be checked. Any other value is
a usage error (exit 2) that lists the supported codes; `ctxt config
validate` reports it too. Case and surrounding spaces are ignored.

- Set it in any config layer, with `CTXT_LANGUAGE`, or per run with
  `-c language=fr`. The usual precedence applies.
- A request's own language (`--language`, an MCP argument) beats the
  setting; the setting beats `en`.
- The writer runs where `dpkms` runs, so the dpkms instance's value is the
  one that counts. `dpkms` reports it as `main_language` in `GET /healthz`
  and `ctxt status` prints it; `ctxt config show` prints the local value.
- Ingest does not use it: summaries, tags and graph extraction keep
  following each document's own language. Embeddings, search, stored claims
  and quotes, `find` result lists and entity slugs do not use it either.

`i18n` is the optional multi-language block. `i18n.languages` lists the
other languages the instance handles, as the same codes. The main
`language` must not be listed there and a code may appear once: either is a
validation error (a load error, exit 2 for an unsupported code). Nothing
reads the list yet. `i18n.translate` and `i18n.tags` are reserved switches
with no effect yet. `ctxt config show` always prints `language` and the
`i18n` block.

The removed keys `i18n.main_language`, `i18n.enabled`,
`i18n.preferred_languages`, `i18n.auto_translate` and `i18n.translate_tags`
fail config load with a message naming the replacement.

The fixed strings live in a bundled table in `internal/doclang`, one row per
supported code, so they are deterministic and tested.

---

# Entity merge

```yaml
knowledge:
  entities:
    merge:
      auto_threshold: 0.90     # cosine at or above which a vector match may merge (with a signal and a verdict)
      review_threshold: 0.80   # cosine at or above which a pair is a candidate
      jaro_winkler: 0.92       # key similarity at or above which two names are a lexical candidate
      batch: 8                 # pairs per model call (1 to 16)
```

These tune `ctxt entity merge --auto --semantic`, which finds entities named
differently in different languages (Allemagne, Germany) and merges them when
a corroboration signal and a local model agree. They are starting values;
`0` or an unset key means the default. `review_threshold` must not exceed
`auto_threshold`; a value outside 0..1 or a `batch` outside 1..16 is a
validation error. A lexical match (a shared name, the same consonant
skeleton, a Jaro-Winkler score at `jaro_winkler`) needs no cosine, but
still needs a signal and the verdict. See [entity labels and
merge](../operations/runbooks/entity-labels-and-merge.md).

---

# Claim links

```yaml
knowledge:
  claims:
    link:
      cross_language_only: false   # judge only pairs whose two claims are in different languages
      max_pairs: 120               # pairs judged per object
      max_calls: 12                # model calls per object
      batch: 8                     # pairs per call (1 to 16)
      top_k: 8                     # candidates kept per claim, by cosine
      pool: 200                    # candidates read per claim before ranking
      min_cosine: 0.75             # prefilter: pairs less alike than this are dropped
      structure_min_cosine: 0.5    # pairs stating different values of one measurement are judged from this cosine up
      quote_cosine: false          # also compare the two quotes' vectors and take the higher cosine
      call_timeout: 3m             # one model call is cut off after this
```

These tune the job that links claims across objects and languages
(`duplicates`, `complements`, `supersedes`, `contradicts`; see
[claims](../operations/runbooks/claims.md)). `0` or an unset key means the
default. A bound that cuts an object short is recorded on it as
`link_truncated`. A pair under `min_cosine` is still judged when its two
claims state different values of one measurement (a figure of the same
kind: money, length, area, power, percent, duration; or a count of the
same noun; dates alone do not qualify) and its cosine reaches
`structure_min_cosine`; a value not below `min_cosine` turns this off. The
edge records why the pair was judged in `admitted_by` (`cosine` or
`structure:<kinds>`). The job uses only local models; `call_timeout` is the
bound on a call because Ollama ignores a reply-token cap.
# Consolidated retrieval

```yaml
knowledge:
  consolidate:
    seed: 20                # objects of the hybrid search that seed a knowledge set
    max_query_entities: 5   # entities the query may link to
    max_entities: 8         # entities a set expands
    hub_fraction: 0.20      # share of objects above which an entity is a hub, never expanded
    max_candidates: 400     # claims a set starts from
    max_statements: 60      # statements per page
    max_evidence: 3         # evidence entries per statement (the rest are counted)
    max_per_object: 5       # statements of one object per page
```

These bound what `ctxt find --consolidate`, `POST /api/v1/consolidate` and the
MCP `consolidate` tool return. They are starting values; `0` or an unset key
means the default, a negative count, a `hub_fraction` outside 0..1 or a
`max_statements` above 500 is a validation error. A bound never cuts
silently: the answer's `coverage` names what was cut. An entity is a hub only
when at least 5 objects mention it. The output language of a request is the
top-level `language`, or the request's own.

---

# Composition

```yaml
knowledge:
  compose:
    budget_usd: 0.25               # most a request may spend at a hosted model
    allow_hosted_for_shared: false # a hosted writer for a viewer who is not the owner
    local_only: false              # refuse a hosted writer outright
    max_calls: 10                  # model calls per request, retries included (at most 50)
    max_groups: 8                  # group calls of a fat topic; one more call writes the lead
    parallel: 2                    # group calls at once
    input_tokens: 6000             # estimated input tokens per call, for local models
    pages: 5                       # pages of the knowledge set read before writing
    call_timeout: 3m               # one model call; not every provider honors a reply-token cap
```

These govern `ctxt compose --about`, `POST /api/v1/compose`, the MCP `compose` tool and the `translate` option of consolidation, all of which write with `providers.llm`. A local model (this machine or its private network) is always allowed. A hosted model is used only for the owner (or with `allow_hosted_for_shared`), only when the model catalog has a price for it, and stops at the budget; passages of classed objects are never sent to one. `0` or an unset key means the default; a negative value, `max_calls` above 50 or a negative `budget_usd` is a validation error.

---

# Validation Tools

```bash
ctxt config paths              # files ctxt reads, in order
ctxt config show               # merged config (files + env + -c)
ctxt config validate           # every validation error, unknown-key warnings, secret scan
ctxt config doctor             # schema, secrets, permissions, deprecated keys
```

`ctxt config validate` checks `language`, `i18n.languages`, `knowledge.entities.merge`, `knowledge.claims.link`, `knowledge.consolidate`, `knowledge.compose`, ports, `server.access` and auth roles and
tokens, quotas, `storage.blob`, `duplicates`, `federations`, `embeddings`,
`secrets.backend`, registry auth, and rejects `${VAR}` values; it exits 1
on any error. `ctxt config` commands read `ctxt.yaml`; point `CTXT_CONFIG`
at `dpkms.yaml` to check it. `dpkms config` offers only `path` and `paths`.
