# REST API

This document specifies the ContextHelp REST API: available endpoints, request/response formats, query parameters, conventions, and **mention-aware** semantics. The REST API provides a thin, consistent interface over the job system, pipelines, storage, query engine, registries, and entity-resolution subsystems.

There is no plugin system ([ADR-078](../decisions/ADR-078-no-plugin-system.md)): nothing adds routes or response fields outside the dpkms binary.

## Principles

- Local-first API surface.
- Job-based ingestion for deterministic processing.
- Write path mediated through durable jobs.
- Read path supports multi-source retrieval.
- Extended RSQL Query Language with **mention operators**.
- Entities, mentions, hints, and tags are independent semantic layers.
- I18N/L10N optional but exposed consistently.

## Base URL

Default:

- `http://127.0.0.1:8080`

Configurable in ContextHelp settings.

## Authentication

Supported modes:

- API key via `Authorization: Bearer <token>` or `X-API-Key: <token>`
- Web UI session cookie, browser only; minted by `ctxt ui open` (see [Sign in to the web UI](../manual/workflows/web-ui-sign-in.md)). Its scopes are the minting token's intersected with the web UI's set
- Optional mTLS
- Optional reverse-proxy auth integration

Private instances (loopback, no `server.auth`) accept requests without a token. On protected and public instances:

- Every `/api/v1` route but `GET /whoami` requires one scope (`read:objects`, `write:objects`, `delete:objects`, `process:inbox`, `admin:audit`, ...); a route that declares no scope is refused to every token. A token's roles (`admin`, `writer`, `reader`) expand to its scopes. Route-to-scope table: [config-and-permissions](../manual/reference/config-and-permissions.md#inbound-auth-roles-and-scopes).
- A missing or invalid token gets 401 `UNAUTHORIZED`.
- A valid token without the route's scope gets 403 `INSUFFICIENT_SCOPE`, with `details.required_scope` and a `WWW-Authenticate: Bearer error="insufficient_scope", scope="..."` header (RFC 6750).
- `GET /api/v1/whoami` returns the caller, with `via` (`token`, `session`, or `none` on a private instance). Any valid key may call it, whatever its scopes: a key narrowed to `read:objects` still learns who it is. The answer names only the caller (and, for a shared viewer whose key holds `read:system`, its banner):

```json
{"principal": "phone", "provider": "static", "roles": ["writer"], "scopes": ["read:objects", "write:objects", "..."], "via": "token"}
```

A web UI session cookie reports the session's narrowed scopes and the session itself:

```json
{"principal": "phone", "provider": "static", "roles": ["writer"],
 "scopes": ["read:objects", "read:inbox", "read:feeds", "read:jobs", "write:jobs", "read:registries", "read:system", "signout:ui"],
 "via": "session",
 "session": {"id": "uis_3f2a…", "kind": "ui", "created_at": "…", "idle_expires_at": "…", "expires_at": "…"}}
```

Invite and sign-in links (`ctxt share invite`, `ctxt principal link`) open the web UI at `/ui/invite` and `/ui/signin` with the ticket in the fragment; the page redeems it for the session cookie. For a browser signed in through an invite or a sign-in link, the session is bound to the `link` identity the redemption created, with the principal's role scopes narrowed to the web UI's set. `ctxt principal identity remove` on that identity ends the session; revoking the principal also ends it.

The sign-in ceremonies (`POST /ui/auth/session`, `/ui/invite/session` and `/ui/signin/session`) share one budget per client address: ten attempts a minute, then 429 `RATE_LIMITED` with a `Retry-After`. A ceremony on a request that already carries a live session is refused with 409 `SESSION_ACTIVE`: the browser signs out first. Every ticket is single use; a second redemption is 401 `INVALID_TICKET`.

Sharing routes (see [Share your network](../manual/workflows/sharing.md)): audiences, share policies, grants and the ceiling under `admin:shares`; a key's own policy binding under `write:self`. Audiences and policies may be named by id or by name in a path or a body. A policy document goes in the `document` field of a JSON body, as YAML or JSON text. The instance validates it and refuses one that does not parse with 400 naming the field. Every response is the plain record with its id. `POST /share/invites` takes an optional `audience` the person joins on accepting, and `GET /whoami` reports `shared: {owner, policies}` for a non-owner principal with a grant in force, when its key holds `read:system`.

## Content Types

- JSON: `application/json`
- UTF-8 for all text

## Error Format

```json
{
  "error": {
    "code": "INVALID_QUERY",
    "message": "Failed to parse query: unexpected token",
    "details": {}
  }
}
```

Common error codes:

- `INVALID_QUERY`
- `INVALID_MENTION`
- `INVALID_PARAM` (400; `details.param` names the query parameter)
- `UNKNOWN_ENTITY`
- `VALIDATION_FAILED`
- `NOT_FOUND`
- `PRECONDITION_FAILED` (412: a conditional `PATCH` whose `If-Match` names a version the object no longer has; `details.version` is the current one)
- `UNAUTHORIZED` (401)
- `INSUFFICIENT_SCOPE` (403)
- `CREDENTIAL_FOR_OTHER_PRINCIPAL` (403: a key, sign-in link, invite or identity for another principal, asked for by anyone but the owner)
- `OWNER_ONLY_FIELD` (403: a restricted principal set an owner-private field, the `stance`, or on `PATCH /objects/{id}` a `note` or `highlight_color`, or on `PATCH /captures/note` a page's set `note`, or sent `If-Match` there (a condition on the owner-private version: `details.field` is `version`, and no version is named), or asked for an entity's stance spread; `details.field` names it; nothing is stored or counted)
- `PRINCIPAL_REQUIRED` (403: a restricted caller with no principal sent an item capture; it has no list of its own; nothing is stored)
- `OWNER_ONLY_SORT` (400: a restricted principal asked for `GET /objects?sort=stance`; `details.param` is `sort`; nothing is listed)
- `INTERNAL_ERROR`

The error code is the contract; the message text is not. A `500` from
a migrated route, and a `500` from a panic, carries the route's code
and the generic message `internal error (request id <id>)`, never the
underlying error. Other `500`s from the server's own checks carry a
fixed message. The exception, until 2027-03-31: the handlers listed in
ADR-093 Attachment B (waiver W-500) still put the underlying error's
text in their `500` body, and `GET /search` in its `400`.

At error level the server logs only the error's class (a fixed label),
the code, the route pattern and the request id. The underlying error's
text is logged at debug level only, so it is kept only when debug
logging is on. Every response carries the id in `X-Request-ID`: the
client's own `X-Request-ID` when it matches `^[A-Za-z0-9._-]{1,64}$`,
otherwise one the server mints.

## Conventions

- All timestamps are ISO-8601 UTC.
- IDs are opaque strings.
- Pagination uses `limit` + `offset`.
- Boolean parameters use `true`/`false`.

## Reserved Routes

- `/admin/v1/*` is reserved for the **Node Admin API** (used by context.help cloud and other admin clients).

The Node Admin API is documented separately in `docs/api/node-admin-api.md`.

## Mention Semantics in the REST Layer

Mentions appear in three places:

- In **ingestion**, via user-supplied `@entities` in the `mentions` field (legacy `[]string` accepted for backward compatibility).
- In **knowledge objects**, via a `mention_uris` array of `ctxt://entity/<namespace>/<slug>` URIs.
- In **querying**, via mention operators in `q` expressions (`mention==ui.best-practice`, `mention==stripe.api.*`).

Mentions do not influence hints or tags and are resolved through the Entity Registry.

---

## Endpoints Overview

Core endpoints:

- `GET /health`
- `POST /analyze`
- `POST /capture/page`
- `POST /capture/selection`
- `POST /capture/element`
- `POST /capture/item`
- `POST /capture/preview`
- `GET /capture/recent`
- `GET /lists/{id}/items`
- `GET /jobs`
- `GET /jobs/{id}`
- `POST /jobs/{id}/retry`
- `POST /jobs/{id}/cancel`
- `GET /events` (SSE)
- `GET /objects`
- `GET /objects/facets`
- `GET /tags`
- `GET|DELETE /search-history`
- `GET /objects/{id}`
- `GET /objects/{id}/related`
- `PATCH /objects/{id}`
- `DELETE /objects/{id}`
- `POST /objects/{id}/reprocess`
- `GET /objects/{id}/edges`
- `POST /edges`
- `DELETE /edges`
- `POST /lateral/candidates`
- `GET /lateral/candidates`
- `POST /lateral/candidates/{id}/promote`
- `POST /aliases`
- `GET /aliases`
- `GET /aliases/{alias}`
- `DELETE /aliases/{alias}`
- `POST /find`
- `GET /search/graph`
- `POST /inbox`
- `GET /inbox`
- `GET /inbox/queue`
- `POST /inbox/{id}/triage`
- `POST /inbox/{id}/discard`
- `POST /inbox/clear`
- `GET /profiles`
- `POST /profiles`
- `PATCH /profiles/{slug}`
- `DELETE /profiles/{slug}`
- `POST /compose`
- `GET /registries`
- `GET /registries/{id}`
- `GET /entities` (`?q=` searches)
- `GET /entities/resolve`
- `GET /entities/{slug}`
- `GET /entities/{slug}/backlinks`
- `GET /entities/{slug}/stance`
- `GET /entities/registry-pending`
- `POST /entities/registry-pending/approve`
- `POST /entities/registry-pending/reject`
- `GET /pages`
- `GET /pages/{slug}`
- `POST /pages/{slug}/refresh`
- `GET /topic-index`
- `GET /topic-index/{topic}`
- `POST /topic-index`
- `GET /stats`
- `GET|POST /suggest/tags`
- `GET|POST /suggest/mentions`
- `GET /whoami`
- `GET|POST /principals`, `GET /principals/{id}`, `POST /principals/{id}/suspend`, `POST /principals/{id}/revoke`, `POST /principals/{id}/links`
- `GET|POST /principals/{id}/identities`, `DELETE /principals/{id}/identities/{identity}`
- `GET|POST /principals/{id}/keys`, `DELETE /principals/{id}/keys/{key}`
- `POST /share/invites`
- `GET|POST /share/audiences`, `GET /share/audiences/{audience}`, `PUT|DELETE /share/audiences/{audience}/members/{principal}`
- `GET|POST /share/policies`, `GET|PUT /share/policies/{policy}`, `GET /share/templates`, `POST /share/templates/{name}`
- `GET|POST /share/grants`, `DELETE /share/grants/{grant}`, `GET|PUT /principals/{id}/ceiling`, `PUT /share/keys/{key}/policy`
- `GET|POST /self/keys`, `DELETE /self/keys/{key}`, `PUT /self/keys/{key}/policy`, `GET /self/identities`, `DELETE /self/identities/{identity}`, `GET /self/sessions`, `DELETE /self/sessions/{session}`
- `GET /approvals`, `GET|DELETE /approvals/{id}`, `POST /approvals/{id}/approve`, `POST /approvals/{id}/reject`
- `GET|POST /steward/grants`, `GET /steward/grants/{id}`, `POST /steward/grants/{id}/revoke`, `POST|DELETE /steward/grants/{id}/elevate`

---

## Health

### `GET /health`

#### Response

```json
{
  "status": "ok",
  "version": "0.1.0",
  "uptimeSeconds": 12345,
  "storage": {
    "backend": "sqlite",
    "status": "ok"
  },
  "jobs": {
    "workerRunning": true
  }
}
```

---

## Ingestion: Analyze

### `POST /analyze`

Enqueue a job that runs a full enrichment pipeline.

#### Request

```json
{
  "type": "text",
  "content": "Fix signup flow friction",
  "hints": ["#ux", "#bad"],
  "mentions": ["@ui.best-practice", "@stripe.api.checkout"],
  "profile": "founder",
  "pipeline": "auto",
  "language": "en",
  "skipTranslation": false,
  "note": "free-form text, e.g. a transcript",
  "data": {"title": "Self-hosting n8n", "channel": "fireship"},
  "source_key": "youtube:abc123"
}
```

Notes:

- `hints`: each element may hold several tags, separated by commas or spaces in any mix; leading `#` signs on a tag are dropped, and empty tags or a stray separator such as `+` or `&` are ignored, so `["#inspiration #design"]` and `["inspiration", "design"]` store the same two tags. A tag keeps the case it was sent in. A tag that differs only in case from one the object already carries, or from an earlier one in the request, is not added: the stored or first spelling stays (an object stored before this rule may still carry both). A tag holding a control character, a bidirectional control, a zero-width or other invisible character, or invalid UTF-8, a tag over 256 bytes, or more than 100 tags in one request makes the whole request 400 `INVALID_REQUEST`, the message naming the problem, the tag's position and the byte offset, the tag shown escaped; nothing is dropped or repaired. The same rule applies to `tags` in `PATCH /objects/{id}`.
- Multi-word tags: the `tags.joiner` setting names the characters that join the words of one tag. Wherever tags are matched (the `tagged` filter, `GET /tags`, an object's own tags on a re-submission or a `PATCH`), an enabled joiner equals a space, case aside; stored tags keep the spelling they were stored with. Where ctxt shows a tag to be typed back (`ctxt show`, search badges), each space is written as the first enabled joiner. With `hyphen` (or `-`): `machine-learning` matches a stored `machine learning`, which shows as `machine-learning`, and `snake_case` is one ordinary word. With `underscore` (or `_`): `machine_learning` matches `machine learning`, which shows as `machine_learning`. With `both` (or `-_`, the default): `machine-learning` and `machine_learning` both match `machine learning`, which shows as `machine-learning`, whatever was typed. JSON responses carry the stored spelling. Typed into a hint or tag field, a plain tag is stored with each enabled joiner as a space (`machine-learning` is stored `machine learning`); a prefixed tag, `name:rest` with a name of letters, digits, `-` or `_` starting with a letter (`star-list:dev-tools`, `lang:go`, not `https://x` or `10:30`), is kept as written.
- `note` is stored as the object's `inbox_note` (at most 2 MiB); `data` is a JSON object (at most 256 KiB encoded) stored as `metadata.data`. Both are on the draft every pipeline step receives; neither replaces the fetched content. Over a limit: `400 INVALID_REQUEST`.
- `source` is a label for where the content came from: a URL, a file name, `cli`, a watcher's `watch:<mode>:<path>`. It is stored as the object's `source`; its extension helps choose a pipeline and a format. A label that is not a URL is never opened or looked up on the server: every file a pipeline reads is written from the submitted `content`, so send the file's bytes (see `content_encoding`). Only a pipeline that fetches (`url.*`, `feed.*`) goes to an `http(s)` URL. A file-reading job with no content fails, whatever its `source` says. Audio and video steps take audio or video containers only (WAV, AVI, MP3, AAC, Ogg, FLAC, MP4/QuickTime, Matroska/WebM), and OCR takes images only (PNG, JPEG, GIF, TIFF, BMP, WebP). `import.slack` and `import.discord` read an export on the server only in an importer run (`POST /importers/{slack,discord}/run`), which is the owner's; submitted to this route they fail.
- `source_key` is stored as the object's `source_key`. A submission whose key (or content hash) matches a stored object updates it instead of creating another: a non-empty `note` replaces the stored note, a non-empty `data` replaces `metadata.data`, `hints` and `mentions` are added, the object is reinforced, and the job's `result_id` is the stored object. The key is checked before the content hash, and a submission carrying a key, note or data is not dropped by `duplicates.policy: drop`. When the submission's pipeline derives the object from the content it is given (not one that fetches a URL or feed, stages a container's items, or reads a PDF, office, audio or video file) and the content, not binary, differs from the stored content, the body is replaced in place: everything derived from the old body (summaries, sections, decisions, tasks, step tags and mentions, step graph nodes and edges, step metadata, content hash, embeddings of every model) is cleared, and the object is re-derived from the new body with the steps the instance can run (see `ctxt analyze` "Body replacement"). An encrypted object's body is never replaced: the same plaintext, or content the instance cannot decrypt to compare, applies the note, data, hints and mentions only. A refusal (held, an encrypted body that decrypts to other content, a captured original, `encrypt` asked) fails the job. With `"raw": true` the same update applies without analysis (status `raw`, no pipeline, no embeddings until you run `ctxt embeddings migrate --to <model>`, a manual backfill; an archived, discarded or inbox object keeps its status; binary content never replaces a body), the response is the stored object's `object_id`, and a refusal answers `409`: `OBJECT_HELD` for a hold, `CONFLICT` otherwise. The job records the principal that submitted it (`user_principal`, `user_identity`; none for the owner): the worker looks the key up and applies the update as that principal sees the store, so a key that names an object the principal cannot see fails the job with that reason and writes nothing, whatever the body. A content hash held only by an object the principal cannot see is no match: the job completes as for fresh content, with an object of its own, and names nothing of the hidden object. That object stores a hash derived from the held one, not the held one, so a repeat of the content reinforces it, as a repeat of fresh content reinforces the object it made. Concurrent keyed jobs are unordered: the last writer wins. A job no principal submitted (a watcher, the daemon) runs as the system.
- `stance` (optional): the owner's stance on the content, one of `agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree` (exact, kebab-case); absent or `null` is none. Any other value: `400 INVALID_REQUEST`, the message naming the allowed set. Stored as the object's `stance`; on a submission that updates a stored object (same `source_key` or content hash) a stance replaces the stored one and the change is kept in its history (see [Stance and version](#stance-and-version)); no stance leaves the stored one alone. A stance makes the submission an update, so `duplicates.policy: drop` does not drop it. The job carries it as `user_stance`. `POST /pipelines/enqueue` takes it too. From a restricted principal: `403 OWNER_ONLY_FIELD`, nothing stored.
- `llm_timeout` (optional) is a Go duration string such as `"20m"`: the deadline of each model call (`llm`, `vision`, `summarization`) the job makes. It must be between `1s` and `2h` and less than the server's `jobs.stale_timeout` (default 30m); anything else, or a value that is not a duration (`"30"`), is `400 INVALID_REQUEST`. It wins over `providers.<role>.timeout` and pipeline overrides; absent means no override. Refused with `raw: true` (a raw capture runs no model): `400 INVALID_REQUEST`. The job record carries it as `user_llm_timeout`, a duration string such as `"45m0s"`.
- Ambient capture fields (optional, sent by the ambient enqueue client): `ambient_source` and `fingerprint` are stored as the object's `metadata.ambient_source` and `metadata.fingerprint`; `session_id` is stored as the object's `session_id` (JSON `session_id` on object reads; empty for non-ambient captures); `metadata` is a JSON object (at most 256 KiB encoded) stored whole under `metadata.client`, never merged into other metadata keys, and never read by the server or pipeline steps. `ambient_source`, `fingerprint` and `session_id` are at most 512 bytes each. Over a limit: `400 INVALID_REQUEST`; a body over the request cap: `413 PAYLOAD_TOO_LARGE`, only on a protected or public instance (`server.access`) and only above `server.max_analyze_bytes` of content (default 64 MiB, plus room for the note, data and metadata; `0` = no cap). A private (loopback-only, the default) instance has no body cap. The per-field limits above apply in every mode. When the content matches a stored object, first capture wins: the stored `session_id`, `ambient_source`, `fingerprint` and `metadata.client` are kept. These keys are not shared with share-policy viewers or federation peers, and a reanalysis keeps them. The job record carries them as `user_ambient` (`source`, `fingerprint`, `session_id`, `metadata`). Fingerprint dedup is the client's job; the server does not dedup on it.
- `content_encoding` (optional) says how `content` maps to the captured bytes: empty (the default, UTF-8 text as sent) or `base64` (standard alphabet, padded). A JSON string carries UTF-8 only, so a client sends content that is not valid UTF-8 (a PNG, a PDF) base64-encoded with `"content_encoding": "base64"`; the server decodes it before anything else, so the stored content, the content hash and duplicate detection all see the file's bytes. The `ctxt` commands that send content (`capture`, `analyze`, `import`, the watcher, the ambient client) and `dpkms pipeline enqueue` encode content that is not valid UTF-8 themselves and send plain text unchanged; `ctxt capture --inbox` refuses binary, as `POST /inbox` takes no `content_encoding`. Any other value, or content that is not valid base64: `400 INVALID_REQUEST`. Binary content (not valid UTF-8, or holding a NUL byte) is stored in the blob store at any size, the object's `raw_content` holds its `blob://` ref and `text_content` is empty. The body cap applies to the request as sent, and base64 inflates content by about a third, so a binary capture of N bytes needs about 1.34 N of `server.max_analyze_bytes`. `POST /pipelines/enqueue` takes the field too. Over gRPC, `content` is a protobuf string and carries text only.
- Known limitation: reads still JSON-encode the content, which replaces every invalid UTF-8 byte with U+FFFD, so a binary object read through `GET /objects/{id}`, MCP, outbox events or federation push does not return the bytes that were captured. The stored bytes are exact; only these read paths are lossy.
- Routing (no `pipeline`): `type: "text"` content under an `http(s)` `source` is content the client already has (a browser capture, a logged-in page): it routes by its shape to a text pipeline (`text.short`, `text.long`), as it would with no source, and is stored as sent with the URL as its `source`. It is never sent to a `url.*` pipeline, which would refetch the URL and overwrite it. Content that is itself a URL routes by that URL (`url.generic`, `url.github.repo`, ...). The same routing holds on `POST /pipelines/enqueue` and inbox triage. A named pipeline is used as named; here an unknown name is `422 PIPELINE_NOT_FOUND`. The capture endpoints differ: their supplied content is never treated as a URL (see Capture).
- `idempotency_key` (optional): one client-generated key per logical submission. A replay carrying a key the same principal already submitted answers `202` with that job's `job_id` and enqueues nothing, unless that job failed: a replay of a failed job re-runs it (see the capture `idempotency_key` below); keys are scoped to the submitting principal (the owner is one), so another principal's job under the same key is never matched or revealed, and its own submission gets a job of its own. A restricted caller with no resolved principal gets no replay dedupe. `idempotency_key` and `source_key` are at most 512 bytes each; over: `400 INVALID_REQUEST`. `POST /pipelines/enqueue` behaves the same.
- `POST /pipelines/enqueue` takes the same ambient fields, `note`, `data`, `source_key`, `hints`, `mentions`, `profile` and `llm_timeout` fields.

- The `mentions` field accepts `@namespace.slug` strings for backward compatibility. The pipeline converts them to `ctxt://entity/namespace/slug` URIs stored as `mention_uris`.
- Mentions are **not resolved here**; resolution happens in the pipeline.

#### Response

`202 Accepted`. A submission the worker runs answers its job:

```json
{ "job_id": "job_123" }
```

A submission settled without a job answers the object instead, and no
`job_id`: a raw submission (`"raw": true`, stored or updated before the
answer) and a duplicate that `duplicates.policy: drop` resolves to the
stored object.

```json
{ "object_id": "4f1c…" }
```

Poll `GET /jobs/{job_id}` only for a `job_id`.

---

## Capture

Browser capture endpoints: each turns a page, a text selection, one or
more elements of a page, or a list item into an `/analyze` submission. They take `write:objects`; the
`url` becomes the job's and the object's `source` exactly as posted. The
server does not normalize it (no fragment stripping, no tracking-parameter
removal, no case folding): the client normalizes before sending, so the
same page captured twice carries the same `source`.

| Endpoint | Scope | Required | Captures |
| --- | --- | --- | --- |
| `POST /capture/page` | `write:objects` | `url` | `content` (the page text the client extracted), or, when `content` is empty, the page the server fetches from `url` |
| `POST /capture/selection` | `write:objects` | `selection` | the selected text |
| `POST /capture/element` | `write:objects` | `elements` | one or more elements of a page, as one object: each element's text, its `selector`, and an optional `heading` |
| `POST /capture/item` | `write:objects` | `content`, `list.url` | one item of a list or grid, as its own object linked into the list object |
| `POST /capture/preview` | `write:objects` | `url` | nothing: a dry run of the fetch a page capture without `content` would make |
| `GET /capture/recent` | `read:jobs` | | the last 10 URL-sourced jobs |
| `GET /captures` | `read:objects` | `source` | nothing: the highlight captures of a page, for repaint |
| `PATCH /captures/note` | `write:objects` | `source`, `note` | nothing: the owner's set note on a page's highlights |
| `GET /lists/{id}/items` | `read:objects` | | nothing: the items of a list object, to skip items already captured |

**Commands.** Each capture route is a `ctxt` command that sends the same
body to the same route; `--format json` prints the body the route
answers:

| Endpoint | Command |
| --- | --- |
| `POST /capture/page` | `ctxt capture page <url>` (`--stdin` or `--content-file F` for the text; none: the server fetches) |
| `POST /capture/selection` | `ctxt capture selection <url>` (`--text-file F` or `--stdin`, `--anchor-file F`) |
| `POST /capture/element` | `ctxt capture element <url>` (`--elements-file F`, or repeated `--selector S --content-file F`) |
| `POST /capture/item` | `ctxt capture item --list-url U` (`--fields-file F`, `--list-query-file F`, `--source`) |
| `POST /capture/preview` | `ctxt capture preview <url>` |
| `GET /capture/recent` | `ctxt capture recent` |
| `GET /captures` | `ctxt capture highlights <url>` (`--cursor C`, `--all`) |
| `PATCH /captures/note` | `ctxt edit --page <url> --note <text>` (or `--clear-note`; `--page-file F` for the URL; `--if-version N` for `If-Match`) |
| `GET /lists/{id}/items` | `ctxt items <list-id>` (`--source S` or `--source-file F`, `--limit N`, `--cursor C`, `--all`) |

Titles, notes, selections, content, element contents, item fields, list
queries and `auth_state` are read from a file or stdin (`--note-file F`, `--note -`,
`--auth-state-file F`, `--auth-state -`), never from the command line. A
URL may come from `--url-file F` (`--list-url-file`, `--source-file` on
`item`) to keep it out of shell history. The shared flags fill these body
fields: `--stance` sets `stance`, `--idempotency-key` sets
`idempotency_key` (default: a fresh key per run), `--source-key` sets
`source_key`, `--attach-to` sets `attach_to`, `--sitting` sets
`sitting_id`, each `--feedback kind:value=accept|dismiss` adds an item to
`suggestions_feedback`, `--expires` sets `expires_at`, `--expires-scope`
sets `expiry_scope`, `--encrypt` sets `encrypt`, and `--encrypt-scope`
sets `encrypt_scope` and `encrypt`. `capture item` takes no
`--source-key` or `--attach-to`, as the route refuses both. `ctxt capture --inbox` sends
`idempotency_key` and `stance` to `POST /inbox`, and `ctxt capture` /
`ctxt analyze` send `stance` (and `ctxt capture` an `idempotency_key`) to
`POST /analyze`.

**Fields.** A page, selection, element or item body ignores any field it
does not take, `/analyze`'s own (`raw`, `force`, `known_hash`, `data`,
`metadata`, ...) included; what the route decides (whether the content is
supplied or fetched, the page an excerpt is part of, the list an item
joins) is never read from the body. `encrypt`, `encrypt_scope`,
`expires_at`, `expiry_scope` and `auth_state` are taken as sent.
`POST /capture/preview` refuses any field but `url` and `pipeline`
(`400 BAD_REQUEST`).

An `expiry_scope` redacts within the object. Selective redaction does not touch sections, decisions, tasks, the graph or
vectors; to remove those, expire the whole object (no scope).

**Scoped expiry and originals.** An object captured from a file keeps that
file, its original. When the redaction changes the content or a summary, the
original is deleted with it, **irreversibly**: `metadata.original_blob_key`
and the `blob_key` and `sha256` of its artifact node go, and the file is
removed once no other object holds it. A match only in the inbox note or the
metadata, no match at all, or a scope of only those two keeps the original. So
does content that still is the file byte for byte, such as a binary capture no
step turned into text: expire its raw content or the whole object to remove it.

`PUT /api/v1/objects/{id}/expiry` takes `ttl` or `expires_at`, and
`expiry_scope` (or `scope`). It answers `id`, `expires_at`, `expiry_scope`
and, when the object keeps an original that the scope can delete, `warning`.
The captures that take `expiry_scope` answer no warning, as their objects do
not exist yet.

**CORS.** A remote server sends no CORS headers and needs none: the
extension reaches it through a host permission the user grants at
runtime. On localhost (`Host` is `localhost`, `127.0.0.1` or `::1`) the
server answers CORS for Chrome and Firefox extension origins
(`chrome-extension://`, `moz-extension://`) and, with `--dev`, the Vite
dev server origins; other origins, including `safari-web-extension://`,
get no CORS headers.
Allowed origins can read `X-Request-ID` and `X-Search-History`
(`Access-Control-Expose-Headers`).
`Access-Control-Allow-Credentials` is never sent: authenticate with the
`Authorization` header, not cookies.

### `POST /capture/page`, `/capture/selection`, `/capture/element`

#### Request

```json
{
  "url": "https://example.com/article",
  "title": "Example Article",
  "content": "The article body text.",
  "hints": ["research", "later"],
  "mentions": ["@client.acme"],
  "note": "client kickoff",
  "profile": "founder",
  "source_key": "ext:example.com/article",
  "idempotency_key": "<client-generated uuid>",
  "attach_to": "3f0c8e2a-…",
  "sitting_id": "s-1736700000-ab12",
  "stance": "lean-agree"
}
```

`/capture/selection` sends `selection` in place of `content`, and may add
`anchor` (below); `/capture/element` sends `elements` in place of
`content` (below). Every body also takes `auth_state`,
`expires_at`, `expiry_scope`, `encrypt` and `encrypt_scope`, as `POST
/analyze` does.

#### Elements (`/capture/element`)

```json
{
  "url": "https://example.com/report",
  "title": "Q3 report",
  "elements": [
    { "selector": "#summary", "content": "## Summary\n\nRevenue up 12%.", "heading": "Q3 report" },
    { "selector": "main table:nth-of-type(2)", "content": "| a | b |\n|---|---|\n| 1 | 2 |" }
  ],
  "hints": ["finance"],
  "idempotency_key": "<client-generated uuid>"
}
```

`elements` (required, 1 to 50 items) are the parts of the page the
capture takes, in the order the client chose; the server keeps that
order. Each item:

| Field | Required | Rule |
| --- | --- | --- |
| `selector` | yes | where the content came from on the page (a CSS selector): not blank, valid UTF-8, at most 4096 bytes, no control, bidi or line/paragraph separator characters; kept without the spaces around it, and not repeated within the capture once those are removed (`#a` and ` #a ` are a repeat) |
| `content` | yes | the element's text (markdown or any text): valid UTF-8, not empty after trimming whitespace, at most 512 KiB (524288 bytes) |
| `heading` | no | a label for the part, such as the nearest heading on the page: not spaces only, at most 1024 characters, valid UTF-8, none of the characters `selector` refuses, and no zero-width or invisible characters (U+200B–U+200D, U+FEFF, U+00AD) |

The elements' contents together are at most 512 KiB (524288 bytes, the
separators not counted), so a capture of several elements holds no more
text than one element may.

The limits hold on every instance, private ones included. A body that
breaks one is refused whole, before anything is looked up or enqueued
(see Errors); the message names the element's index and the limit,
never the value (`elements[1].content is 600000 bytes, the limit is
524288`), and the error's `details` name the element and its field
(`{"index": 1, "field": "content"}`; a refusal of the list as a whole,
too many elements or too much content, has `{"field": "elements"}` and
no index). A client reads `details`, never the message.

The body is decoded strictly, as `ctxt capture element --elements-file`
decodes its file: a key the body does not take, or one written in
another case (`URL`, `Selector`), in the body or in an element, is `400
INVALID_REQUEST` naming the key in `details.field` (and the element in
`details.index`); an element that is `null` is refused the same way. A
body without `elements` is `400 MISSING_ELEMENTS` whatever else it
holds (a top-level `selector` or `content` included).

The capture is one object. Its content is the elements' contents in
order, each as sent, separated by a blank line (`"\n\n"`); a capture of
one element has exactly that element's content, so its content hash,
duplicate check and keyed repeat are what they would be for that text
alone. Selectors and headings are never put into the content.

Selectors and headings are kept, in order and without the content, as
the object's `metadata.elements` (`[{"selector": "…", "heading": "…"}]`,
`heading` only when sent) and on the job (`user_elements`, see `GET
/jobs/{id}`). A later capture that updates or repeats the object
replaces them; one without `elements` leaves them alone.

- **Encrypted capture** (`encrypt` or `encrypt_scope`): a `heading` is
  refused (`400 INVALID_REQUEST`: it would quote the page in clear).
  Selectors are accepted but not stored: the job and the object keep no
  selectors or headings. The content is captured as on any encrypted
  capture. A capture that updates or repeats an encrypted object stores
  none either.
- **Encrypted target**: a capture without `encrypt` whose `source_key`
  names an encrypted object the caller sees, or whose `attach_to` does,
  takes the same rules: a `heading` is refused (`400 INVALID_REQUEST`,
  `the capture goes to an encrypted object`), selectors are accepted
  and kept neither on the job nor on the object. A selection's `anchor`
  sent so is left off the job and the object.
- **Logged-in page** (`auth_state` set and not `unknown`): a `heading`
  is refused (`400 INVALID_REQUEST`: it would quote a logged-in page).
  Selectors are stored.
- **Sharing**: a viewer of a shared object sees `metadata.elements` only
  when the share shows the object's content. When it does not, they are
  removed from the object's metadata, and each selector and heading of 6
  characters or more is replaced by `[content]` wherever else it occurs
  within that object's part of the response, except where it also
  appears in a field the viewer sees on the same object. Another object
  of the same response is served as stored, even when its own text holds
  the same words (`article`, `Introduction`). A response that is not
  JSON (text, Markdown) has no object parts: there they are replaced
  anywhere in it.
- **Expiry and delete**: a scoped expiry redaction removes
  `metadata.elements`; deleting the object, or an erasure tombstone,
  clears `user_elements` from the job.
- **Display**: selectors and headings come from the page. A client shows
  them as text only, never as HTML; the server stores them as given
  (after the checks above) and does not escape them.

The server does not redact selectors or headings; a client redacts
them as it does the note.

Supplied content (a page with `content`, a selection, an element) is
always submitted as `type: "text"` under the `url` as source, whatever it
looks like: a selection, element or page text that is itself a URL is
stored as that text, never fetched, and its `source` stays the posted
`url`. The server never fetches anything on a capture that supplies
content, and never refetches or overwrites what was sent.

- With `pipeline` empty, supplied content routes by its shape alone to a
  text pipeline (`text.short`, `text.long`); the `url` is not consulted.
  No endpoint hardcodes a default.
- A named `pipeline` that fetches the source (a `url.*` pipeline, or any
  pipeline with a fetch step) is refused with `422
  PIPELINE_CONTENT_CONFLICT` and nothing is enqueued. Omit `pipeline`, or
  name one that does not fetch.
- A page without `content` is sent as `type: "url"`: the server fetches
  it on the `url.*` pipeline the URL routes to (`url.generic`,
  `url.github.repo`, ...), or on the named one. The fetch refuses
  private-network destinations (loopback, RFC 1918, link-local including
  cloud metadata, CGNAT, ULA, multicast, and their IPv4-mapped IPv6
  forms) on every redirect hop, unless `fetch.allow_private`,
  `fetch.allowed_hosts` or `fetch.allowed_cidrs` allow them.

Any other named `pipeline` is used as named; an unknown name is `422
PIPELINE_NOT_FOUND`.

GitHub and other repository clips: the repository pipelines
(`url.github.repo`, `url.repo`) fetch the repository themselves, so a
client that wants one sends `POST /capture/page` with no `content`; the
`url` then routes to `url.github.repo` (or to the named repository
pipeline) and the server fetches. A clip that sends extracted content
(page text, a selection, an element) always routes to a text pipeline
(`text.short`, `text.long`) and is stored as that text, with none of the
repository's structure, README or metadata. Naming a repository pipeline
alongside content is `422 PIPELINE_CONTENT_CONFLICT`.

The seven optional submission fields mean what they mean on `POST /analyze`:

- `hints`: tags added to the object (`Tag{source: user}`); the job carries them as `user_hints`. A hint the tag rule refuses: `400 INVALID_REQUEST`.
- `mentions`: entities the capture names, each `@namespace.slug` or `ctxt://entity/<namespace>/<slug>`, taken as `POST /inbox` takes them: an empty or unparseable one is dropped; there is no count limit. The job carries them as sent (`user_mentions`); the stored object holds them as `ctxt://entity/…` URIs (`mentions`), each with a `mentions` edge to the entity, and an entity not recorded yet gets a placeholder (thin) row. A capture that updates a stored object under its `source_key` adds them. A restricted principal may send them, as on the inbox; the answer is the same whether or not the entity exists or is mentioned by objects the caller cannot see.
- `note`: stored as the object's `inbox_note` (at most 2 MiB; over it: `400 INVALID_REQUEST`).
- `profile`: the focus-profile slug the object is partitioned to. Empty = no profile.
- `source_key`: external dedup key, at most 512 bytes (over it: `400 INVALID_REQUEST`); one of the reserved list-key form (`…#list`, see [The list object](#the-list-object)) is `400 INVALID_REQUEST`. A capture whose key matches a stored object updates it instead of creating another (see `source_key` under `POST /analyze`). A key erased with a tombstone is `410 source_erased` on every endpoint that takes one, and nothing is stored.
- `stance`: the owner's stance, one of `agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree`; absent or `null` is none. Another value: `400 INVALID_REQUEST`, naming the allowed set. The same passage captured again under its `source_key` with a new stance updates the stored object's stance and appends to its history; no duplicate is created. A capture without a stance leaves a stored one alone. From a restricted principal: `403 OWNER_ONLY_FIELD`, nothing stored.
- `anchor` (`/capture/selection` only): the selection's text-quote anchor, `{ "exact": "…", "prefix": "…", "suffix": "…" }`, kept so a client can find and repaint the highlight when the page is visited again (`GET /captures`). `exact` is the quoted text and is required (not blank); `prefix` and `suffix` are the text just before and after it and may be empty. Limits: `exact` at most 16 KiB; `prefix` and `suffix` at most 64 characters (Unicode code points) each, enough for a client keeping 32 per side and too little to carry page text the user did not select; all valid UTF-8 without NUL. An anchor that breaks a limit, an empty `{}`, or an anchor on a capture with `encrypt` or `encrypt_scope` (the anchor is stored in clear and quotes the content) is `400 INVALID_REQUEST` naming the anchor; nothing is enqueued. The anchor is stored as the object's `metadata.anchor` and replaced by a later capture that updates or repeats the object. An anchor is never stored on an encrypted object: it is refused on an encrypted capture (above), and dropped, the rest of the capture applied, when a capture updates or repeats an object that is encrypted; such an object is never returned as a highlight. The server does not redact the anchor. Clients are expected to redact it as they do the note; the browser extension does not send anchors until it does. A viewer of a shared object sees it only when the share shows the object's content; when the share does not, the anchor's text is not served in any other field of the response either (each part of 6 characters or more is replaced by `[content]`, except where it also appears in a field the viewer sees on the same object), whatever else the share shows. A scoped expiry redaction removes it, and deleting the object clears it from the job.
- `idempotency_key`: one client-generated key per logical capture (a UUID minted once, reused on retry), at most 512 bytes (over it: `400 INVALID_REQUEST`). Keys are scoped to the submitting principal, owner and restricted alike: a replay carrying a key the same principal already submitted answers `202` with that job's `job_id` and enqueues nothing, and two concurrent replays resolve to one job. A capture never runs twice to completion, but a replay of a failed job re-runs it: the job goes back to `pending` under the same key and the answer is the same `job_id` (keys are unique per principal, so the re-run is that job, not a new one; poll it as before). The replay re-runs the job as first submitted, whatever the replayed body holds, with fresh worker retries. The move from `failed` is atomic, so concurrent replays of one failed job enqueue exactly one run. A re-run that fails again may be replayed again; a `pending`, `running` or `completed` job is never re-run, and the replay answers it as it is. Another principal's use of the same key is never matched or revealed; its capture gets a job of its own. A restricted caller with no resolved principal gets no replay dedupe: each post enqueues.
- The failed-job replay applies to every endpoint that takes an `idempotency_key`: `POST /analyze`, `POST /pipelines/enqueue`, every capture endpoint, `POST /capture/item` and the inbox (a keyed note is a `completed` job, so its replay never re-runs), Go client (`internal/dpkmsclient`) calls included. Each re-run is a full pipeline run. Replays are not capped; each re-run is counted on the job (`replay_count`, see `GET /jobs/{id}`).

A capture that sends content (page text, a selection, an element) and a
`source_key` that an object the caller sees already holds, in the
capture's `profile`, with the same content (the same content hash), is a
repeat: it costs no pipeline run and enqueues nothing, whatever
`duplicates.policy` says. Its `note`, `data`, `hints`, `mentions`,
`sitting_id`, `stance` and link (below) are written onto that object at
once (a new stance appended to its history), the object is reinforced, an `attach_to` the caller cannot see is still
`404` and one naming a list still `400` (nothing written), and the answer is the object's ID (see Response). An `anchor` is
written the same way. Changed content
under the key, `encrypt`, or a key held by an object the caller cannot
see is enqueued as usual. A page capture the server fetches (no
`content`) is never a repeat: the server cannot tell the page is
unchanged without fetching it, so each such capture costs one pipeline
run.

Otherwise, a note, a stance, an anchor or a source key makes the capture an update of what is
stored, so `duplicates.policy: drop` does not drop it. `attach_to`, `sitting_id` and
a selection's or element's `url` do not: under `drop`, a capture whose
content and `url` match an object the caller sees costs no pipeline run
and enqueues nothing. Its link (below) and `sitting_id` are written onto
that object at once, an `attach_to` the caller cannot see is still `404`
and one naming a list still `400` (nothing written), and the answer is the object's ID (see Response). Under `warn` (the
default) and `keep` the duplicate is enqueued, its pipeline runs, and
the worker settles it on the stored object with the same link and
sitting.

`attach_to` and `sitting_id` are identifiers, at most 512 bytes each
(over it: `400 INVALID_REQUEST`, nothing enqueued).

#### Page objects and `attach_to`

Every capture from a page is linked to an object with a `part-of` edge
(and its inverse `has-part`, see `POST /edges`), written when the job
completes:

- `attach_to` (an object ID): the capture becomes part of that object.
  A selection or element is stored as its own object, linked `part-of`
  it; no page object is looked up or created. The caller must see the
  object, as for any link (`POST /edges`); one it cannot see, or none,
  is `404 NOT_FOUND` and nothing is enqueued. An `attach_to` naming a
  list object is refused for every caller, the owner included: `400
  INVALID_REQUEST`, nothing stored or enqueued (a list gains members only
  through `POST /capture/item`). A page capture with
  `attach_to` is linked the same way; when its `source_key` names the
  attached object itself, that object is updated and nothing is linked.
- Without `attach_to`, a selection or element with a `url` is linked to
  the page object of that URL: the object stored under the `url` as
  source key, in the capture's `profile`. A page object under the URL
  that the caller cannot see is neither linked nor shadowed by a stub.
  A `url` of the reserved list-key form (see [The list
  object](#the-list-object)) is refused `400 INVALID_REQUEST` for every
  caller, nothing stored or enqueued: the stub would take a list's key. A
  `url` longer than 512 bytes (the source key limit) names no page
  object: the capture is stored, with no stub and no link.
- An item (`POST /capture/item`) is linked into its list object with a
  `contains` edge instead, never `part-of` a page object (see below).
  It is the only capture that adds an object to a list.
- A page capture is linked to nothing without `attach_to`. It is keyed
  only on the `source_key` it sends: with none it is an object of its
  own, not an update of the page object of its `url`. A client that
  wants its page captures to update the page object (and fill its stub)
  sends the URL it gave its selections and elements as `source_key`.

##### Stub page objects

When a selection or element names a `url` that has no page object, a
stub page object is created when the capture is accepted, before its job
runs: `type: "url"`, `source` and `source_key` the `url`, the `title` as
its summary, no body, `metadata.page_stub: true`. Later captures from the
URL link to the same stub.

A later page capture whose `source_key` is the stub's URL fills it in
place: same object ID, creation time and links, the page's content and
what the pipeline derives from it, `page_stub` gone, the capture's
`note`, `hints` and `sitting_id` applied. This holds for a capture that
sends `content` and for one the server fetches (no `content`): the
fetched page becomes the body. When another object already holds the
filled body's content hash, the filled stub stores no content hash, so
the two are not merged.

A stub is an object like any other: it is listed, shared and searched as
one, and it stays when the job of the capture that created it fails or
when the captures linked to it are deleted. Delete it as any object
(`DELETE /objects/{id}`).

The link is written only while the submitting principal still sees the
object it links to: access lost between the request and the job leaves
the capture unlinked.

`sitting_id` is an opaque client string naming one visit of a page (the
captures a user takes before leaving it). It is stored as the object's
`metadata.sitting_id`, replaced by a later capture that updates the same
object or repeats its content, and filters search: `GET /search?q=metadata.sitting_id==s-1736700000-ab12`.
Anyone the object is shared with sees it, so they can tell which captures
came from one visit.

`suggestions_feedback` (optional) carries the accept and dismiss
decisions on suggested tags and mentions made while drafting the capture
(see [Feedback](#feedback) under Suggest). It is checked before anything
is enqueued: an invalid array is `400 INVALID_REQUEST`, and any feedback
from a caller other than the owner is `403 NOT_SHARED`; either way no
job is created and nothing is recorded. The decisions are recorded once
the capture is accepted, and not again when a replay resolves to the
first job. If recording fails, the capture still answers `202`; the
decisions are dropped and the server logs only the kind of failure.

#### Response

`202 Accepted`, `{ "job_id": "…" }`. A repeat of a keyed capture, or a
duplicate that `duplicates.policy: drop` resolves, enqueues no job: it
answers the stored object's ID in `job_id`.

Errors:

| Status | Code | Meaning |
| --- | --- | --- |
| `400` | `BAD_REQUEST` | body not JSON |
| `400` | `MISSING_URL`, `MISSING_SELECTION`, `MISSING_CONTENT` | the endpoint's required field is empty |
| `400` | `MISSING_ELEMENTS` | `/capture/element`: `elements` absent, `null` or empty (a body with a top-level `selector` or `content` instead); `details.field` is `elements` |
| `400` | `MISSING_SELECTOR` | `/capture/element`: an element's `selector` blank or absent; the message names the index; `details.index` is the element, `details.field` `selector` |
| `400` | `MISSING_CONTENT` | `/capture/element`: an element's `content` empty or whitespace only; the message names the index; `details.index` is the element, `details.field` `content` |
| `400` | `INVALID_REQUEST` | `/capture/element`: more than 50 elements; an element's `selector`, `content` or `heading` over its limit, not valid UTF-8 or holding a refused character; a `selector` repeated; a `heading` of spaces only, on an encrypted capture, on one going to an encrypted object, or on one with `auth_state` set and not `unknown`; the message names the index and the limit, never the value; `details.index` is the element, `details.field` its field (`selector`, `content`, `heading`); `details.field` is `elements` and no index for too many elements; nothing enqueued |
| `400` | `INVALID_REQUEST` | `/capture/element`: a key the body does not take, or in another case, in the body or an element (`details.field` the key, `details.index` the element); an element that is `null` (`details.field` `elements`, `details.index` the element); a value of the wrong type (`{"selector": 5}`: the message is `elements[0] field "selector" must be a string, not a number`; `details.field` the key, `details.index` the element, no index for a body key); nothing enqueued |
| `400` | `INVALID_REQUEST` | a submission field refused (a hint, a note, a key, `attach_to` or `sitting_id` over its limit, `suggestions_feedback`) |
| `400` | `INVALID_REQUEST` | `stance` outside `agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree`; the message names the allowed set; nothing enqueued |
| `400` | `INVALID_REQUEST` | `anchor` without `exact`, over a limit, not text, or on an encrypted capture; nothing enqueued |
| `400` | `INVALID_REQUEST` | `/capture/element`: the elements' contents together over 512 KiB (524288 bytes, separators not counted), on every instance; the message is `elements total N bytes, the limit is 524288`; `details.field` is `elements`, no index; nothing enqueued |
| `403` | `OWNER_ONLY_FIELD` | `stance` from a restricted principal; `details.field` is `stance`; nothing enqueued |
| `403` | `NOT_SHARED` | `suggestions_feedback` from a caller other than the owner; nothing enqueued |
| `400` | `INVALID_REQUEST` | `attach_to` names a list object, from any caller; nothing stored or enqueued |
| `404` | `NOT_FOUND` | `attach_to` names an object the caller cannot see; nothing enqueued |
| `422` | `PIPELINE_NOT_FOUND` | no pipeline by the `pipeline` name |
| `422` | `PIPELINE_CONTENT_CONFLICT` | content supplied with a `pipeline` that fetches the source; nothing enqueued |
| `409` | `CONFLICT` | the pipeline is archived |
| `413` | `PAYLOAD_TOO_LARGE` | `POST /capture/page` or `POST /capture/selection` body over the analyze body cap (protected or public instance only, as `POST /analyze`); nothing enqueued |
| `413` | `PAYLOAD_TOO_LARGE` | `POST /capture/element` body over 26689536 bytes (50 elements at their per-element limits, plus 64 KiB), on every instance, or over the analyze body cap where that is lower; the message is `request body over the element capture limit`; nothing enqueued |
| `500` | `ANALYZE_FAILED` | anything else; retryable |

A `500` body carries the code and the generic message `internal error
(request id <id>)`, never the underlying error; the error's text is
logged at debug level only.

### `POST /capture/item`

One item of a list or grid (a search result, a card, a paper in a
listing), captured as its own object and linked into one list object
per list. The browser extension sends one per picked item.

#### Request

```json
{
  "content": "Otters use tools to open shellfish. A. Lutra, 2026.",
  "source": "https://papers.example.com/p/1",
  "fields": {
    "title": "Tool use in sea otters",
    "link": "https://papers.example.com/p/1",
    "authors": "A. Lutra",
    "date": "2026-03-01",
    "summary": "Sea otters crack shellfish on rocks."
  },
  "list": {
    "url": "https://papers.example.com/search?q=otters",
    "query": "otters",
    "pages": ["https://papers.example.com/search?q=otters", "https://papers.example.com/search?q=otters&page=2"]
  },
  "hints": ["otters"],
  "profile": "research",
  "idempotency_key": "<client-generated uuid>",
  "sitting_id": "s-1736700000-ab12",
  "stance": "lean-agree"
}
```

- `content` (required): the item's text as the client extracted it. It
  is submitted as `type: "text"`, never fetched, routed as supplied
  content is on the other capture endpoints (a fetching `pipeline` is
  `422 PIPELINE_CONTENT_CONFLICT`).
- `source`: the item's own source, its link normalized by the client.
  It is the item's `source_key` (at most 512 bytes). Without one the
  server keys the item on the list and its content: `list.url` +
  `#item:` + the first 16 hex digits of SHA-256 of `content`, so the
  same item collected again without a link is still the same item.
- `fields`: what the client mapped out of the item, each a string,
  each optional: `title`, `link`, `authors`, `date`, `summary`. They are
  stored as the object's `metadata.data.item`; `title` is also the
  object's title and `link` its `source` (the item's `source` is
  `list.url` when it has no link). An item sent with `encrypt` or
  `encrypt_scope` keeps no fields: metadata is not sealed, so they are
  dropped rather than stored in clear, and the item's `source` is
  `list.url`.
- `list` (required): the list the item was taken from. `url` (required)
  is the list page's URL as the client normalized it; `query` the query
  the page showed, when it is a search; `pages` the list pages the items
  were collected over (at most 100 entries, each at most 512 bytes).
- `hints`, `mentions`, `note`, `profile`, `idempotency_key`, `sitting_id`, `stance`,
  `suggestions_feedback`, `pipeline` and `auth_state` mean what they mean
  on the other capture endpoints (above). `stance` from a restricted
  principal is `403 OWNER_ONLY_FIELD`, and nothing is stored, not even
  the list object.
- `expires_at`, `expiry_scope`, `encrypt` and `encrypt_scope` apply to
  the item's own object only, as on the other capture endpoints: they
  seal or expire its content (body, summaries, note), and with `encrypt`
  or `encrypt_scope` its fields are not stored (above). The item's
  `source_key` is stored in clear, as every capture's source key is.
  For an item sent without `source` that key is derived from the
  plaintext content (`list.url` + `#item:` + the first 16 hex digits of
  its unsalted SHA-256, above), so anyone who can read the row can
  confirm a guess at short or predictable content. Send `source` to key
  an encrypted item on its link instead. They do not reach the list
  object (below).
- `source_key` and `attach_to` are refused (`400 INVALID_REQUEST`): an
  item's key is its `source`, and it is linked to its list.

The server does not normalize `source`, `fields.link` or `list.url`.

#### The list object

One list object exists per (`list.url`, `list.query`) in the capture's
`profile`, for the owner and for each restricted principal apart:
`type: "list"`, `source` the list URL, `source_key` the list URL +
`#list` (+ `:` and the first 16 hex digits of SHA-256 of the query,
when there is one; + `@` and the principal's id, query-escaped, for a
restricted principal), `metadata.list` holding `{url, query, pages}`, the query as
its summary, no body. The first item creates it
when the capture is accepted, before the item's job runs; later items
reuse it and add the pages it does not record yet (at most 100). Each
item is linked into it with a `contains` edge from the list to the item
(and its inverse `contained-in`, see `POST /edges`), written when the
item's job completes, or at once for an item already stored. An item is
not linked `part-of` a page object.

A restricted principal's list is its own: it never adds items or pages
to the owner's list or another principal's, even one it sees through a
share, and its answer is the same whether or not someone else captured
the same list. Every path into a list is closed to it:

- `POST /capture/item`: the list key carries the caller's principal, so
  its items and pages land in a list of its own, never in one it sees.
- `POST /edges`: `contains` and `contained-in` are refused (`400
  INVALID_REQUEST`) for every caller, the owner included.
- `attach_to` on `POST /capture/page`, `/capture/selection` and
  `/capture/element`: a list object is refused (`400 INVALID_REQUEST`)
  for every caller, the owner included, with nothing stored or enqueued;
  a repeat or dropped duplicate is refused the same way. The worker
  writes `contains` only for an item capture's job, so no other job
  adds its result to a list.
- The list key itself: its form is reserved to item captures. A key
  that ends in `#list`, optionally followed by `:` and 16 lowercase hex
  digits, optionally followed by `@` and a part holding no `#` or `@`
  (the form above, with or without the query and principal parts), is
  refused `400 INVALID_REQUEST` for every caller, the owner included,
  with nothing stored or enqueued, when it is sent as a `source_key`
  (`POST /analyze`, `/pipelines/enqueue`, `/capture/page`,
  `/capture/selection`, `/capture/element`), as an item's `source`, or
  as the `url` of a selection or element without `attach_to` (the key
  its stub page object would take: a `url` equal to a list key is
  refused, never linked). Only `POST /capture/item` writes such a key,
  for its list object, so no other object can take the key of a list,
  the owner's or anyone's, before its first item. An object under a list
  key that is not a list (one stored past these checks) is never taken
  for the list: the item is captured and linked to nothing, the object
  gains no edge or page, and the answer has no `list_id`.

A restricted caller with no
principal (it has no list of its own) is refused `403
PRINCIPAL_REQUIRED`, and nothing is stored. The list object is looked up as the caller sees the
store; a restricted principal whose shares do not show list objects
cannot read the list it created, so a later item of that list is
captured and linked to nothing, and the answer has no `list_id`.

The list object is not covered by its items' `expires_at`,
`expiry_scope`, `encrypt` or `encrypt_scope`: its URL, query and pages
are stored in clear and do not expire. Erasing or expiring an item
removes the item, not the list: when its last item is gone the list
stays, `GET /lists/{id}/items` answers `[]`, and `DELETE /objects/{id}`
on the list removes it.

#### Collecting a list again

An item that an object the caller sees already holds under the same
`source` (in the capture's `profile`) is not stored again, whatever its
`content` now says: the answer is `200` with that object's ID, no job is
enqueued, and the object is linked into the list (so an item collected
from a second list belongs to both). Nothing else in the new body
reaches the stored item: its `content`, `fields`, `hints`, `note`,
`stance`, `expires_at`/`expiry_scope` and `encrypt`/`encrypt_scope` are
not applied, and the stored object is not reinforced. This differs from
a keyed submission on the other capture endpoints, which updates the
stored object; to change an item, `PATCH /objects/{id}` (stance
included, see [Stance and version](#stance-and-version)). The body is
still checked first, so a refusal (a `stance` from a restricted
principal, a hint the tag rule refuses) answers as for a new item. The list's `pages` are still recorded.
Feedback in `suggestions_feedback` is not recorded for such an item.
An item under a source held by an object the caller cannot see is
enqueued as any capture is.

A replay of an `idempotency_key` resolves to the first job while that
job has not stored the item (a failed job is re-run, as on the other
capture endpoints); after, the item is already stored and the
answer is the `200` above.

#### Response

A new item: `202 Accepted`.

```json
{ "job_id": "…", "list_id": "…" }
```

An item already stored: `200 OK`.

```json
{ "object_id": "…", "list_id": "…" }
```

`list_id` is the caller's list object (`GET /lists/{id}/items`); absent
only when a restricted principal's own list is hidden from it (above).

Errors are those of the other capture endpoints (above), plus:

| Status | Code | Meaning |
| --- | --- | --- |
| `400` | `BAD_REQUEST` | body not JSON, or a field of the wrong type (`fields.authors` as an array) |
| `400` | `MISSING_CONTENT` | `content` empty |
| `400` | `MISSING_LIST` | `list` or `list.url` missing |
| `403` | `PRINCIPAL_REQUIRED` | a restricted caller with no principal; nothing stored, not even the list object |
| `400` | `INVALID_REQUEST` | `source_key` or `attach_to` sent; `source` over 512 bytes or of the reserved list-key form; `list.url` too long to key (the list key is at most 512 bytes); more than 100 `list.pages`, or one over 512 bytes; nothing stored |
| `413` | `PAYLOAD_TOO_LARGE` | `POST /capture/item` body over the analyze body cap (protected or public instance only, as `POST /analyze`); nothing stored |

### `POST /capture/preview`

A dry run of a server-fetched capture: what a `POST /capture/page`
without `content` would make the server fetch and keep, before anything
is submitted. Owner-only. No job, no object, no model call, no
embedding: the store is unchanged.

#### Request

```json
{ "url": "https://github.com/acme/widget", "pipeline": "url.github.repo" }
```

`url` only. The body takes `url` and an optional `pipeline`, nothing else:
any other field (`content`, `selection`, ...) is `400 BAD_REQUEST`, so no
page content reaches the server before a capture.

The URL routes exactly as a page capture without `content` does
(`url.generic`, `url.github.repo`, `url.repo`, ...); a named `pipeline` is
used as named. The server then runs that pipeline's leading steps while
each one is on the preview's allow list, and stops at the first that is
not. The fetch steps on the list are:

| Fetch step | Reaches | Size cap |
|---|---|---|
| `url_fetcher` | the URL, through the fetch guard | `fetch.max_response_bytes` |
| `feed_fetcher` | the URL, through the fetch guard | `fetch.max_response_bytes` |
| `github_repo_fetcher` | the configured GitHub API host (`github.api_url`), for the repository the URL names | `fetch.max_response_bytes`, per API answer |

After the fetch, only these in-process parsing steps run: `content_type_router`,
`html_cleaner`, `typedetect`, `text_cleaner`, `github_repo_mapper` and
`feed_parser`. Every other step ends the preview: model steps, provider
extractors (`pdf_extractor`, ...), steps that enqueue (`item_enqueuer`, ...)
and installed steps. A pipeline with no fetch step before its first
step off the list is `422 PIPELINE_NOT_PREVIEWABLE`. That includes the
browser pipelines (`url.authenticated` and `url.interactive`, whose
`ibr_fetcher` hands the URL to the browser) and `text.*`.

`url_fetcher` and `feed_fetcher` apply the same `fetch.*` policy as a
capture: private-network addresses (loopback, RFC 1918, link-local
including cloud metadata, ...), non-http schemes and redirects to either
are refused. A body over `fetch.max_response_bytes` (default 10 MiB) is
refused as soon as its declared length or the streamed bytes pass the
cap.

The user has not submitted anything yet, so a preview's server logs and
error messages name only the host it fetched, never the URL's path,
query or fragment.

#### Response

`200 OK`:

```json
{
  "pipeline": "url.github.repo",
  "strategy": "github_repo_fetcher",
  "fetched": {
    "source": "https://github.com/acme/widget",
    "type": "repo",
    "subtype": "github",
    "content_type": "text/markdown",
    "steps": ["github_repo_fetcher", "github_repo_mapper"],
    "metadata": { "owner": "acme", "name": "widget", "stars": 42, "language": "Go" }
  },
  "word_estimate": 14
}
```

- `pipeline`: the pipeline the capture would run.
- `strategy`: the step that fetches the source: `url_fetcher`,
  `feed_fetcher` or `github_repo_fetcher`.
- `fetched`: what would be kept. `source` is the object's source after
  extraction (the URL as posted, or the canonical URL a step settled on);
  `title`, `type`, `subtype` and `content_type` appear when a step set
  them; `steps` are the steps the dry run ran; `metadata` is what they
  produced (pipeline-specific: repository fields for a repository, the
  final URL and page title for a web page).
- `word_estimate`: words in the extracted content; `0` when it is binary.

The shape is locked by the eva contract `contracts/capture-preview.eva.yaml`.

Errors: `400 BAD_REQUEST` (body not JSON, or a field other than `url` and
`pipeline`), `400 MISSING_URL`, `400 INVALID_URL` (not an absolute http or
https URL), `422 PIPELINE_NOT_FOUND` (no pipeline by the `pipeline`
name), `409 CONFLICT` (the pipeline is archived), `422
PIPELINE_NOT_PREVIEWABLE` (no allow-listed fetch step before the first
step a preview does not run, e.g. a browser or `text.*` pipeline), `422 FETCH_BLOCKED` (the fetch policy refused the
destination), `422 FETCH_TOO_LARGE` (the fetched body exceeds
`fetch.max_response_bytes`), `502 FETCH_FAILED` (the source answered with an error or
could not be reached or extracted; the message is fixed and names neither the source nor
the failure), `500 PREVIEW_FAILED` (anything else).

### `GET /capture/recent`

The last 10 jobs whose `source` starts with `http`, newest first: URL
captures from any surface, not only the browser extension, and every
browser capture (a page with or without `content`, a selection, an
element). A job with no
source (plain text) or a `file://` source is not listed. An element
capture's job carries `user_elements`, its selectors and headings in
order (absent on other jobs, and on an encrypted element capture).

Owner-only: a restricted principal is answered `403 NOT_SHARED`. Any
other failure is `500 LIST_FAILED` with the generic message `internal
error (request id <id>)`.

```json
{ "items": [ { "id": "…", "type": "ingest:url", "source": "https://example.com/article", "status": "pending" } ], "total": 1 }
```

`total` is the number of items returned, not of matching jobs.

### `GET /captures`

The highlight captures of one page, for a client that repaints them on
revisit: the selections captured from the page with an `anchor`, as the
caller sees them. Scope `read:objects`.

```
GET /api/v1/captures?source=https%3A%2F%2Fexample.com%2Farticle&kind=selection&history=false
```

| Parameter | Required | Meaning |
| --- | --- | --- |
| `source` | yes | the page's canonical URL (at most 8 KiB), matched against the objects' `source` and `source_key` (see Which objects). The server does not normalize it: send the canonical URL the client keys its captures by |
| `kind` | no | `selection`, the only kind answered |
| `history` | no | `true`, `false`, `1` or `0`, as on `GET /search`. The lookup never records search history, whatever the value |
| `cursor` | no | the `next_cursor` of the previous page, with the same `source`. A cursor not handed out for that `source` (edited, made up, or from another page) is `400 INVALID_PARAM` naming `cursor` |

The command is `ctxt capture highlights <url>` (or `--url-file F`); it
always sends `kind=selection`. `--cursor C` asks for the page after `C`,
and `--all` reads every page and prints their rows as one body, with
`next_cursor` `null`.

The owner gets each row as below, with `highlight_color` (`yellow`,
`cyan`, `pink`, or `null` when none; see [Highlight note and
colour](#highlight-note-and-colour)). A restricted or shared viewer gets
`object_id`, `anchor` and `created_at` only: no `note`, `stance`,
`stance_history` or `highlight_color` key.

The owner's body also carries `set_note`, the page's set note (`""` when
none; see [`PATCH /captures/note`](#patch-capturesnote)), and
`set_note_version`, its version (`0` when the page never had one; the
`If-Match` of a conditional write), on every page of the lookup. When
the set note cannot be read (a sealed note that does not open, or the
key unavailable), `set_note` is `""` and `set_note_unavailable` says
why; the highlights are answered all the same. Any other caller's body
has none of the three keys.

The answer always carries `X-Search-History: off`: a client that turns
URL lookups off when a lookup response lacks the header (as after a
history probe on `GET /search`) can rely on it here.

```json
{
  "data": [
    {
      "object_id": "3f0c8e2a-…",
      "anchor": { "exact": "the retry budget resets", "prefix": "shared by all requests. ", "suffix": " whenever a request" },
      "note": "contradicts the design doc",
      "created_at": "2026-11-03T09:01:00Z",
      "stance": "lean-agree",
      "stance_history": [
        { "previous": null, "next": "lean-agree", "changed_at": "2026-11-03T10:00:00Z", "principal": "owner" }
      ],
      "highlight_color": "cyan"
    }
  ],
  "total": 1,
  "next_cursor": null,
  "set_note": "why these three matter",
  "set_note_version": 1
}
```

- **Which objects.** Objects of the page whose metadata carries an
  anchor, active only, oldest first. An object is of the page when its
  `source` is `source`, its `source_key` is `source`, or its
  `source_key` starts with `source` followed by `#sel:` (a selection's
  key, `<canonical>#sel:<hash>`). A selection keeps the tab URL as it
  was in `source`, tracking keys and fragment included, so it is found
  by its key. The match is exact text, not a pattern. A page capture,
  an element, or a selection sent without `anchor` is not a highlight
  and is not listed. An element capture's parts are in its object's
  `metadata.elements`, not in this listing.
- **Order and pages.** Oldest first (`created_at`, then `object_id`), at
  most 500 a page; `total` counts `data`. `next_cursor` is an opaque string while more follow, `null` on the
  last page; pass it back as `cursor` with the same `source`. A cursor is
  a position only: every page re-applies the lookup and the caller's
  view.
- **Cursors are positions, not grants.** A cursor names where the last
  page stopped and nothing else: it carries a checksum that refuses an
  edited cursor or one moved to another `source`, not a secret, so a
  well-formed cursor can be made by anyone. That is harmless because
  every page re-applies the same lookup rules (canonical `source`, no
  search history) and the caller's own view: a cursor made up, or handed
  out to another caller, positioned at a row the caller cannot see,
  returns no more than a fresh lookup by this caller would from there.
  Nothing is stored for a cursor.
- **Visibility.** Rows come from the caller's view of the store: a
  restricted principal gets only the highlights it may read, rendered
  under its grants. One whose grant hides the object's content gets no
  anchor, so the highlight is left out.
- **Stance is the owner's.** The owner's rows always carry `stance`
  (`null` when none) and `stance_history` (`[]` when none), oldest
  first, as on `GET /objects/{id}`. A restricted or shared viewer's rows
  carry neither key, on any object.
- **Note is the owner's.** The owner's rows always carry `note`, the
  object's `inbox_note` (`""` when none). A restricted or shared
  viewer's rows carry no `note` key, on any object: notes are
  owner-only.

Errors:

| Status | Code | Meaning |
| --- | --- | --- |
| `400` | `INVALID_PARAM` | `source` missing, empty or over 8 KiB; `kind` other than `selection`; `history` not a boolean. `details.param` names it |
| `500` | `LIST_FAILED` | anything else; the message is `internal error (request id <id>)` |


### `PATCH /captures/note`

The set note of one page: the owner's one note on all the highlights
captured from it, apart from each highlight's own note. Scope
`write:objects`.

```json
{"source": "https://example.com/article", "note": "why these three matter"}
```

| Field | Required | Meaning |
| --- | --- | --- |
| `source` | yes | the page's canonical URL, as `GET /captures` takes it: an http or https address (at most 8 KiB) |
| `note` | yes | the set note, a string (at most 2 MiB); `""` clears it |

The answer is the set note as stored: `{"source": "…", "note": "…",
"version": 1}`, `note` `""` once cleared, with the version as the
`ETag`. `GET /captures` carries it to the owner as `set_note` and
`set_note_version`. A page has one set note; a new one replaces it.
Each write, a clear included, is the next version. With `If-Match`
(the version, quoted as the `ETag` carries it or bare) the write
applies only while the set note is still at that version: otherwise
`412 PRECONDITION_FAILED` with the current version in `details.version`
and the `ETag`, and nothing is written.

The set note is the owner's, like a highlight's note: a restricted
principal, or a request no viewer was attached to, is refused with
`403 OWNER_ONLY_FIELD`, `details.field` `note`, before anything is read
or written, and never reads it. A page with any encrypted capture, in
any status (an encrypted highlight, an encrypted selection, which keeps
no anchor, or any other encrypted capture of the page, in the inbox,
raw or discarded included) gets a sealed set note: it is sealed under the key provider and stored under
a keyed hash of the URL, never the URL, and a plain set note the page
held before is dropped in the same write. Without the key the write
fails (`503 KEY_UNAVAILABLE`, naming no content) and nothing is stored.
A sealed set note that cannot be opened is never shown: `GET /captures`
answers `set_note_unavailable` instead. While the page's URL or any
capture of the page is under an active hold, a set or a clear is
refused with `409 hold_in_force` and nothing is written (see "Held
with the page" below).

How a set note lives:

- **Sealed before an encrypted capture is stored.** A plain set note
  on the page an encrypted capture lands on is sealed, and its plain
  row dropped, before the capture is stored, on every path that stores
  one: a local capture (`POST /analyze`, raw or through the worker, and
  `POST /inbox`), a federation push (`POST /federation/push`), a
  federation pull, a local federation push. Without the key the capture
  fails closed and nothing of it is stored: the request is answered
  `503 KEY_UNAVAILABLE`, naming no page, and succeeds once the key is
  back. Every encrypted capture takes its page's lock (on SQLite, the
  database's write lock) and reads the page's plain set note; only when
  one is stored does it fetch the key and seal it. Nothing under a
  page's lock calls the key provider: the key material a set note step
  needs is fetched before the lock is taken, so a slow key service
  never holds the write lock, and a failure is met once. The
  set note is sealed again once the captures are stored, for a plain
  one a concurrent writer stored in between. A raw capture (`POST
  /analyze` with `raw`) or an inbox capture (`POST /inbox`) whose second
  seal fails is stored with everything that follows its store, and
  answered as stored; the plain
  set note left is sealed by the owner's next read or write of it. A federation push whose
  batch was stored but whose second seal fails for want of the key is
  answered `503 KEY_UNAVAILABLE` saying the batch was stored and the set
  note is not sealed: push the same batch again once the key is back to
  seal it (objects already stored are not stored twice). A local push into another instance's database holds no key of
  its own and refuses such a capture outright; push through the
  target's daemon instead. A capture stored any other way is caught by
  the owner's next `GET /captures` of the page, which answers
  `set_note_unavailable` rather than the plain note while it cannot
  seal it.
- **Sealed for good.** A sealed set note stays sealed, and readable to
  the owner, after the page's encrypted captures, or all of its
  highlights, are deleted: every later write and clear keeps it sealed,
  never plain. Without the key a write or clear of it fails (`503
  KEY_UNAVAILABLE`) and `GET /captures` answers `set_note_unavailable`.
- **Kept when the highlights go.** Deleting a page's highlights (an
  ordinary delete) leaves its set note: `GET /captures` still answers
  it, and `""` clears it.
- **Erased with the page's content.** An erasure (`DELETE
  /objects/by-source`, an erasure obligation) deletes the set note of
  every page the erased objects were highlights of, plain and sealed:
  no row keeps its text or the page's address, whatever other captures
  the page has. The answer counts the rows in `page_notes_deleted`.
  Only an http or https address is a page: a source label
  (`slack:general`, `cli`) names none, and erasing objects under it
  touches no set note.
- **The owner's erasure only.** The set notes are the owner's, and only
  the owner's erasure (the owner's own requests, the expiry sweep and
  erasure obligations, which run as the owner) has a set note step. Any
  other principal's erasure (a non-owner administrator holding
  `delete:objects`, say) deletes only what it may see and never a set
  note: it checks no hold on one, its refusals name nothing it cannot
  see, and its `page_notes_deleted` is `0`.
- **Expiry keeps it until the last capture.** The expiry sweep deletes
  a page's set note, plain and sealed, only with the page's last
  remaining capture (a highlight or not, in any status). While another
  capture of the page is stored, the expiry of one highlight leaves
  the note as it is; the expiry of the last one deletes it, under the
  same rules as an erasure (all-or-nothing, the key, holds). The
  service's erasure of one object by id, the sweep's own step, follows
  the same rule.
- **Held with the page.** A page's set note is the page's, not one
  highlight's: while the page's URL, or any capture of the page, is
  under an active hold, the note cannot change. A set or a clear (`""`)
  is refused with `409 hold_in_force` and nothing is written; an
  erasure that would delete the note is refused with `409
  hold_in_force` and erases nothing; the expiry sweep skips the page's
  last capture as held. Erasing one highlight by source key while
  another capture of the page is held is refused this way until the
  hold is released. An erasure meets these holds only on a page that
  has a set note: a plain or sealed row (a cleared one included) or,
  while the key is unavailable and a sealed set note is stored on the
  instance, any page (that note may be its). On a page with no set
  note, the holds on its captures are their own and stop only the
  erasure of the held capture. The expiry of a highlight while another capture is
  left does not touch the note, so the note's hold does not stop it
  (the highlight's own hold still does). The hold is
  checked before the note is deleted, not again in the same step: a
  hold placed between the check and the deletion does not stop it (the
  same window as the erasure's check of the objects' own holds).
- **All-or-nothing erasure.** An erasure deletes the set notes before
  any object, and while the key is unavailable and any sealed set note
  is stored (a sealed row names no page, so it may be the erased
  page's) it erases nothing. `DELETE /objects/by-source` then answers
  `503 KEY_UNAVAILABLE`, "nothing was erased", and `ctxt delete
  --source-key` exits 70; the expiry sweep skips the object until the
  key is back, and logs one warning per sweep with the count of objects
  it left (each object at debug level). This holds for every erasure on
  the instance that names a page, whatever page it is for, while the
  key is down, the expiry of a highlight whose page keeps another
  capture included (its own selection key is a page it is the last
  capture of); an object that names no page (no source, no source key)
  carries no set note and is erased as usual. A sealed set note stored
  while an erasure runs, after its check, stops it the same way before
  any object goes; the set notes it deleted before stopping stay
  deleted. Run the erasure again once the key is back: it erases the
  objects and their pages' set notes, sealed ones included. An erasure
  obligation is answered `202` and stays pending (see [`POST
  /obligations`](#post-obligations)). An object that cannot be read
  while the erasure collects the pages of what it deletes fails the
  erasure before anything is deleted.
- **Set during an erasure.** A set note written for a page while an
  erasure of its captures runs (after the note step, before the
  captures are deleted, when the page still has a highlight) is deleted
  by the erasure's second note step, run once the captures are gone.
  After that the page has no highlight and takes no note (`404`). One
  case is left: a sealed set note written in that window while the key
  becomes unavailable before the second step cannot be named, so it is
  not deleted. The objects are gone and the erasure stands (an erasure
  obligation answers `applied`); the instance logs a warning, and the
  note stays stored, sealed, until the page is erased again with the
  key available.
- **Cleared under its key.** A clear (`""`) keeps the row and its
  version, emptied. While the key provider is down a plain set note is
  cleared; a clear of a page whose set note may be sealed is refused
  (`503 KEY_UNAVAILABLE`), never answered as cleared.
- **Per instance.** The set note is kept by the instance it was written
  on: federation does not push it and no sync carries it. `dpkms
  backup` snapshots the whole SQLite database, set notes included; a
  sealed set note opens only with the instance's key (`dpkms backup
  --include-configs` carries the key files). On Postgres the database's
  own backup covers them.

The command is `ctxt edit --page <url> --note <text>` (or
`--clear-note`; `--page-file F` reads the URL from a file or stdin).

Errors, with nothing written:

- 400 `INVALID_PARAM`: `source` missing, over 8 KiB, or not an http or https address; `details.param` is `source`.
- 400 `INVALID_REQUEST`: a body that isn't JSON, an unknown field, `note` missing, `null` or not a string, or a `note` over 2 MiB.
- 403 `INSUFFICIENT_SCOPE`: a key without `write:objects`.
- 403 `OWNER_ONLY_FIELD`: any `note` (`""` included) from a restricted principal; `details.field` is `note`.
- 400 `INVALID_REQUEST`: an `If-Match` that names no version.
- 404 `NOT_FOUND`: a set note for a page with no highlight (clearing there is no error).
- 412 `PRECONDITION_FAILED`: an `If-Match` naming another version; `details.version` is the current one.
- 503 `KEY_UNAVAILABLE`: a write or clear of a sealed set note (the page has an encrypted capture, or its set note was sealed before) while the key is unavailable. The message names no content; `ctxt` exits 70 and says to restore the key and run the command again.

### `GET /lists/{id}/items`

The items of a list object (`POST /capture/item`) the caller sees, so a
client collecting the list again skips items it already captured.
Scope `read:objects`.

```
GET /api/v1/lists/9d2e…/items?source=https%3A%2F%2Fpapers.example.com%2Fp%2F1
```

| Parameter | Required | Meaning |
| --- | --- | --- |
| `source` | no | keeps only the item stored under this source: what the item capture sent as `source` (or the key the server derived without one), matched exactly (at most 8 KiB) |
| `limit` | no | 1 to 500, default 100 |
| `cursor` | no | the `next_cursor` of the previous page |

The command is `ctxt items <list-id>`: `--source S` (or `--source-file F`)
sets `source`, `--limit N` sets `limit` and `--cursor C` sets `cursor`;
`--all` reads every page and prints their rows as one body, with
`next_cursor` `null`. A list the caller cannot see exits 3, as no list.

```json
{
  "data": [
    { "object_id": "3f0c8e2a-…", "source": "https://papers.example.com/p/1", "created_at": "2026-11-03T09:01:00Z" }
  ],
  "next_cursor": null
}
```

- **Order and pages.** Oldest first (`created_at`, then `object_id`).
  `next_cursor` is an opaque string while more follow, `null` on the
  last page; pass it back as `cursor` with the same `source`. A cursor is
  a position only: every page re-applies the lookup and the caller's
  view.
- **Rows.** `object_id`, `source` (the item's source key) and
  `created_at` only: no content, note or stance. Fetch an item on `GET
  /objects/{id}`, where stance and notes follow their owner-only rules.
- **Visibility.** A list the caller cannot see is `404 NOT_FOUND`,
  the same answer, byte for byte, as an id no object has or an object
  that is not a list: a viewer cannot learn that a list, or an item in
  it, exists. In a list it sees, an item it cannot see is not listed, so
  a `source` lookup of a hidden item answers as for an item never
  captured. Active items only.

Errors:

| Status | Code | Meaning |
| --- | --- | --- |
| `400` | `INVALID_PARAM` | `source` over 8 KiB; `limit` outside 1–500; a `cursor` the server did not hand out. `details.param` names it |
| `404` | `NOT_FOUND` | no list by that id the caller sees (message `list not found`) |
| `500` | `LIST_FAILED` | anything else; the message is `internal error (request id <id>)` |

---

## Events

### `GET /events`

Server-Sent Events stream of bus events. For an external listener (a recipe that reacts to new objects), see [Listen for events](../manual/workflows/event-listener.md).

- Scope `read:objects`. A private instance needs no key.
- `Content-Type: text/event-stream`. One `data: <CloudEvents JSON>` per event, a blank line between.
- **Owner.** Every event, with the publisher's whole payload.
- **Any other principal** (a key with a share grant). Only object events (`object.ingested`, `object.updated`, `object.deleted`, `object.raw_stored`), only for objects its viewer may read: the same scoped read `find`, `list` and `get` use, decided per event by object ID.
  - The payload is rebuilt from the object as the viewer reads it. `object.updated` carries `object_id` and `type`, not `fields`. `source` and `tags` appear only when the policy projects them, and `source_key` appears with `source` (the same rule find, list and get apply to the object).
  - A hidden or missing object produces no event, as if it did not exist.
  - Jobs, upgrade, embedding and every other non-object event stay owner-only, and so do the inbox events (`inbox.captured`, `inbox.triaged`): the inbox is an owner-only surface, so a non-owner never receives them even though they carry an object.
  - A principal with no grant gets `200` and an empty stream (heartbeats only), never `403`, so the answer does not reveal what exists.
  - The stream follows the caller. Each event, and each heartbeat, authenticates the credential again and resolves the viewer as it is then (the check is reused for at most 2 seconds during a burst of events). A grant revoked or added mid-stream applies to the next event, with no reconnect. When the key or session itself is revoked or expires, the server writes a final comment, `: closed: credential no longer valid`, and ends the stream. This holds for the owner's key too; a private instance has no credential to check.
- **Deletes.** The object is gone when `object.deleted` fires, so the viewer's read cannot decide it. A non-owner gets the event only for an object that connection was already sent an event for (it saw the object exist), a replayed event included: a replay that delivers an object's `object.ingested` or `object.updated` and then its `object.deleted` delivers both. A delete of any other ID is dropped, so a listener that was away while an object it knew was deleted does not learn of it from the stream: reconcile with `find` or `list`. (The delete row does not record what the viewer could read before the deletion, so the stream cannot decide it for an object the connection never saw.)
- **Heartbeat.** While the stream is idle the server writes an SSE comment line, `: heartbeat`, every `server.events_heartbeat` (default `15s`; zero or negative selects the default). Clients ignore comment lines; proxies and clients use them to tell a quiet stream from a dead one.
- Not provided: `event:` fields and a topic filter.

**Command.** `ctxt events --follow [--types T,...] [--last-event-id N]` follows the stream as the extension sees it, with the caller's credential, until Ctrl-C or the server ends it (both exit 0). `--follow` is required: without it the command exits 2 and sends nothing, because the stream has no one-shot read. `--format json` prints each event's envelope as served, one per line; text prints its time, type and data. `--types` keeps the listed types and is applied by the CLI (the stream has no filter); `object.ingested` stands for `ctxt.runtime.object.ingested`. `--last-event-id N` sends `Last-Event-ID: N`. When the command ends it prints the last `id:` it saw to stderr, for the next `--last-event-id`. It never reconnects on its own. Exit codes: 5 for a refused credential, or `: closed: credential no longer valid` mid-stream; 6 for a server failure, any other `: closed:` comment or a dropped connection; 2 for `400 INVALID_EVENT_ID`; a `410 EVENT_ID_EXPIRED` keeps its code (exit 1) and says to re-read state and follow again without the id.

#### Event ids and resume

Object events (`object.ingested`, `object.updated`, `object.deleted`, `object.raw_stored`) are written to the `event_outbox` table in the transaction of the change that caused them ([ADR-075](../decisions/ADR-075-external-hook-surface.md) §4), and the stream serves them from it.

- **`id:`.** Each object event frame starts with `id: <seq>`, the row's position in the outbox: a positive integer that grows with every row and is never reused. Events that are not object events (jobs, upgrades, embeddings; owner-only) are live from the bus and carry no `id:` line. An `EventSource` remembers the last `id:` and sends it back on reconnect.
- **Envelope `id`.** An object event's envelope `id` is the row's UUIDv7, the same on every connection and on replay: deduplicate on it. Other events keep the UUIDv5 over topic, source, time and payload.
- **Resume.** `Last-Event-ID: <seq>` (header, or the `last_event_id` query parameter for clients that cannot set headers; the header wins) replays the rows with a greater `seq`, then follows live. `Last-Event-ID: 0` replays everything retained. Without either, the stream starts at the present: nothing earlier is sent.
- **Gap-free switch.** One cursor reads the outbox: a replay reads rows in `seq` order, a page at a time, until none is left, and the live tail reads from the same cursor when a new row is committed. A row written during the replay is read as part of it, and no row is read twice. The bus only wakes the stream; a lost wake-up is made up at the next heartbeat.
- **Viewer filter.** Replayed rows go through the same per-viewer filter, caller re-check and payload projection as live ones. A replay under a grant that has since been revoked yields nothing for what it no longer reads, and a hidden object's rows never arrive.
- **Retention.** Rows are kept `server.events_retention` (default `168h`, 7 days) and pruned hourly. The newest row is always kept.
- **`410 Gone`.** An id older than the oldest retained row (`Last-Event-ID` below the pruned floor), or ahead of the newest row the instance wrote (a restored database), is answered before the stream starts:

  ```json
  {"error": {"code": "EVENT_ID_EXPIRED",
             "message": "the event id is older than the retained events; resync from the API and reconnect without Last-Event-ID",
             "details": {"oldest_retained": 1840, "newest": 2210}}}
  ```

  Recover by re-reading current state through the API (`find`, `list`, or a ctxt cursor), then reconnect without `Last-Event-ID`, or with `newest` from the body. An `EventSource` that gets a non-200 answer stops reconnecting; the client must open a new one. A malformed id is `400 INVALID_EVENT_ID`.
- **Delivery.** Events are delivered at least once: a client that reconnects with the last `id:` it processed gets every later row, and may see one it had already handled if it did not record the id. Each connection still holds a 64-event buffer for the non-object events; those are dropped when it is full. Not built yet: pull (`?after=`), webhooks, the `/ws/bus` mirror and the hooks ([ADR-075](../decisions/ADR-075-external-hook-surface.md)).

Envelope: `{id, source, specversion: "1.0", type, datacontenttype, time, data}`. `type` is the topic.

| Topic | `source` | `data` |
|---|---|---|
| `ctxt.runtime.object.ingested` | `worker.pool` | `object_id`, `type`, `source`, `source_key`, `pipeline`, `tags` (labels), `profile_id`, `duration_ms` |
| `ctxt.runtime.object.updated` | `service.objects` | `object_id`, `type`, `fields` (always `null` today) |
| `ctxt.runtime.object.deleted` | `service.objects` | `object_id` |
| `ctxt.runtime.job.enqueued` | `service.analyze` | the full job, including its payload |
| `ctxt.runtime.job.completed` | `worker.pool` | `job_id`, `object_count`, `duration_ms` |
| `ctxt.runtime.job.failed` | `worker.pool` | `job_id`, `error`, `object_id` |

`object.ingested` example:

```
data: {"id":"…","source":"worker.pool","specversion":"1.0","type":"ctxt.runtime.object.ingested","datacontenttype":"application/json","time":"2026-11-19T21:30:00Z","data":{"object_id":"852e0fac-…","type":"text","source":"yta","source_key":"","pipeline":"text.short","tags":["star-candidate"],"profile_id":"","duration_ms":173}}
```

`source` is the object's source (`yta`, `cli`, ...). `source_key` is the object's external dedup key; it is empty for objects created through the job pipeline, which does not persist one. Reinforced duplicates (existing content hash) publish no `object.ingested`. `ctxt ingest` and importer-direct writes publish no events.

---

## Jobs

### `GET /jobs`

Lists jobs, newest first. Scope: `read:jobs`. CLI: `ctxt job list`.

Query Parameters:

- `status`: `pending`, `running`, `completed`, `failed` or `cancelled`
- `limit` (default 20)
- `offset`

#### Response

```json
{
  "data": [
    {
      "id": "job_123",
      "type": "ingest:text",
      "status": "failed",
      "payload": "...",
      "pipeline": "text.short",
      "source": "cli",
      "result_id": "",
      "error": "provider timeout",
      "retry_count": 1,
      "max_retries": 3,
      "replay_count": 0,
      "created_at": "2026-10-01T12:00:00Z",
      "updated_at": "2026-10-01T12:00:09Z",
      "started_at": "2026-10-01T12:00:01Z",
      "completed_at": "2026-10-01T12:00:09Z"
    }
  ],
  "total": 1
}
```

### `GET /jobs/{id}`

Returns one job in the same shape. Scope: `read:jobs`. An unknown ID is 404 `NOT_FOUND`. CLI: `ctxt job status`.

An element capture's job carries `user_elements`, `[{"selector": "…", "heading": "…"}]` in the capture's order (absent on other jobs and on an encrypted element capture), on `GET /jobs`, `GET /jobs/{id}` and `GET /capture/recent`. Job reads are the owner's: a restricted principal or a session that is not the owner's is refused `403 NOT_SHARED`. The gRPC `Job` message does not carry it. `ctxt job status` lists the elements as text; `ctxt capture recent` shows the selectors in an `Elements` column.

`replay_count` counts the replays of the job's `idempotency_key` that re-ran it after it failed (see the capture `idempotency_key`); `0` for a job never re-run. It goes up by one with each move from `failed` back to `pending`, in the same atomic update: concurrent replays that re-run the job once count once, and a replay answered with a `pending`, `running` or `completed` job counts nothing. It is for observability only: nothing caps replays or acts on the count. Each re-run is also logged (`replay_count` field), and `GET /stats` sums the counts as `jobs.replays`. `ctxt job status` and `ctxt job list` print the count (`Replays`), and `ctxt stats` the sum.

### `POST /jobs/{id}/retry`

Puts the job back in the queue as `pending`, spends one retry and returns the job. Scope: `write:jobs`. An unknown job, or one whose `retry_count` reached `max_retries`, is 400 `INVALID_REQUEST`. CLI: `ctxt job retry`.

### `POST /jobs/{id}/cancel`

Cancels a `pending` or `running` job and returns it as `cancelled`. Scope: `cancel:jobs`, which only `admin` holds. An unknown ID is 404 `NOT_FOUND`; a job that already finished (`completed`, `failed`, `cancelled`) is 409 `CONFLICT` and is left as it is. CLI: `ctxt job cancel`.

---

## Knowledge Objects

Knowledge objects include **tags**, **hints** and **mentions**.

#### Object content

Content above `storage.blob.threshold` is stored in the blob store, but no response carries the `blob://<key>` reference it is stored as: `raw_content` and `text_content` always hold content, on REST, gRPC and MCP alike. A reference is one the server made when it stored the blob. Text a client sends that only reads like one (`blob://…`) is ordinary content: stored and returned as written, never read from the blob store.

- **One object** (`GET /objects/{id}`, `PATCH /objects/{id}`): the whole content.
- **Lists and searches** (`GET /objects`, `/objects/{id}/related`, `/search`, `POST /find`, entity backlinks, inbox, reminders): at most `storage.blob.threshold` bytes of it, the size an object stored inline can have. A cut preview sets `metadata.content_truncated: true`; `metadata.blob_original_size` is the full length. Read the object by ID for all of it.
- For the owner, and any unrestricted viewer, a blob that cannot be read fails the request with 500, never a reference or empty content. So does a stored reference whose key is not a blob key (64 lowercase hex digits, a sha256): it is never resolved, so stored content cannot name a file or object outside the blob store.
- A restricted viewer (a share policy) gets the content after it has been read and rendered, so masking covers all of it. A list cuts after masking, at a point that splits no value, and may return less than the threshold. Under a masking policy, content that is not text (a binary file) is returned as `[binary]`. A blob that cannot be read yields no content, `metadata.content_withheld: "unavailable"`. No `blob_key`, `original_blob_key` or artifact `sha256` is returned.
- **Search** indexes the first `storage.blob.threshold` bytes of such content, never the reference. List results flag that stored prefix `metadata.text_content_truncated: true`; a read by ID returns the whole content as `text_content`.

#### Stance and version

Every object read carries `version`: 1 when the object is created, one more on every write to it (a `PATCH`, a re-capture, a reinforce, a status change). `GET /objects/{id}` and `PATCH /objects/{id}` also answer it as the `ETag` header, quoted (`ETag: "3"`), the value a conditional `PATCH` sends back as `If-Match`.

`stance` is the owner's position on the object: `agree`, `lean-agree`, `neutral`, `lean-disagree` or `disagree`, absent when there is none. It is set by a capture or `POST /analyze` (`stance` in the body), `POST /inbox`, or `PATCH /objects/{id}`. Each change is kept: `GET /objects/{id}` and `PATCH /objects/{id}` answer `stance_history`, oldest first, absent when there is none:

```json
{
  "id": "4a3b1c2d-…",
  "version": 4,
  "stance": "agree",
  "stance_history": [
    {"previous": null, "next": "lean-agree", "changed_at": "2026-12-01T09:00:00Z", "principal": "owner"},
    {"previous": "lean-agree", "next": "agree", "changed_at": "2026-12-02T10:30:00Z", "principal": "owner"}
  ]
}
```

A `previous` of `null` is a first stance, a `next` of `null` a cleared one; `principal` is who changed it: the caller of a `PATCH` or a raw `POST /analyze`, the submitting principal of a queued capture; absent when no principal is known: a queued capture made the change for the owner (its job records no principal), or the instance runs without authentication (a private instance, where the caller is the owner but no principal is named). Setting the stance it already has adds no entry. The history is deleted with the object. Lists and searches carry `stance` but not the history.

The stance and its history are owner-private: a share-policy viewer never gets them, whatever fields its policy shows (`"*"` included), cannot set them, and cannot query by stance (`stance==` in its `/search` is `400 INVALID_REQUEST`; over gRPC `NodeAwareSearch`, `InvalidArgument`); a share policy cannot filter by it either. A restricted principal that sends a `stance` (a capture, `POST /analyze`, `POST /pipelines/enqueue`, `POST /inbox`, or `PATCH /objects/{id}`, where a `null` stance counts too) is refused with `403 OWNER_ONLY_FIELD`, `details.field` `"stance"`, before anything is stored; without a `stance` the same request goes through.

The stance, its history and `version` never leave the store: a federation push sends none of them, and an instance receiving a push or pulling from a publisher stores none it is sent. Events carry none of them either: an `object.raw_stored` event's object comes without them, and `object.updated` names `stance` in `fields` without its value. So no copy of the stance outlives the object in the event outbox when it is deleted or erased.

Only the owner holds a stance (a restricted principal cannot set one, federation carries none), so stance counts and the stance order cover the owner's own objects:

- `GET /objects/facets` answers `stance`, the count per stance, and `POST /find` with `facets` answers `stance_facets`, the same counts over what `filter` matches. Every stance is named, `0` when no object holds it; objects without a stance are not counted. A restricted viewer's answer has neither key.
- `GET /objects?sort=stance` orders `agree` first through `disagree` (`dir=desc` reverses), objects without a stance last either way, equal stances newest first. A restricted viewer asking for it gets `400 OWNER_ONLY_SORT` and no rows.
- `GET /entities/{slug}/stance` answers the stance spread of the objects mentioning an entity. A restricted principal gets `403 OWNER_ONLY_FIELD` and no counts (see [`GET /entities/{slug}/stance`](#get-entitiesslugstance)).

The commands: `ctxt edit <id> --stance <v>` (or `--clear-stance`) sends `stance` to `PATCH /objects/{id}`, and `--if-version N` sends `If-Match: "N"`; a stale version exits 4, a restricted principal's stance exits 5. `ctxt show <id>` prints `version` and, for the owner, `stance`. `ctxt list --sort stance` sends `sort=stance` (with `--dir desc`, `dir=desc`); `ctxt list --facets` prints the stance counts, which its JSON carries as `stance_facets` beside `facets` (the `stance` and `data` of `GET /objects/facets`). `ctxt entity stance <slug>` reads the spread.

#### Highlight note and colour

A highlight is an object carrying a text-quote `anchor` (a selection captured with one). Its note is the object's `inbox_note`, the note given at capture; its colour, `highlight_color`, is the colour a client paints it in: `yellow`, `cyan` or `pink`, absent when there is none. The colour is its own field, apart from the stance, and the same in every browser that repaints the page.

Both change through `PATCH /objects/{id}`: `note` replaces the note (`""` clears it), `highlight_color` sets the colour (`null` clears it). A colour on an object without an anchor is `400 INVALID_REQUEST`; a note on an encrypted object is `400 INVALID_REQUEST` too, since the note is sealed with it. Each change bumps `version`. A patch emits one `object.updated`; one that sets only the stance or the colour names them in `fields` (`stance`, `highlight_color`), without the value. `GET /objects/{id}` and `PATCH /objects/{id}` answer both to the owner, and `GET /captures` carries the colour on each of the owner's rows.

Both are the owner's, like the stance: a restricted principal never gets them, and one that sends `note` or `highlight_color` (`""` and `null` included) is refused with `403 OWNER_ONLY_FIELD`, `details.field` naming the field, before anything is written. A restricted principal's edit of a field it may change (a tag, say) leaves the owner's note and colour as they are. The colour never leaves the store: federation, events and external steps carry none.

The commands: `ctxt edit <id> --note <text>` (or `--clear-note`) and `--color <name>` (or `--clear-color`); `ctxt show <id>` prints the colour, and `ctxt capture highlights <url>` lists it in a `Color` column, for the owner.

### `GET /objects`

Lists the objects that match a filter, one page at a time. Scope: `read:objects`.

#### Query Parameters

Every parameter is optional and takes exactly one non-empty value. An unknown, repeated, empty or malformed parameter is a 400 `INVALID_PARAM` whose `details.param` names it. Filters combine with AND.

| Parameter | Matches |
|---|---|
| `type`, `subtype` | the object's type or subtype |
| `tagged` | objects by tag: `a,b` any of the labels; a leading `+` marks a label required (`+a,+b` all; `+a,b,+c` a and c required, b only ranks); with no `+` label one plain label must match. Every listed label an object carries counts one in the ranking, more first. The parameter may repeat; values join in order. Only commas separate labels, so a label may hold spaces (`machine learning` is `machine%20learning`). Labels match regardless of case: `design` selects objects tagged `Design`, `design` or `DESIGN`, `écriture` selects `Écriture`, and `design,DESIGN` is one label. After its operator, a label takes the hints rule's leading `#`: `#Design` and `+#design` name design. Only a `+` as a term's first character is the operator, so `#+design` is the plain label `+design`. `+` is read raw from the query string, not as a space: `tagged=+a,b` and `tagged=%2Ba,b` both mean a required, and a `+` past a label's first character is literal. An unknown label matches nothing; an empty label, a bare `+`, or a leading `-` (reserved for exclusion) is 400 |
| `mention` | objects mentioning the entity, as `@ns.slug` or `ctxt://entity/...` |
| `pipeline` | the pipeline that produced the object |
| `status` | `active` (the default), `inbox`, `discarded`, `raw`, or `all` for every status |
| `since`, `until` | `created_at` bounds, half-open: `since <= created_at < until`. RFC 3339 (`2026-02-10T09:00:00Z`) or a UTC date (`2026-02-10`): a date `since` is that day's start, a date `until` the start of the next day, so `until=2026-02-10` takes the whole 10th |
| `meta_type` | `metadata.type` |
| `topic`, `person` | an element of `metadata.topics` / `metadata.people` |
| `source_type` | `metadata.source_type` |
| `mentioned_since`, `mentioned_until` | a `metadata.dates_mentioned` date on or after / on or before the date (`YYYY-MM-DD` only) |

Order and paging:

| Parameter | Values | Default |
|---|---|---|
| `sort` | `created_at`, `updated_at`, `stance` (owner only, see [Stance and version](#stance-and-version)) | `created_at` |
| `dir` | `asc`, `desc` | `desc`; under `sort=stance`, `agree` first unless `desc` |
| `limit` | integer >= 0; `0` returns every match | `20` |
| `offset` | integer >= 0 | `0` |
| `changed_after` | integer >= 0, a change sequence | none |

`changed_after=N` lists by change order instead: the objects created or updated after change sequence `N`, oldest change first. Every insert and update moves an object's sequence past all earlier ones, whatever its `created_at` and `updated_at` say, so an old object edited since `N` appears here and not under `since=<created_at>`. It cannot be combined with `sort`, `dir` or `offset` (400 `INVALID_PARAM` naming that parameter): the order is fixed and the position is the cursor. `status` and the other filters still apply, `tagged` among them: required and any-mode tags select, but a `tagged` that ranks by tags matched (two or more tags with none required, or a plain tag beside a required one) is 400 (`tagged`) because it would reorder the page; `status` defaults to `active`, so pass `status=all` to see an object that was discarded. `0` starts from the first change. Not accepted by `GET /objects/facets`.

Errors, with nothing listed:

| Status | Code | Meaning |
| --- | --- | --- |
| `400` | `INVALID_PARAM` | an unknown, repeated, empty or malformed parameter, or `changed_after` with `sort`, `dir` or `offset`; `details.param` names it |
| `400` | `OWNER_ONLY_SORT` | `sort=stance` from a restricted viewer; `details.param` is `sort` |

RSQL queries go to `GET /search?q=`; `q` is not a parameter here. `GET /search` accepts `profile` as the caller's focus profile, a lens: it never narrows the results, and what a caller sees is set by its viewer scope alone (ADR-080). The gRPC `Search` and `NodeAwareSearch` `profile_id` field works the same way.

Each `GET /search` is recorded in the caller's search history. Send `history=false` to run it without recording; any value other than a boolean (`true`, `false`, `1`, `0`) is 400 `INVALID_REQUEST`. A search run without recording answers with the header `X-Search-History: off`. Servers that predate the parameter ignore it and record, so treat a response without that header as recorded.

The command is `ctxt list --q <query>` (`--limit`, `--start` set `limit` and `offset`); `--no-history` sends `history=false`.

#### Response

`total` counts every match; `data` holds one page.

```json
{
  "data": [
    {"id": "o-a", "type": "article", "status": "active", "tags": [{"label": "ux"}], "created_at": "2026-01-10T09:00:00Z", "updated_at": "2026-06-01T09:00:00Z"}
  ],
  "total": 1
}
```

With `changed_after`, the response also carries `next_changed_after`: the change sequence of the page's last object, or the request's own value when the page is empty. Pass it as `changed_after` for the next page; a page shorter than `limit` means the listing has caught up. Objects do not carry their own sequence: it is an offset in one store's change order, and the response-level cursor is the only place it appears.

```json
{"data": [{"id": "o-a", "...": "..."}], "total": 1, "next_changed_after": 17}
```

Viewer scoping: a restricted viewer is listed only the objects it may see, rendered through its policy, and `total` counts only those. The cursor is a position in the store's whole change order, so it jumps over the changes to objects the viewer cannot see. That gap (how many changes lie between two visible ones) is the one thing the list reveals about hidden objects, and it cannot be removed while the cursor is a store position. No hidden object's id, content or existence is named. An empty page returns the viewer's own cursor unchanged, so a viewer never learns that hidden changes happened after it.

### `GET /objects/facets`

Counts the objects that match a filter by `metadata.type` (`data`; objects without one count under `(none)`) and, for the owner, by stance (`stance`, see [Stance and version](#stance-and-version)). Scope: `read:objects`.

Takes the filter parameters of `GET /objects` (`type` through `until`), with the same validation. `limit`, `offset`, `sort`, `dir` and `changed_after` are rejected: counts cover every match.

```json
{
  "data": {"observation": 1, "task": 1, "(none)": 1},
  "stance": {"agree": 1, "lean-agree": 0, "neutral": 0, "lean-disagree": 1, "disagree": 0}
}
```

A restricted viewer's answer has `data` only: no `stance` key.

No match returns `{"data": {}}`.

### `GET /tags`

Lists the tag labels in use with the number of objects carrying each, for tag autocomplete. Only active objects count, and an object counts once per label. A restricted viewer's counts cover only the objects it may see, as `GET /objects/facets` does, so it never learns a label from an object it cannot. Scope: `read:objects`.

| Parameter | Values | Default |
|---|---|---|
| `prefix` | keep labels starting with it, ignoring case; omit for every label | none |
| `limit` | 1 to 100 | 20 |

Ordered by count, highest first, then by label (byte order). An empty `prefix`, a `limit` outside 1 to 100, a repeated parameter or an unknown one is 400 `INVALID_PARAM` naming it. Labels differing only in case are one entry, counting each object once even when it carries two spellings (older data can). The entry shows the spelling most objects carry; a tie goes to the spelling on the earliest-created object, compared to the second, then to byte order.

```json
{"data": [{"label": "api", "count": 2}, {"label": "ux", "count": 2}, {"label": "design", "count": 1}]}
```

No match returns `{"data": []}`.

**Command.** `ctxt tags [--prefix P | --prefix-file F] [--limit N]`; `--format json` prints the answer as served, text a label and count table. `--prefix-file F` (`-` for stdin) reads the prefix from a file. The prefix is sent as given, so an empty one is refused by the server (exit 2).

### `GET /search-history`, `DELETE /search-history`

The searches recorded for the caller (see `search.history.enabled` in [config-and-permissions](../manual/reference/config-and-permissions.md)).

`GET` lists them, newest first. Scope: `read:objects`. A principal other than the owner gets its own searches only.

| Parameter | Values | Default |
|---|---|---|
| `profile_id` | keep one profile's searches | all |
| `limit` | searches to return | 50 |
| `offset` | searches to skip | 0 |

```json
{"data": [{"id": "sh_1a2b3c4d", "query": "burn rate", "profile_id": "work", "strategies_used": "fts,vector", "result_count": 3, "owner_principal": "owner", "searched_at": "2026-03-04T10:00:00Z"}]}
```

`DELETE` removes the caller's own searches and answers `204` with no body: one profile's with `profile_id`, otherwise all of them, those recorded with no profile included. Scope: `delete:searches`. Every caller, the owner included, removes only the searches it ran. `all_principals=true` removes every principal's searches instead (one profile's with `profile_id`); it is the owner's alone, and any other principal gets `403` with nothing removed. `all_principals=false` is the plain clear; any other value is `400 INVALID_PARAM`. A backend without search history answers `501 NOT_IMPLEMENTED`.

| Route | Command |
|---|---|
| `GET /search-history` | `ctxt history list [--profile-id ID] [--limit N] [--offset N]`; `--format json` prints the answer as served |
| `DELETE /search-history` | `ctxt history clear [--profile-id ID] [--all-principals] --confirm-token=<token>`: destructive, refused until the token its refusal prints is passed back; `--all-principals` sends `all_principals=true` (owner only, exit 5 for anyone else); `--format json` prints `{"cleared": true}`, with `profile_id` and `all_principals` when given; the text answer says whose searches went (the caller's own, or every principal's with `--all-principals`) |

A refusal follows the shared exit table: `403` without `delete:searches` exits 5.

### `GET /objects/{id}/related`

Objects that share a mention target with the object, following shared targets up to `depth` hops. The object itself is never included. Scope: `read:objects`.

| Parameter | Values | Default |
|---|---|---|
| `depth` | 1 to 3 | `1` |
| `limit` | 1 to 100 | `10` |

Any other parameter is a 400 `INVALID_PARAM`. An unknown `{id}` is a 404 `NOT_FOUND`.

```json
{"data": [{"id": "o-b", "type": "note", "...": "..."}]}
```

**Command.** `ctxt related <object-id> [--depth N] [--limit N]`; `--format json` prints the answer as served. It sends no text anywhere. A positional argument is always an object id, even one named `draft`.

### `PATCH /objects/{id}`

Changes an object's editable metadata and returns the stored object, as `GET /objects/{id}` does (with `stance_history` and the `ETag`). Scope: `write:objects`. REST only; gRPC has no equivalent method.

Send only the fields to change. Each field is optional, but the body needs at least one:

| Field | Type | Effect |
|---|---|---|
| `type` | string | replaces the type |
| `subtype` | string | replaces the subtype |
| `title` | string | replaces the summaries with this one; `ctxt list` and `show` print the first summary as the title |
| `summary` | string | replaces the first summary and keeps the others |
| `tags` | string array | replaces the tags, each element read by the rule of the analyze `hints` (commas or spaces separate tags, leading `#` dropped, refused characters and limits are 400). A tag the object already carries in any case keeps its stored spelling, `source` and `weight`; a new tag gets `source: "manual"`. `[]` clears the tags; a list that is not empty but names no tag (`["#"]`, `["+"]`) is 400, never a clear |
| `mentions` | string array | replaces the mentions; each is `@namespace.slug` or `ctxt://entity/<namespace>/<slug>`. `[]` clears them |
| `stance` | string or `null` | sets the stance (`agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree`); `null` clears it. A change is appended to `stance_history` under the caller's principal (see [Stance and version](#stance-and-version)) |
| `note` | string | replaces the note (`inbox_note`); `""` clears it. Refused on an encrypted object (see [Highlight note and colour](#highlight-note-and-colour)) |
| `highlight_color` | string or `null` | sets a highlight's colour (`yellow`, `cyan`, `pink`); `null` clears it. Only an object carrying an `anchor` takes one |

`updated_at` moves to the time of the update, and `version` grows.

Conditional update: send `If-Match` with the version the object was read at, as the `ETag` carries it (`If-Match: "3"`) or bare (`If-Match: 3`). When the object is at another version the patch is refused with 412 `PRECONDITION_FAILED`, `details.version` and the `ETag` header naming the current version, and nothing is written; re-read and retry. Without `If-Match` (or with `If-Match: *`) the patch is unconditional. The version is owner-private: a restricted principal's reads carry no `version` or `ETag`, and its `If-Match`, whatever version it names, is refused with 403 `OWNER_ONLY_FIELD`, `details.field` `version`, no version in the body or headers, and nothing is written.

A patch is written in one transaction: the fields, the note, the stance and the colour it sets land together or not at all. A hold on the object, or a stale `If-Match`, is checked in that transaction and refuses the whole patch.

```json
{"title": "Onboarding notes", "tags": ["ux", "onboarding"], "mentions": ["@ux.onboarding"]}
```

Errors, with nothing written:

- 400 `INVALID_REQUEST`: a body that isn't JSON, an unknown field, a field of the wrong type, no field, `title` together with `summary` (both set the first summary), a `stance` or `highlight_color` outside its set (the message names it), a `highlight_color` on an object without an anchor, a `note` on an encrypted object, or an `If-Match` that names no version.
- 400 `INVALID_MENTION`: a mention that doesn't parse.
- 403 `OWNER_ONLY_FIELD`: a `stance` (`null` included), `note` (`""` included) or `highlight_color` (`null` included) from a restricted principal, `details.field` naming it; or its `If-Match`, `details.field` `version`.
- 404 `NOT_FOUND`: no object with that ID.
- 409 `hold_in_force`: a hold on the object.
- 412 `PRECONDITION_FAILED`: the owner's `If-Match` names a version the object no longer has.

### `DELETE /objects/{id}`

Deletes the object and its edges. The entity pages it fed drop it as a source: a page keeps its other sources and is recompiled, and a page left with none is deleted. A hold on the object or on a page it fed refuses the delete with 409 `hold_in_force` before anything is deleted. A page that cannot be rewritten after the delete is logged and does not fail the call. Answers 204 with no body. Scope: `delete:objects`, which only `admin` tokens hold: a `writer` gets 403 `INSUFFICIENT_SCOPE`. An unknown ID is a 404 `NOT_FOUND`. Deleting an access authority record is a change, refused with 403 `NOT_AUTHORITY` before any hold is read (see [Authority records](#authority-records)). REST only; gRPC has no equivalent method.

To delete by filter, list the IDs with `GET /objects` and delete each one; `ctxt delete` does this.

### `POST /obligations`

Applies one bos.obligations/v1 obligation (erase, hold or release) as
the owner: the documents and statuses of the access protocol's `POST
/bos/v1/obligations`, run as the operator. Scope: `delete:objects`;
owner only (a restricted principal is refused with `403 NOT_SHARED`,
and the owner's receiver itself acts for the owner alone: any other
caller is refused, `not_permitted`, before anything is read or
erased, naming nothing), and never a browser
session: a web UI or extension session is refused with `403
INSUFFICIENT_SCOPE` though it holds the scope. `ctxt obligation apply`
sends it. REST only.

What the owner's obligation does is the operator's, never the access
authority's: the holds it places carry source and `placed_by`
`operator`, its releases `released_by` `operator`, and its erasures a
tombstone with source and `erased_by` `operator` and an audit entry with
actor `operator`. Its ids are the owner's own: the authority's
obligations (`/bos/v1/obligations`) are a separate id space, so an id
one used is free for the other, never `409 id_reused` across the two,
and neither reads the other's status. A release follows the hold routes'
rule (see "Holds" below): it frees the operator's holds of that hold id
and every other hold that is not the access authority's. While an
authority is bound, a subject that only the authority holds under that
id (source `bos`) refuses the release with `409 hold_in_force`, checked
for every subject before any hold is released; an operator hold beside
the authority's is released and the authority's stays in force. With
none bound, the release frees the holds under `bos` too. The access
authority's own release (`/bos/v1/obligations`) frees only its holds,
never the operator's. An erase naming an authority record (an authority
address, or a key a record is stored under or derived from) is refused
with `403 not_permitted`, checked for every subject before any is
erased: only the authority erases its records.

```json
{"id": "ob-1", "kind": "erase", "subjects": ["https://example.com/post#sel:h1"], "effective_at": "2026-12-18T09:00:00Z", "tombstone": true}
```

`kind` is `erase`, `hold` or `release` (`anonymize` is refused with
`kind_unsupported`); `hold` names the hold for hold and release. The
answer is the obligation's status document:

- **200, `applied`.** Done, with a receipt: `completed_at`, `counts`
  (`objects`, and `derived` objects and pages), `absent` subjects that
  matched nothing, and `digest` (`sha256:` over the sorted subjects,
  joined by newlines). The same document sent again replays the stored
  status without running it again; the same `id` with another body is
  `409 id_reused`.
- **202, `accepted`.** An erase accepted and pending, with a `message`
  and no receipt. An erase is all-or-nothing: while the key is
  unavailable and any sealed page set note is stored, it erases nothing
  (see "Erased with the page's content" under `PATCH /captures/note`).
  A pending erase is stored as accepted and never retried by the
  instance: the sender sends the same document (same `id`, same body)
  again once the key is back, which runs it again, and only a run that
  erases everything answers `applied` with a receipt. The owner cannot
  read a stored status: `GET /bos/v1/obligations/{id}` is the access
  authority's alone, answers only the authority's obligations, and
  there is no owner status route or command yet; send the document
  again to learn where it stands (an applied one replays its receipt).
  When a sealed note turns up while the erase runs, the subjects erased
  before it stay erased, set notes included, and the run that completes
  counts them as `absent`.

Refusals answer the status document with `state: "failed"`, `code` and
`message`: `400 obligation_invalid` or `kind_unsupported`, `409
hold_in_force` (an active hold on a subject, on what erasing it would
delete, or on the set note of a page it would erase that has one,
checked for every subject before any is erased: nothing erased; or a release of a hold only the authority holds, nothing
released) or `id_reused`, `403 not_permitted` (an erase of an authority record, nothing erased), `503 unavailable`. Contract: `contracts/obligation-apply.eva.yaml`.

### Holds: `GET`, `POST /holds`, `DELETE /holds/{hold_id}`

A hold stops every change to, and every deletion of, the objects it covers until it is released. Scope: `delete:objects`; the routes are the owner's (a restricted principal gets 403 `NOT_SHARED`). CLI: `ctxt hold list|place|release`.

- `GET /holds` lists active holds, filtered by `object_id`, `source_key`, `hold_id` or `source`.
- `POST /holds` takes `{"object_id" | "source_key", "hold_id", "reason", "source"?, "placed_by"?}` and answers 201 with the holds in force. A `source_key` with no stored object yet places an address-level hold on the key. Placing a hold the same source already holds under that `hold_id` stores nothing and answers the hold already in force.
- `DELETE /holds/{hold_id}` takes `object_id`, `source_key`, `source` and `reason` as query parameters and answers `{"hold_id", "released"}`.

Each hold carries the source it was placed under. An active hold is keyed by object, source and `hold_id`, so the operator and the access authority may each hold the same object under the same `hold_id`. A release frees only the holds its source owns, and the other stays in force.

An access authority is bound when `sharing.authority.enabled` is on and both `sharing.authority.principal` and `sharing.authority.scope` are set. The access authority is the peer principal bound that way; the same check guards the `/bos/v1` routes. On a private instance, which has no authentication, the owner passes that check when an authority is bound.

- **The authority's holds**, while an authority is bound, are the holds under source `bos`, whoever placed them. Only the authority places and releases them, through `POST /bos/v1/obligations` (kinds `hold` and `release`). A `release` obligation names the `hold` id and, as its subject, the source key of each object the hold covers: it releases the holds under that id that carry one of those keys.
- **The operator's holds** are every other hold, whatever source it is stored under. The hold routes place them under the source `operator` and release them.
- **With no authority bound**, the `/bos/v1` routes refuse every call, so no obligation can release a hold. The operator then releases the holds under `bos` too: `DELETE /holds/{hold_id}` and `ctxt hold release` free them, and the stored source is kept. Binding an authority makes the holds still under `bos` the authority's again.

The hold routes act as the operator for every caller, the authority peer and a private instance's owner included. A `source` other than `operator`, or `placed_by` naming the authority, is refused with 403 `NOT_AUTHORITY`, bound or not, and nothing is placed or released. While an authority is bound, an operator release that finds only an authority hold under that `hold_id` is refused with 403 `FORBIDDEN`. The rule is enforced in the service: `ctxt hold` answers the same (exit 5), and gRPC and MCP have no hold methods.

The `placed_by` name of an operator hold is what the caller sends; only the authority's name is refused.

A hold under `bos` stored with no source key, one placed by `object_id` on an object that has no source key (before only the authority could name `bos`), is named by no `release` obligation, whose subjects are source keys. While an authority is bound, the operator is refused it too, so it stays in force with no release path. With no authority bound, the operator releases it like any other.

### Erasure by source key: `DELETE /objects/by-source`

`DELETE /objects/by-source?source_key=<key>&tombstone=true` erases every object stored under the key, and what is derived from them, as the operator; with `tombstone=true` it records an erasure tombstone, and while the tombstone stands no object is stored under that key again. Scope: `delete:objects`. CLI: `ctxt delete --source-key <key> [--tombstone]`. An active hold of any source on a matched or derived object refuses the erasure with 409 `hold_in_force`. `500 erasure_incomplete`: the objects are erased, but an entity page rebuilt from one meanwhile could not be scrubbed; `details.pages` holds its id. Erasing the key again finishes it (see [Erasure by source key](../operations/compliance.md#erasure-by-source-key)).

Erasing the authority's records is the authority's alone, through an `erase` obligation, which writes the tombstone under its source. The route refuses with 403 `NOT_AUTHORITY`, from every caller, and erases nothing and writes no tombstone, when:

- `source` is anything other than `operator`;
- the key is an authority address (`bos://…`, any case);
- an object stored under the key, or derived from one, is an authority record;
- an entity page the erasure would delete or rewrite (one that cites an erased object) is an authority record.

A restricted caller whose view leaves out the source fields is refused with 403 `NOT_SHARED` instead, and the answer names neither the source nor the key.

The route takes no `check` parameter: a request carrying one is refused with 400 and erases nothing.

#### The erasure's check: `GET /objects/by-source/check`

`GET /objects/by-source/check?source_key=<key>` runs the erasure's plan and erases nothing: it is a read on its own path, so a dpkms without it answers 404 or 405 and never erases. It answers `200 {"source_key": "<key>", "erasable": true}` when `DELETE /objects/by-source` of the key would not be refused, and otherwise the refusal the erasure itself answers, checked in the erasure's order: 403 `NOT_AUTHORITY` or `NOT_SHARED`, 409 `hold_in_force`, or 503 `KEY_UNAVAILABLE` when what the key erases names a page and a sealed set note is stored while the key is unavailable (the erasure would erase nothing; the CLI exits 70). It takes no `source` (400). Scope: `delete:objects`, as the erasure. CLI: `ctxt delete --source-key <key> --dry-run`, which accepts only that `erasable` answer for its key: a 404 or 405, or any other body, exits 70 (`PREREQUISITE`) and names nothing.

The check names no object. A restricted caller is refused as from the erasure: with 403 `NOT_AUTHORITY` for an authority address (`bos://…`), whatever its view holds, or for a record whose source fields it sees; otherwise with 403 `NOT_SHARED` when anything in its view sits under the key or derives from it. It gets 200 only when nothing in its view does and the key is no authority address. A restricted caller's erasure meets no set note, so it never gets the 503. So, like the erasure, the check tells a restricted caller whether objects it sees carry the key, and nothing beyond what the erasure itself answers.

### Authority records

Objects of source `bos`, or with a `bos://` source key, are the access authority's records. Record-level access reads objects of source `bos` as the authority's. The value is matched without regard to case or surrounding space.

The authority writes its records through two paths only. Its feed, which ctxt reads from the authority, stores them. Its obligations on `POST /bos/v1/obligations` hold, release and erase them. No `/api/v1` route, MCP tool, gRPC method or `ctxt` command acts for the authority. Each one refuses to store, change or delete an authority record from every caller, the authority peer and a private instance's owner included. The refusal is 403 `NOT_AUTHORITY` (gRPC `PermissionDenied` `NOT_AUTHORITY: …`, CLI exit 5), and nothing is stored, changed or deleted.

- **Create.** A `source`, `source_key`, page `url`, item `source` or list `url`, or a URL submitted as content, that names the authority is refused on `POST /analyze`, `POST /pipelines/enqueue`, `POST /capture/{page,selection,element,item}`, `POST /inbox`, `POST /lateral/candidates` and each record of `POST /import`. `POST /federation/push` with such an object is refused whole.
- **Change.** `PATCH /objects/{id}`, a body replacement, `PUT` and `DELETE /objects/{id}/expiry`, `POST /objects/{id}/reprocess`, and setting a class or a reminder on an authority record are refused.
- **Delete.** Deleting a record is a change. `DELETE /objects/{id}` on an authority record is refused, with a hold and without one: the refusal comes before any hold is read, so a held record answers 403 `NOT_AUTHORITY`, not 409. Only the authority deletes its records, through an `erase` obligation, which writes its tombstone so its feed does not store the record again.
- **A restricted caller** whose view leaves out the record's source fields is refused as for any other change it may not make (403 `NOT_SHARED`). The answer names neither the source nor the key. A record the caller does not see answers 404, as any object it does not see.
- **Erasure** by source key is refused as described above.
- **Without a caller to answer.** A feed or batch item that names the authority as its source is not enqueued. A pulled object labelled as an authority record is left out, and the pull goes on past it.

The rule holds with an authority bound and with none. With none bound, no obligation reaches the instance, so a record stays until an authority is bound again and erases it. This differs from holds on purpose: with no authority bound the operator releases a hold under `bos`, because the hold locks the operator's own object and nothing else could lift it; a record is the authority's content, and keeping it changes nothing of the operator's. Deletion and erasure by key agree: both are refused, bound or not.

Deletions that no caller starts are not checked: the expiry sweep erases an object whose expiry has passed, a record included. Callers cannot set or clear the expiry of a record, so the expiry it carries is the one it was stored with. `dpkms housekeeping prune` is a caller's delete: it keeps authority records, in its `--dry-run` plan as in a run, and says how many it kept.

The rule applies to new writes: an object stored with the authority's label by another path keeps it, and only the authority changes or deletes it.

### `POST /objects/{id}/reprocess`

Queues a job that re-runs one enrichment step on a stored object and writes the result back to it. The job runs on the dpkms host with that host's providers and configuration. Scope: `write:objects`. REST only; gRPC has no equivalent method.

```json
{"step": "tagger"}
```

`step` is required and is one of `structured_metadata`, `entity_extractor` or `tagger`. The response is 202:

```json
{"job_id": "5f0c…", "object_id": "o-a", "step": "tagger"}
```

Follow the job with `GET /jobs/{job_id}`. Its type is `object:reprocess`, and on completion `result_id` is the object ID. A job whose object was deleted in the meantime fails without a retry.

Errors: 400 `INVALID_REQUEST` for an unknown or missing `step`, an unknown field or a body that isn't JSON; 404 `NOT_FOUND` for an unknown object. Nothing is queued on an error.

### `POST /edges`

Stores a typed link between two objects and, unless the type is symmetric, its inverse, in one transaction. Scope: `write:objects`. REST only; gRPC has no equivalent method.

```json
{"source": "o-a", "target": "o-b", "type": "extends", "context": "newer research"}
```

`type` is one of `extends`, `contradicts`, `supersedes`, `supports`, `related-to`, `derived-from`, `part-of`, or an inverse name (`extended-by`, `contradicted-by`, `superseded-by`, `supported-by`, `derived-to`, `has-part`). Captures write `part-of` themselves. `contains` and its inverse `contained-in` are written only by item captures (`POST /capture/item`), from a list to its items (see Capture): `POST /edges` refuses them for every caller, the owner included, and so does a capture's `attach_to` naming a list, so a list holds only what was captured into it. The inverse edge runs from `target` to `source` with the inverse type; `related-to` is symmetric and stores one edge. `context` is optional and is stored as each edge's `metadata.context`. The response is 201 with the stored edges, forward first:

```json
{"data": [
  {"id": "…", "from_type": "object", "from_id": "o-a", "to_type": "object", "to_id": "o-b", "edge_type": "extends", "weight": 1, "metadata": {"context": "newer research"}, "created_at": "…"},
  {"id": "…", "from_type": "object", "from_id": "o-b", "to_type": "object", "to_id": "o-a", "edge_type": "extended-by", "weight": 1, "metadata": {"context": "newer research"}, "created_at": "…"}
]}
```

Errors, with nothing stored: 400 `INVALID_REQUEST` for a missing `source`, `target` or `type`, an unknown type, `contains` or `contained-in`, an unknown field or a body that isn't JSON; 404 `NOT_FOUND` when either object is missing.

### `GET /objects/{id}/edges`

The object's edges to and from other objects: typed links, their inverses and other object-to-object edges. Scope: `read:objects`. REST only.

| Parameter | Values | Default |
|---|---|---|
| `direction` | `out`, `in`, `both` | `both` |
| `type` | an edge type; only edges of that type | every type |
| `depth` | 1 to 3 | none |

Without `depth`, every edge touching the object: outbound first, then inbound. With `depth`, a breadth-first walk to that many hops that reaches each object once, through the first edge found; `direction` and `type` apply at every hop. Each entry is a hop:

```json
{"data": [
  {"depth": 1, "from": "o-a", "direction": "out", "object_id": "o-b", "edge": {"edge_type": "extends", "...": "..."}},
  {"depth": 2, "from": "o-b", "direction": "out", "object_id": "o-c", "edge": {"edge_type": "supports", "...": "..."}}
]}
```

`from` is the object the hop leaves, `direction` whether the edge leaves it (`out`) or points at it (`in`), and `object_id` the other end. No edges is `{"data": []}`. Any other parameter, or a value out of range, is a 400 `INVALID_PARAM`; an unknown `{id}` a 404 `NOT_FOUND`.

### `DELETE /edges`

Deletes the links between two objects in both directions, each link together with its inverse, in one transaction. Scope: `delete:edges`, which only `admin` tokens hold: a `writer` gets 403 `INSUFFICIENT_SCOPE`. REST only.

| Parameter | Values |
|---|---|
| `source` | object ID, required |
| `target` | object ID, required |
| `type` | a link type, optional |

With `type`, only `source -[type]-> target` and `target -[inverse]-> source` go. Without it, every link either way between the two, a list's `contains` and `contained-in` included. Object edges that are not links (mentions, alternatives) stay. The response is 200 with the number of edges deleted, 0 when there were none:

```json
{"deleted": 2}
```

A missing `source` or `target`, an unknown type or any other parameter is a 400 `INVALID_PARAM`.

### Aliases

An alias is a human-readable name for one object ID, stored in the instance's `aliases` table. A `global` alias resolves in every profile; a `profile` alias resolves only for its profile and wins over a global alias of the same name. The key is (`alias`, `scope`, `profile`): one global `charter` and one `charter` per profile can coexist. REST only: gRPC and MCP have no alias methods, and no `ctxt` command calls these routes. A storage backend without an alias store answers every alias route with 501 `NOT_IMPLEMENTED`.

#### `POST /aliases`

Stores an alias. Scope: `write:objects`.

```json
{"alias": "charter", "object_id": "o-a", "scope": "profile", "profile": "work"}
```

`alias` and `object_id` are required. `scope` is `global` (the default) or `profile`; `profile` is required with `profile` and refused with `global`. The response is 201 with the stored alias:

```json
{"alias": "charter", "object_id": "o-a", "scope": "profile", "profile": "work", "created_at": "…", "updated_at": "…"}
```

Errors, with nothing stored: 400 `INVALID_REQUEST` for a missing field, an unknown scope, a scope/profile mismatch or a body that isn't JSON; 404 `NOT_FOUND` for an unknown object; 409 `CONFLICT` when the (`alias`, `scope`, `profile`) key is taken. Delete the alias first to point it elsewhere.

#### `GET /aliases`

Lists aliases, all of them or, with `?object_id=`, those pointing at one object. Scope: `read:objects`. The response is 200 with a JSON array of alias records, `[]` when there are none.

#### `GET /aliases/{alias}`

Resolves an alias. Scope: `read:objects`. With `?profile=`, that profile's alias is tried before the global one; without it, only the global alias. The response is 200:

```json
{"alias": "charter", "object_id": "o-a"}
```

An alias that resolves to nothing is a 404 `NOT_FOUND`.

#### `DELETE /aliases/{alias}`

Deletes one alias by its key. Scope: `delete:aliases`, which only `admin` tokens hold: a `writer` gets 403 `INSUFFICIENT_SCOPE`. `?scope=` defaults to `global`; `?scope=profile` needs `?profile=`. Answers 204 with no body. No alias with that key is a 404 `NOT_FOUND`; a scope/profile mismatch is a 400 `INVALID_REQUEST`.

---

## Lateral Discovery

The lateral daemon (`ctxt lateral start`) records what it finds from captured objects through these routes. All three are owner only: another principal gets 403. See `docs/lateral/author-discovery.md` for the flow.

### `POST /lateral/candidates`

Records a discovery outcome. Scope: `write:objects`. CLI: `ctxt lateral candidate add`. Give either `url` (a new candidate) or `refers_to_entity` (an identity already known), not both.

| Field | Meaning |
|---|---|
| `parent_id` | required; the captured object the discovery came from |
| `url` | a new candidate's http(s) URL |
| `candidate_type` | required with `url`, e.g. `x_profile` |
| `title`, `strategy`, `preview`, `scoring` | stored on the candidate |
| `identity_key` | e.g. `x/profile/jack`; one candidate per key |
| `lifecycle` | required with `url`: `{"state": "probationary", "discovered_at": RFC 3339, "expires_at": RFC 3339, "cold_since": null}`; the caller owns the policy, the instance validates and stores it as given |
| `refers_to_entity` | slug of the existing entity; the parent gets one `refers_to_canonical` edge and no candidate is stored |

A new candidate is stored probationary with a `discovered_by` edge to `parent_id`. An identity key that already has a candidate stores nothing new and links the candidate to this parent. The response is 201 for a new candidate or edge, 200 when it already existed:

```json
{"candidate_id": "…", "edge": "discovered_by", "existing": true, "state": "probationary", "discoveries": 2}
```

`state` is the candidate's lifecycle state. `discoveries` is the number of distinct posts that discovered it: the parents holding a `discovered_by` edge to the candidate, counted by the post each parent holds. A post is identified, in order, by the canonical URL the capture stored (the ibr head's `rel=canonical` link, else `og:url`, else the object's source), each resolved against the source and used only when it is an absolute http(s) URL that is not a bare site root on a page that is not the root (a canonical on another host is fine: a short link canonicalizes to its target); by a platform post id (an x.com or twitter.com status under any host alias, www or mobile, `/<handle>/status/<id>` with any path after the id such as `/photo/1`, or `/i/web/status/<id>`; a LinkedIn activity, ugcPost or share id from a `/posts/` slug or a `feed/update` urn, the activity id when a URL names both); else by the URL with the scheme, `www.`/`m.`/`mobile.`, default port, fragment and trailing slash dropped, tracking parameters dropped and the others sorted. Tracking parameters are `utm_*`, `mc_*`, `fbclid`, `gclid`, `igshid`, `trk`, `trackingId` and `rcm` everywhere, plus per host: `s`, `t`, `ref_src` and `ref_url` on x.com and twitter.com; `t` and `si` on youtube.com and youtu.be; `r` on substack.com; `source` and `ref` on medium.com; `original_referer` on linkedin.com. Elsewhere those names are kept: a forum's `t` is its topic id. The same LinkedIn post named by an activity id in one capture and a ugcPost id in another is two posts unless a capture's head canonical names one id. An object with no URL is its own post. So one post captured under two object ids counts once. A parent that was deleted or is discarded does not count; an inbox or raw capture does. Both are facts for the caller's policy; the instance promotes nothing. A `refers_to_entity` answer carries `edge` (and `existing`) only.

Errors, with nothing stored: 400 `INVALID_REQUEST` for a malformed request or lifecycle; 404 `NOT_FOUND` for an unknown parent or entity.

### `GET /lateral/candidates`

Lists candidates, oldest first. Scope: `read:objects`, owner only; a web UI session is the owner reading their own candidates, which is allowed. CLI: `ctxt lateral candidate list`.

| Parameter | Values | Default |
|---|---|---|
| `state` | `probationary`, `promoted` or `expired` | any |
| `min_discoveries` | only candidates with at least this many distinct discoveries | 0 |
| `limit` | most entries | 100, at most 500 |
| `after` | the `next` cursor of a previous call | the start |

A call reads at most 200 candidates of the state asked for (the state is stored where storage filters on it, so promoted and expired candidates are never read when `probationary` is asked for) and returns the cursor to continue with; `next` is empty at the end. A probationary candidate past its `expires_at` is not listed. Discoveries are counted per candidate, one read of its edges and parents each. A malformed `limit` or `min_discoveries`, a negative one, an unknown `state` or an `after` this list did not return is a 400 `INVALID_REQUEST`. The response:

```json
{"data": [{"candidate_id": "…", "identity_key": "x/profile/jack", "state": "probationary", "discoveries": 2}], "next": ""}
```

### `POST /lateral/candidates/{id}/promote`

Promotes a probationary candidate to an entity carrying its identity key (slug from the key, e.g. `x.profile.jack`; namespace the candidate type). Scope: `write:objects`. CLI: `ctxt lateral candidate promote`. No body. 201 for a new entity, 200 when already promoted or an interrupted promotion was finished:

```json
{"entity_slug": "x.profile.jack", "existing": true}
```

Errors: 400 `INVALID_REQUEST` for an object that is not a candidate, one without an identity key or lifecycle state, or one that is not probationary; 404 `NOT_FOUND` for an unknown candidate; 409 `CONFLICT` when the slug is held by another entity or the key by an entity of another slug, with nothing changed.

## Search: Find

### `POST /find`

Full-text, vector or hybrid search, with the diagnostics `ctxt find` prints and, on request, a per-result score breakdown and facet counts. Scope: `read:objects`. REST only; gRPC has no equivalent method.

The full-text leg returns objects holding every word of the query first, then every content word (grammar words set aside), then, when it is the only leg (`fts` mode, or a semantic leg that can't run), any content word. No object is returned for grammar words alone, and `tagged` orders results within each of those steps. A word made of several parts (`QX-7731-A`, `4.2(b)`) keeps them together once the query is relaxed, and a query with quotation marks requires every word. Details: [How full text reads your query](../manual/workflows/search-retrieval.md#how-full-text-reads-your-query).

dpkms embeds the query itself, with the default embedding model's provider as configured on the dpkms host. The client doesn't embed anything. The caller resolves its profile and search strategy and sends the resulting values (ADR-077 §6).

#### Request

```json
{
  "query": "rotating signing keys",
  "mode": "hybrid",
  "limit": 10,
  "profile": "work",
  "filter": {
    "tagged": "+security,rotation",
    "since": "2026-04-01",
    "until": "2026-04-30T23:59:59Z",
    "meta_type": "task",
    "topic": "security",
    "person": "alice-chen",
    "source_type": "slack",
    "mentioned_since": "2026-04-01",
    "mentioned_until": "2026-04-30"
  },
  "search": {
    "rrf_k": 60,
    "fts_weight": 0.5,
    "vector_weight": 0.5,
    "fts_pool": 50,
    "vector_pool": 50,
    "min_score": 0,
    "fallback_to_fts": true,
    "mention_boost_per_mention": 0.05,
    "max_mention_boost": 1.0,
    "direct_backlink_boost": 0.08,
    "hop_backlink_boost": 0.03
  },
  "explain": false,
  "facets": false,
  "history": true
}
```

- `query` is required.
- `mode` is `fts`, `vector` or `hybrid`. It defaults to `hybrid`.
- `limit` defaults to 10.
- `profile` is the caller's focus profile, a lens: it never filters. Both legs and the facet counts cover objects of every profile, and of none, whatever it says; what a caller sees is set by its viewer scope alone (ADR-080). The field is accepted and may be left out.
- `filter` and each of its fields are optional. `tagged` is the tag selection of `GET /objects` (`a,b` any, `+a,+b` all, `+a,b` a required, b optional). Results matching more of the listed tags rank first, then by relevance (when full text answers alone, how fully a result matches the query comes before both): a tier, not a score bonus, so `min_score` and `score_breakdown.total` are unchanged; the count is `score_breakdown.tags_matched`. `since` and `until` bound `created_at` (RFC 3339 or `YYYY-MM-DD`, midnight UTC). `mentioned_since` and `mentioned_until` are dates (`YYYY-MM-DD`), compared with an object's `dates_mentioned`.
- In `search`, any knob you leave out takes the built-in default shown above, which is also ctxt's config default. `rrf_k` and the pools must be positive. The weights, `min_score` and the boosts must not be negative. `min_score` applies to hybrid results. With no vector leg, a partial full-text match is also dropped when `min_score` drops a fuller one.
- `explain` applies to `hybrid` mode only. Other modes ignore it.
- `facets` counts metadata types over every object `filter` matches, whatever the `limit`, and, for the owner, stances (`stance_facets`).
- `history` defaults to `true`: the search is recorded in the caller's search history. `false` runs it without recording. It must be a JSON boolean; a string or `null` gets 400. A search run without recording answers with the header `X-Search-History: off`; treat a successful response without it as recorded. `ctxt find --no-history` sends `false`.
- An unknown field gets 400, so a misspelled knob never silently falls back to its default.

#### Response

```json
{
  "query": "rotating signing keys",
  "mode": "hybrid",
  "objects": [{"id": "o_123", "type": "text", "metadata": {"rrf_score": 0.0164}}],
  "total": 1,
  "diagnostics": {
    "candidate_count": 3,
    "below_threshold_count": 0,
    "threshold": 0,
    "staleness_warning": {"count": 1, "reason": "1 objects in this result set are pending pipeline upgrade — run 'ctxt upgrade plan' to see what's affected"},
    "semantic": {"status": "ok", "model_id": "arctic"}
  },
  "explain": [
    {
      "id": "o_123",
      "score_breakdown": {"fts": 0.0082, "vector": 0.0082, "mention_boost": 0, "graph_relevance": 0, "word_overlap": 0, "total": 0.0164},
      "document_view": {"title": "Key rotation runbook"}
    }
  ],
  "facets": {"task": 1, "(none)": 2}
}
```

- `objects` lists the results, best first. It is `[]`, never `null`, when nothing matched. In hybrid mode without `explain`, each object's `metadata.rrf_score` is its total score. In vector mode, `metadata.score` is its similarity.
- `diagnostics` is zero-valued, with no `semantic` block, in `fts` mode:
  - `candidate_count` counts the objects either leg returned before the threshold.
  - `below_threshold_count`, `top_below_threshold_score` and `threshold` describe the candidates `min_score` dropped. When there are no results but `below_threshold_count` is positive, everything that matched fell below the threshold.
  - `staleness_warning` appears when hybrid candidates are pending a pipeline upgrade.
  - `semantic.status` is `ok`, `no_default_model`, `provider_error`, `dimension_mismatch`, `index_missing` or `low_coverage`. Any status except `ok` comes with a `detail` and a one-line `notice`, and means the results are full-text only.
- `explain` has one entry per object, in the same order. It is present only for `hybrid` with `explain: true`.
- `facets` maps metadata type to count, with `(none)` for objects without one. It is present only when requested.
- `stance_facets` maps every stance to the number of matching objects holding it (see [Stance and version](#stance-and-version)). Present only when facets were requested and the caller is the owner.

#### Errors

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_REQUEST` | The body isn't valid JSON, has an unknown field, lacks `query`, or has a bad `mode`, date, knob or `history` |
| 401 | `UNAUTHORIZED` | The token is missing or invalid (protected and public instances) |
| 403 | `INSUFFICIENT_SCOPE` | The token lacks `read:objects` |
| 422 | `SEMANTIC_UNAVAILABLE` | The request sets `fallback_to_fts: false` and the semantic leg can't run. `details.status` gives the reason, and `details.model_id` the model when there is one |

With `fallback_to_fts` on (the default), a semantic leg that can't run, for example because the embedding provider is down, doesn't fail the search. Vector and hybrid modes answer full-text only and report the reason in `diagnostics.semantic`.

The MCP `search` tool runs this search for agents; see [MCP agents](../manual/workflows/mcp-agents.md).

### `POST /related`

Objects related to a capture in progress, and whether the caller has captured the page before. Scope: `read:objects`. REST only; gRPC has no equivalent method.

The draft travels in the JSON body, never in the query string: a query string lands in server and proxy access logs. dpkms reads the draft to answer and drops it. It does not store it, log it or record it in the search history.

The similar-content leg sends the draft's title and content to the default embedding model's provider. Before that, the server redacts secret shapes from them with the same rules suggest uses (see Model egress under [Suggestions](#suggestions)), whatever the client already redacted. It then sends the start of the redacted text, up to 2,000 characters. That embedder follows the gate described under [Embedder egress](#suggestions):

- Only the owner's drafts are embedded. A restricted caller's draft reaches no embedder.
- A local embedder is used by default.
- A hosted embedder is used only when `providers.suggest.allow_hosted` is `true` (default `false`).

The server enforces only this gate: the owner's key and the operator's flag. It cannot see whether the user opted in to a hosted embedder; asking is the client's job. A request can refuse a hosted embedder for itself with `no_hosted_embedding` (see Request). The CLI sets it unless run with `--allow-hosted`; any other client holding the owner's key, such as a script, sends owner drafts to a hosted embedder whenever the flag is on.

When the gate allows no embedder, the similar-content leg is skipped. The same-source and shared-mention legs still answer, and the request does not fail. A suggest answer's `embedding` field tells a client in advance which embedder, if any, a draft would reach.

#### Request

```json
{
  "url": "https://example.com/articles/orbital",
  "title": "Orbital mechanics primer",
  "content": "Draft text…",
  "mentions": ["@person.ada", "ctxt://entity/org/acme"],
  "profile": "work",
  "limit": 5
}
```

- `url` is required. Send it normalized as it will be stored in the capture's `source`: it is matched exactly.
- `title` and `content` are optional; the similar-content leg reads them.
- `mentions` are the draft's entities, `@namespace.slug` or `ctxt://entity/<namespace>/<slug>`, at most 50. Ones that don't parse are skipped.
- `profile` is the caller's focus profile, a lens as on `POST /find`: it never filters.
- `limit` is 1 to 20. It defaults to 5; `0` counts as absent.
- `no_hosted_embedding` is optional, default `false`. When `true` and the gate would send the draft to a hosted embedder, the server sends it to none: the similar-content leg is skipped as for a draft without title or content, and `embedding` still reports `hosted`. A local embedder is not affected. A client that has no user opt-in for a hosted embedder sets it on every request, so a server that switched to a hosted embedder after the client last asked still embeds nothing.
- An unknown field, or any query parameter, is a 400.

#### Response

```json
{
  "data": [
    {"object_id": "o_9", "title": "Orbital mechanics primer", "type": "article", "created_at": "2026-11-02T09:00:00Z", "reason": "same_source", "stance": "lean-agree"},
    {"object_id": "o_4", "title": "Notes with Ada", "type": "note", "created_at": "2026-10-28T14:10:00Z", "reason": "shared_mention", "stance": null},
    {"object_id": "o_7", "title": "Transfer orbits", "type": "note", "created_at": "2026-09-01T08:00:00Z", "reason": "similar", "stance": "disagree"}
  ],
  "seen_before": {"object_id": "o_9", "captured_at": "2026-11-02T09:00:00Z", "count": 2},
  "embedding": "local"
}
```

- `data` lists at most `limit` rows. It is `[]`, never `null`, when nothing is related. Each object appears once, under the first reason that finds it, in this order:
  1. `same_source`: objects whose `source` equals `url`, newest first.
  2. `shared_mention`: objects that mention any of `mentions`, newest first.
  3. `similar`: the closest objects under the default embedding model. These rows are left out, and the request does not fail, when there is no usable model or the gate allows no embedder for this caller.
- `title` is the object's metadata title, else its first summary, else `""`.
- `stance` is the owner's own stance on the object, one of `agree`, `lean-agree`, `neutral`, `lean-disagree` or `disagree`, and `null` when there is none. Only the owner's rows have the key. A restricted caller's rows have no `stance` key at all, not even `null` (ADR-092 rule 17). The stance comes with the rows, so a client needs no extra request per row to draw a stance bar.
- `seen_before` names the newest object whose `source` equals `url`, when it was created and how many such objects there are, whatever `limit` says. It is `null` when there are none.
- `embedding` is `none`, `local` or `hosted`: the server's embedder for this caller's draft content, the same value a suggest answer's `embedding` reports (see Embedder egress). It is `none` only when the gate allows no embedder. It does not say whether this request embedded anything: a draft with no title or content, a hosted embedder refused with `no_hosted_embedding`, or the first two legs filling `limit` embed nothing and still name the embedder. A failed embed names it too. A client that stops sending title and content after reading `hosted` keeps reading `hosted`.

Every row and `seen_before` cover only the objects the caller's viewer sees (ADR-080). Rows never carry another owner's stance.

**Command.** `ctxt related --draft --url U [--title-file F] (--content-file F | --stdin) [--mention @ns.slug ...] [--limit N] [--allow-hosted]`; `--format json` prints the answer as served. `--draft` and an object id are exclusive (exit 2). The title and text come only from a file or stdin; `--url-file F` keeps the URL out of shell history. Without `--allow-hosted` the body carries `no_hosted_embedding: true` and stderr says `hosted models not allowed for this command (pass --allow-hosted)`. With it the field is left out, and before the draft is sent the CLI calls `GET /suggest/tags` with a fixed one-letter `q` (never any of the user's text) and prints the `model` and `embedding` it answers to stderr.

#### Errors

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_PARAM` | The request has a query string |
| 400 | `INVALID_REQUEST` | The body isn't valid JSON, has an unknown field, lacks `url`, or has a `limit` outside 1 to 20 or more than 50 `mentions` |
| 401 | `UNAUTHORIZED` | The token is missing or invalid (protected and public instances) |
| 403 | `INSUFFICIENT_SCOPE` | The token lacks `read:objects` |
| 413 | `PAYLOAD_TOO_LARGE` | The body is over 576 KiB |
| 500 | `INTERNAL_ERROR` | Anything else |

### `GET /search/graph`

Served by dpkms at `/api/v1/search/graph`. Returns the hybrid search trace as a graph: every candidate the search scored (returned, cut by `limit`, cut by `min_score`) with its scores, the entities those candidates mention, and the links between them. It is the document `ctxt find "<q>" --graph --format json` prints, built by the same pipeline; see the [search graph workflow](../manual/workflows/search-graph.md) for how to read it.

The web UI draws it at `/ui/searchgraph/?q=<query>`: the page forwards its own query string to this endpoint, so every parameter below works there too. See [Open it in the web UI](../manual/workflows/search-graph.md#open-it-in-the-web-ui).

```
GET /api/v1/search/graph?q=signup+friction&profile=work&max_nodes=100&similar=true
```

`200`, `Content-Type: application/json`. The body is the bare [JGF v2.1](https://jsongraphformat.info/) single-graph document, **not** the `{data, total}` envelope:

```json
{
  "graph": {
    "id": "search-graph",
    "type": "ctxt.search-graph",
    "label": "signup friction",
    "directed": true,
    "metadata": {
      "vocabulary": "ctxt.search-graph/v1",
      "mode": "hybrid",
      "semantic_status": "ok",
      "limit": 10,
      "counts": { "candidates": 12, "returned": 10, "nodes": 19, "edges": 41, "entities": 6, "...": "..." },
      "truncated": false,
      "caps": { "max_nodes": 100, "max_edges": 1500 },
      "...": "..."
    },
    "nodes": {
      "query": { "label": "signup friction", "metadata": { "kind": "query" } },
      "obj:6a8cf2a4-…": { "label": "Signup funnel review", "metadata": { "kind": "object", "stage": "returned", "rank": 1, "...": "..." } },
      "ent:ux.signup": { "label": "Signup", "metadata": { "kind": "entity", "slug": "ux.signup", "mention_count": 3 } }
    },
    "edges": [
      { "source": "query", "target": "obj:6a8cf2a4-…", "relation": "matched", "directed": true, "metadata": { "derivation": "derived", "weight": 0.0164 } }
    ]
  }
}
```

Keys and relations are defined by the `ctxt.search-graph/v1` vocabulary ([workflow key table](../manual/workflows/search-graph.md#useful-keys)). Every string, labels included, is untrusted text: escape it before rendering as HTML.

#### Parameters

| Param | Default | Meaning |
|---|---|---|
| `q` (required) | — | free-text query |
| `profile` | none | the caller's focus profile, a lens: it never narrows the objects |
| `limit` | `10` | results the search returns; candidates past it stay in the graph as `cut_limit` |
| `min_score` | `0` | results scoring below it stay in the graph as `cut_threshold` |
| `tagged`, `since`, `until`, `meta_type`, `topic`, `person`, `source_type`, `mentioned_since`, `mentioned_until` | none | the filters of `POST /find`; `mentioned_since` and `mentioned_until` are `YYYY-MM-DD` |
| `max_nodes` | `250` | node cap, query node included; `1`–`1000` |
| `max_edges` | `1500` | edge cap; `1`–`10000` |
| `similar` | `false` | add `similar` edges from stored embeddings of the default model |
| `similar_threshold` | `0.8` | minimum cosine for a `similar` edge, in `(0,1]`; only with `similar=true` |

Defaults are `ctxt find --graph`'s; every other search setting takes `POST /find`'s built-in default. There is no `mode` or `offset`: the graph is always the full hybrid trace. Caps outside their range are refused, not clamped. Objects are also bounded by the search's candidate pools (`search.candidate_pool`, 50 full-text + 50 vector by default), so the node cap mostly limits entities. When a cap drops nodes or edges, `metadata.truncated` is `true`.

#### Entities and profiles

- **Entities follow the entity entitlements.** On an instance with inbound entitlements, an entity whose namespace the caller is not entitled to is left out entirely: no node, no `mentions` edge, no share of a `co_mention` weight, not in `counts.entities` or any `mention_count`. The document reads as if the entity were never mentioned. An entity without a stored record is left out too. The check is the unmetered one `GET /entities` filters with. On a private instance every entity is shown.
- **Objects follow `profile`.** `profile` is chosen by the caller, not an access control.
- Like search, the graph is not metered.

#### When semantic search can't run

Not an error: `200` with a full-text-only graph. `metadata.mode` is `fts_only` (no default embedding model) or `fts_fallback` (the vector leg failed), `metadata.semantic_status` names the reason and `metadata.vector_error` explains a failure. There are no `similar` edges without `metadata.vector_model`.

#### Errors

Errors use the standard envelope.

| Case | Response |
|---|---|
| `q` missing; `mode` or `offset` given; malformed number, boolean or date; negative `limit` or `min_score` | `400 INVALID_REQUEST` |
| `max_nodes` or `max_edges` outside its range; `similar_threshold` outside `(0,1]` or without `similar=true` | `400 INVALID_REQUEST` |
| `similar=true` on a store that cannot read embeddings by id | `400 INVALID_REQUEST` |

---

## Inbox

Captured content parked for a decision (`status: inbox`) before any pipeline runs. REST only; gRPC has no inbox methods.

| Route | Scope | Does |
|---|---|---|
| `POST /inbox` | `write:inbox` | Captures content as an inbox item. Body: `content` (required), `type`, `source`, `inbox_note`, `hints`, `mentions`, `profile`, `stance`, `expires_at`, `expiry_scope`, `encrypt`, `encrypt_scope`. Returns 201 and the stored object. `stance` is one of `agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree` (see [Stance and version](#stance-and-version)); another value is 400 `INVALID_REQUEST`, naming the allowed set |
| `GET /inbox` | `read:inbox` | Lists inbox items |
| `GET /inbox/queue` | `read:inbox` | Lists the processing queue: pending, running and failed jobs, and raw objects |
| `POST /inbox/{id}/triage` | `process:inbox` | Makes the inbox item `active` and enqueues it. Body `{"pipeline": "<name>"}` is optional. Returns `{"job_id": "…"}` |
| `POST /inbox/{id}/discard` | `process:inbox` | Marks the inbox item `discarded`. Returns 204 |
| `POST /inbox/clear` | `process:inbox` | Discards every inbox item |

`process:inbox` is in the `admin` bundle only. A `writer` token captures but gets 403 `INSUFFICIENT_SCOPE` on triage, discard and clear. Triage and discard act only on an inbox item: an object with `status: inbox`, the set `GET /inbox` lists. Any other ID answers 404 `NOT_FOUND` (`no inbox item <id>`) and changes nothing: an unknown ID, or an object that is `active`, `discarded` or `raw` (already triaged, discarded or still in the pipeline). The status check and the change are one write, so two concurrent triages of the same item enqueue one job; the other gets 404.

### `POST /inbox`

```json
{ "content": "read later", "source": "https://example.com/a", "inbox_note": "for the kickoff", "idempotency_key": "<client-generated uuid>" }
```

Answers `201` with the stored knowledge object (`status: inbox`). `content` is required; `type`, `source`, `inbox_note`, `hints`, `mentions`, `profile`, `expires_at`, `expiry_scope`, `encrypt` and `encrypt_scope` are optional.

- `idempotency_key` (optional): one client-generated key per logical note (a UUID minted once, reused on retry), at most 512 bytes (over it: `400 INVALID_REQUEST`). It works as on the capture bodies. A replay carrying a key the same principal already used answers `201` with the note the first post stored, as `GET /objects/{id}` answers it to that caller now (the owner sees it as stored, triaged or discarded since included; a restricted caller sees it rendered through its current grants), whatever the replayed body holds, and stores nothing. A `stance` on a replay is still checked first (another value: `400 INVALID_REQUEST`; from a restricted principal: `403 OWNER_ONLY_FIELD`), but a valid one is not applied: the note keeps its stance and no history entry is added. Change it with `PATCH /objects/{id}`. Keys are scoped to the submitting principal, owner and restricted alike. Another principal's use of the same key is never matched or revealed; its post stores a note of its own. A restricted caller with no resolved principal gets no replay dedupe: each post stores. Keys share one namespace per principal with the capture and analyze submissions: a key the principal already spent on one of those answers `409 CONFLICT` and stores nothing. A note the caller cannot read answers the same `409 CONFLICT`, with nothing of the note and no reason: deleted, moved outside the caller's grants, grant revoked, or still in the inbox, which no restricted caller reads (a restricted caller's replay of an untriaged note answers `409`, never a second note). The key is listed on the job record: never put user data in it. A keyed note is recorded as a `completed` job of type `inbox` whose `result_id` is the note.

### `GET /inbox`

Query parameters: `limit` (default 20), `offset`, and `before` / `after` (RFC 3339) bounding the creation time.

```json
{ "items": [ { "id": "4a3b1c2d-…", "type": "text", "status": "inbox", "inbox_note": "read later", "created_at": "2026-04-10T09:00:00Z" } ], "total": 1 }
```

`items` are knowledge objects, as `GET /objects/{id}` returns them.

### `GET /inbox/queue`

| Parameter | Meaning |
|---|---|
| `pending` | `true` includes pending and running jobs |
| `failed` | `true` includes failed jobs |
| `raw` | `true` includes raw (unenriched) objects |
| `limit` | Page size, at least 1; default 50 |
| `offset` | Items to skip in the combined list; default 0 |

With none of `pending`, `failed` and `raw` set to `true`, all three categories are listed. Each parameter takes exactly one value. An unknown, repeated, empty or malformed parameter, or a boolean other than `true` / `false`, gets 400 `INVALID_PARAM` with `details.param` naming it.

```json
{
  "items": [
    { "id": "job-7f…", "kind": "job", "status": "failed", "type": "url", "source": "https://example.com", "pipeline": "url.generic", "created_at": "2026-04-12T09:00:00Z", "error": "fetch: 503" },
    { "id": "obj-1c…", "kind": "object", "status": "raw", "type": "note", "source": "", "pipeline": "", "created_at": "2026-04-11T09:00:00Z" }
  ],
  "total": 2
}
```

- `kind` is `job` (the `id` is a job ID) or `object` (an object ID).
- `status` is the job status (`pending`, `running`, `failed`) or `raw`.
- `error` is present on failed jobs only.
- `items` is `[]`, never `null`, when the queue is empty.

### `POST /inbox/clear`

Discards every item with `status: inbox`, however many there are. Objects in any other status are untouched. No body.

```json
{ "cleared": 2 }
```

`cleared` is 0 when the inbox was already empty.

---

## Focus Profiles

The instance holds its focus profile definitions in its own config file (ADR-077 §6,
ADR-093). Every profile route is owner-only: any other principal gets `403 NOT_SHARED`,
whatever its scopes.

### `GET /profiles`

The instance's profiles, sorted by slug, as a JSON array (`[]` when none). Scope:
`read:objects`. Command: `ctxt profile list`, `ctxt profile view`.

```json
[
  {
    "slug": "research",
    "description": "Research notes",
    "tags": ["papers"],
    "default": true,
    "mention_namespaces": [],
    "rerank_boosts": {},
    "search_strategy": {"mode": "", "rrf": {"k": 0, "fts_weight": 0, "vector_weight": 0}, "candidate_pool": {"fts": 0, "vector": 0}, "min_score": 0},
    "schema": {"version": 0, "entity_types": [], "topic_vocabulary": [], "classification_rules": []},
    "etag": "57ec6beda6ca47c1636c3c08cc520221"
  }
]
```

`etag` is the row's version: a hash of the row, changed by any change to it. A write sends
it back as `If-Match`.

### Profile writes

`POST /profiles`, `PATCH /profiles/{slug}` and `DELETE /profiles/{slug}` write the
instance's own config file and reload it at once. Scope: `admin:profiles`, which only the
`admin` role holds (so the owner does); no capture key, `writer` key or browser session
holds it. Commands: `ctxt profile create`, `ctxt profile edit`, `ctxt profile rm`.

Only `name` (create only), `description`, `tags` and `default` are writable. The body is
decoded strictly: any other key (boosts, search strategy, schema, mention namespaces,
endpoints, providers, credentials, or `name` on a patch) is `400 INVALID_REQUEST` and
nothing is written. A tag is one typed tag (a leading `#` dropped, a hyphen or underscore
joining words stored as a space, repeats dropped; a blank tag, one holding a space, a
comma, a control, bidirectional or invisible character, or more than 100 tags are `400`);
a description holding a control character, a line break included, is `400`. A `{slug}`
holding `:` (`acme:writer`) may be sent as is or percent-encoded.

#### `POST /profiles`

```json
{"name": "research", "description": "Research notes", "tags": ["papers"], "default": true}
```

`201` with the new row (as `GET /profiles` serves it), its version in `ETag` (quoted) and
`Location: /api/v1/profiles/<slug>`. Without `description` the instance writes the
placeholder `Profile for <name>`. `default: true` makes it the instance default and drops
the mark from every other profile in the file. A name breaking the profile name rule is
`400`; a name the instance defines in any config file is `409 PROFILE_EXISTS`.

#### `PATCH /profiles/{slug}`

```json
{"description": "Research", "tags": ["papers", "reading"], "default": false}
```

Each key given replaces that field; every other key of the definition stays as written.
`tags` replaces the whole set; `""` and `[]` remove the description and the tags. An empty
body is `400`. `200` with the row and its new version in `ETag`.

With `If-Match: "<etag>"` the patch applies only to that version: a profile that changed
since is `412 PRECONDITION_FAILED` with the current version in `details.etag` and in `ETag`,
and nothing is written. Without `If-Match` (or with `*`) it applies to the current version.
`ctxt profile edit` always sends the version it read.

#### `DELETE /profiles/{slug}`

A delete is two calls; the instance holds the confirm step. Sent without `If-Match` (or
with `*`) it deletes nothing and answers `428 CONFIRM_REQUIRED`:

```json
{"error": {"code": "CONFIRM_REQUIRED", "message": "deleting a profile needs a confirm step: send the delete again with the confirm token as If-Match", "details": {"confirm_token": "<etag>"}}}
```

`details.confirm_token` (also in `ETag`) is the profile's current version. Sent again with
`If-Match: "<confirm_token>"` the profile is removed: `204`, no body. A token for an older
version (the profile changed in between) is `412 PRECONDITION_FAILED`. Removing the
default leaves the instance with no default unless one profile remains.

#### Refusals

| Status | Code | When |
|---|---|---|
| `400` | `INVALID_REQUEST` | a key outside the writable fields, a name, tag or description the rules refuse, an empty patch |
| `403` | `INSUFFICIENT_SCOPE` | the key lacks `admin:profiles` (`details.required_scope`) |
| `403` | `NOT_SHARED` | the caller is not the owner |
| `404` | `NOT_FOUND` | the instance defines no such profile |
| `409` | `PROFILE_EXISTS` | create of a name the instance defines |
| `409` | `PROFILE_NOT_IN_LAYER` | the profile is defined by another config file of the instance (only the instance's own file, `--config`, else `CTXT_CONFIG`, else the user config file, is written) |
| `409` | `DEFAULT_OVERRULED` | another config source sets the default, so the write would not take effect |
| `409` | `RELOAD_REFUSED` | the instance refused to reload the change; its config file was put back byte for byte |
| `412` | `PRECONDITION_FAILED` | `If-Match` names another version (`details.etag`) |
| `428` | `CONFIRM_REQUIRED` | a delete without a version (`details.confirm_token`) |
| `503` | `CONFIG_NOT_WRITABLE` | the instance cannot write its config file (owner, permissions, a read-only mount) or holds its config fixed; nothing written |

Messages are fixed text and never quote a path or a value from the config file. The aps
profile event subscriber writes through the same writer and lock, so its writes and these
never interleave.

---

## Composition

### `POST /compose`

Generate compositions (briefs, plans, summaries, drafts) from knowledge objects.

#### Request

```json
{
  "type": "brief",
  "profile": "founder",
  "filters": {
    "mention": ["@ui.best-practice"],
    "tag": ["ux.signup"],
    "since": "2025-01-01T00:00:00Z"
  },
  "options": {
    "format": "markdown",
    "includeLinks": true
  }
}
```

#### Response

```json
{
  "id": "comp_xyz",
  "type": "brief",
  "content": "# Executive Brief\n\n...",
  "metadata": {
    "objectsUsed": 15,
    "generatedAt": "2025-01-26T12:00:00Z"
  }
}
```

---

## Entities & Mentions

Every entity read needs `read:objects`. On a non-private instance the inbound entitlement gate applies to every principal except the instance owner, principals holding the `admin` role included. Listings drop entities outside the principal's granted namespaces. A read of one entity is refused with 403 `ENTITLEMENT_REQUIRED` outside them. A metered read past the principal's quota is a 429 `QUOTA_EXHAUSTED`. The owner is neither gated nor metered.

Search and resolve are REST only. gRPC `EntityService` has `ListEntities`, `GetEntity` and `GetEntityBacklinks`, with no query field and no resolve method; ctxt uses REST.

### `GET /entities`

Lists entities by slug, one page at a time. With `q`, only the entities whose slug, title or any alias contains `q` are listed. The match ignores ASCII case, and `%` and `_` match literally. Unmetered.

| Parameter | Matches | Default |
|---|---|---|
| `q` | substring of the slug, title or an alias | every entity |
| `namespace` | the entity's namespace, exactly | every namespace |
| `limit` | page size; applied after `q` | `20` |
| `offset` | entities to skip | `0` |

```json
{"data": [{"slug": "ui.checkout-flow", "title": "Checkout Flow", "namespace": "ui", "created_at": "2026-01-10T09:00:00Z", "updated_at": "2026-01-10T09:00:00Z"}]}
```

No match returns `{"data": []}`.

### `GET /entities/resolve?mention=`

Returns the entity a mention names: the entity whose slug equals `mention`, else the one carrying `mention` as an alias. Both comparisons are exact, and a leading `@` is part of the mention. The read is metered as an `entity_resolve`, like `GET /entities/{slug}`. The body is the entity object that `GET /entities/{slug}` returns.

The static path takes precedence over `/entities/{slug}`, so an entity whose slug is `resolve` is read with `?mention=resolve`.

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_PARAM` | `mention` is missing or empty |
| 403 | `ENTITLEMENT_REQUIRED` | The entity's namespace is outside the principal's grant |
| 404 | `NOT_FOUND` | No slug or alias equals `mention` |
| 429 | `QUOTA_EXHAUSTED` | The principal's `entity_resolve` quota is spent |

### `GET /entities/{slug}`

Returns one entity by exact slug, with its aliases, description and provenance (`content_status`, `version_hash`, `registry_url`). Metered as an `entity_resolve`. An unknown slug is a 404 `NOT_FOUND`.

### `GET /entities/{slug}/backlinks`

Lists the objects that mention the entity: `{"data": [...objects]}`. The gate check is unmetered. An unknown slug returns `{"data": []}` to an ungated caller and a 404 to a gated one.

### `GET /entities/{slug}/stance`

The stance spread of the entity: how the owner's active objects that mention it divide by stance. Scope: `read:objects`. The slug resolves as for `GET /entities/{slug}` (the stored slug, else its mention form, `@namespace.name`).

```json
{
  "total": 6,
  "by_stance": {"agree": 2, "lean-agree": 1, "neutral": 1, "lean-disagree": 0, "disagree": 1, "none": 1}
}
```

Every stance is named, `0` when no object holds it; `none` counts the objects without a stance, and `total` sums them all. `?profile=<name>` narrows the count to that profile's objects. `?history=` takes `true`, `false`, `1` or `0`, as on `GET /search`; any other value is 400 `INVALID_PARAM`.

The read records no search history, whatever `history` says, and a 200 always carries `X-Search-History: off`. A client that turns lookups off when a response lacks the header (as after a history probe on `GET /search`) can rely on it here.

The command is `ctxt entity stance <slug>` (`--profile P` sets `profile`); `--format json` prints the body above. A restricted principal exits 5 and an unknown entity exits 3.

The objects counted are those `GET /search?q=mention=="ctxt://entity/<slug>"` matches, so `total` equals that search's `total`, and each stance's count equals the `total` of the same search with `;stance=in=(<stance>)` added.

The stance is owner-private, so the spread counts only the owner's own objects. A restricted principal gets `403 OWNER_ONLY_FIELD` (`details.field` is `stance`) and no counts, whatever the entity, one it sees, one it does not, or none. Not metered.

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_PARAM` | `history` is not a boolean |
| 403 | `OWNER_ONLY_FIELD` | A restricted principal; nothing is counted |
| 404 | `NOT_FOUND` | The owner names an entity the store does not hold |
| 500 | `INTERNAL_ERROR` | Anything else |

### Registry approval queue

Entities an `untrusted` registry serves are not written by sync; they wait here. `sandboxed` registries' entities are blocked, never queued. Every route needs `sync:registries`, which only `admin` holds: listing too, since the payloads are unreviewed content from registries the instance does not trust. `reader` and `writer` tokens get 403 `INSUFFICIENT_SCOPE`.

| Route | Does |
|---|---|
| `GET /entities/registry-pending` | Lists the queue; `?registry=<name>` keeps one registry's: `{"pending": [...], "total": N}` |
| `POST /entities/registry-pending/approve` | Writes the selected entities as a trusted sync would (the registry's `sync_mode`), with metadata `provenance: "approved from <registry>"` on full writes, and drops them from the queue: `{"approved": [...], "total": N}` |
| `POST /entities/registry-pending/reject` | Drops the selected entities unwritten: `{"rejected": [...], "total": N}` |

A queued entity: `id`, `registry`, `registry_url`, `slug`, `namespace`, `title`, `version` (the `version_hash`, or `sha256:<hex>` of the content when the registry serves none), `entity` (the payload), `signature_status` (`verified` or `unsigned`), `first_seen_at`, `last_seen_at`. The ID is stable for a registry, slug and version.

Approve and reject take `{"ids": ["..."]}`; approve also takes `{"all": true, "registry": "<name>"}`. Unknown fields are rejected.

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_REQUEST` | Bad JSON; no IDs and no `all`; `all` without `registry`; IDs together with `all` |
| 404 | `NOT_FOUND` | An ID is not queued; nothing is written or dropped |
| 409 | `REGISTRY_SANDBOXED` | Approve of an entity whose registry is now `sandboxed`; nothing is written |

---

## Entity Pages, Topic Index and Stats

REST only; gRPC has none of these methods.

| Route | Scope | Does |
|---|---|---|
| `GET /pages` | `read:objects` | Lists entity pages (objects of type `entity_page`), newest first |
| `GET /pages/{slug}` | `read:objects` | Returns the entity page of one entity slug |
| `POST /pages/{slug}/refresh` | `write:objects` | Recompiles the page from its current sources, stores it and returns it |
| `GET /topic-index` | `read:objects` | Returns the stored topic index |
| `GET /topic-index/{topic}` | `read:objects` | Returns the entries of one topic |
| `POST /topic-index` | `write:objects` | Rebuilds the topic index from every object |
| `GET /stats` | `read:objects` | Counts objects, jobs, entities, feeds, reminders and resurfacing candidates |

A browser session may make the reads; refresh and rebuild need a `writer` or `admin` token. A `reader` token gets 403 `INSUFFICIENT_SCOPE` on both.

### `GET /pages`

Query parameter: `limit`, at least 1, default 50. An unknown, repeated or malformed parameter gets 400 `INVALID_PARAM`.

```json
{"data": [{"id": "p-alice-0001", "type": "entity_page", "raw_content": "# person.alice …", "metadata": {"entity_page": {"entity_slug": "person.alice", "source_ids": ["s-1", "s-2"], "revision_count": 2, "revision_log": []}}, "updated_at": "2026-10-01T09:00:00Z"}]}
```

Items are knowledge objects, as `GET /objects/{id}` returns them; `metadata.entity_page` names the entity and its sources. `data` is `[]` when there is no page.

### `GET /pages/{slug}` and `POST /pages/{slug}/refresh`

Both return the page object. A slug without a page is a 404 `NOT_FOUND`. The slug is the page's stored `entity_slug`, or a short form of it: `ctxt://entity/concept/ai` is also addressed as `concept/ai`, `concept.ai` or `.ai`. A slug containing `/` or `:` is percent-encoded as one path segment (`ctxt:%2F%2Fentity%2Fconcept%2Fai`) and decoded once. Refresh takes no body; it recompiles `raw_content` from the page's `source_ids` and leaves the revision log as it is.

### `GET /topic-index` and `GET /topic-index/{topic}`

The index groups object summaries by the topics of `enrichment.structured_metadata`:

```json
{"categories": [{"topic": "go", "entries": [{"object_id": "s-1", "summary": "Alice ships Go"}]}], "object_ids": ["s-1"], "generated_at": "2026-10-01T09:00:00Z"}
```

`GET /topic-index/{topic}` returns `{"data": [...entries]}` of the first category whose name starts with `topic`, ignoring case, and `{"data": []}` when none does. Before the first rebuild both reads are a 404 `NOT_FOUND`.

### `POST /topic-index`

Rebuilds the index from every object and stores it. No body. Returns `{"id": "<index object ID>"}`.

### `GET /stats`

Query parameter: `profile` scopes the resurfacing count to one focus profile; without it every profile counts.

```json
{
  "knowledge_objects": 3,
  "objects_by_type": {"article": 1, "entity_page": 1, "note": 1},
  "jobs": {"total": 3, "pending": 1, "running": 0, "completed": 2, "failed": 0, "replays": 0},
  "entities": 1,
  "feeds": 2,
  "feeds_active": 1,
  "reminders_pending": 1,
  "resurfacing_candidates": 2
}
```

- `knowledge_objects` counts every object, whatever its status.
- `jobs.replays` sums `replay_count` over every job: the replays of an `idempotency_key` that re-ran a failed job. A restricted principal gets `0`, like the other job counts.
- `entities` counts only the entities the principal may list: the inbound entitlement gate applies as it does to `GET /entities`.
- `resurfacing_candidates` counts entries neither surfaced nor dismissed. It is `null` on a storage backend without a resurfacing queue (Postgres, for now): unknown, not zero.

---

## Registries

### `GET /registries`

List configured registries.

### `GET /registries/{id}`

Get registry details and capabilities.

---

## Suggestions

Tags and mentions to offer while a capture is being written: chips when a capture form opens, and the `#`/`@` autocomplete while typing. Both endpoints answer the same shape. Existing values come first: tags in use (and the profile's vocabulary) and entities the viewer may list. A value nothing existing fits is offered only when a model proposed it, flagged `existing: false`.

The request content is read to rank and is then dropped: it is not stored, logged or queued, and no object or job is created. The `GET` token `q` is also left out of the access-log digest; it does travel in the URL, so a reverse proxy in front of the server may log it.

**Model egress.** A `POST` may send part of the draft to the `providers.llm` model, the one ingest tags with:

- With `providers.llm.backend` unset or `auto`, that model is Ollama at `providers.llm.endpoint` (default `http://localhost:11434`). The endpoint may be another machine.
- A local backend is asked by default. Local means loopback, the private network, or a host listed in `providers.local_hosts`.
- A hosted backend is asked only when `providers.suggest.allow_hosted` is `true` (default `false`). Hosted means `openai`, `anthropic`, or an `ollama` or `openai-compatible` endpoint that is not local. Without the flag, a hosted backend gives existing values only.
- Only the owner's requests reach the model. A restricted viewer (a shared principal or its keys) gets existing values only.
- Before any model call, the server redacts secret shapes from the title and content. It uses the bundled source-redaction rules: AWS key shapes, GitHub tokens, `sk-` API keys, bearer tokens, US SSNs and card numbers. Clients redact as well.
- What is sent is the title, a blank line, then the content. The URL is never sent. The tag call sends the first 1,000 bytes of that text, and only when the text is at least 100 bytes long. The mention call sends the first 2,000 bytes, and only when the text is at least 50 bytes long. Each cut falls on a UTF-8 character boundary. Each call also carries a fixed instruction.
- Each request makes at most one model call. A call is cut off after 1 second, and a model that fails or is cut off is treated as no model. A call that is cut off has still sent its text.

- A request can refuse a hosted model for itself with `no_hosted_model` (see the `POST` fields). The server then sends the draft to no hosted model, whatever the flag says; a local model is still asked.

Without a model (`providers.llm.backend: stub`, a backend that cannot run, or none of the above allowing a call) only existing values are offered; it is never an error. Every answer carries `model`, but it means different things on the two methods (see Response). A `POST` answer names the model the draft was sent to. A `GET` answer names the model a `POST` from the same caller would use, so a client can disclose it before sending any draft.

**Embedder egress.** Related objects and seen-before checks for a draft embed its content with the default embedding model (`ctxt embeddings`). The same rules decide whether draft content may reach that embedder:

- A local embedder is used by default. Local has the meaning given above.
- A hosted embedder is used on draft content only when `providers.suggest.allow_hosted` is `true`. The one flag covers both the suggest model and the embedder. Hosted means an embedding endpoint that is not local.
- Only the owner's drafts are embedded.
- Before any embed, the server redacts secret shapes from the draft with the rules listed under Model egress, whatever the client redacted.
- The server checks only the owner's key and the flag. A user's opt-in to a hosted model or embedder is asked and kept by the client; the server cannot see it.

Suggest requests themselves never embed anything. Every answer, `GET` or `POST`, carries `embedding`: the embedder related and seen-before would use on draft content from the same caller (see Response). A client reads it before it sends any draft to those endpoints.

### `GET /suggest/tags`, `GET /suggest/mentions`

Query-only lookup, for autocomplete. Scope: `read:objects`.

| Parameter | Values | Default |
|---|---|---|
| `q` | required; tags: labels starting with it, ignoring case; mentions: entities whose slug, title or an alias contains it, ignoring case, those with a title, alias or name starting with it first; a query in mention form (`@person.ro`) is matched against the slug | none |
| `profile` | a configured profile name; owner only (see below) | none |
| `limit` | 1 to 50 | 10 |

The model is never asked and every row is existing. The answer's `model` names the model a `POST` from this caller would send its draft to, and `embedding` the embedder related and seen-before would use on it (see Response); neither is a backend this request used. An empty `q`, a `limit` outside 1 to 50, an unknown `profile` (owner only), a repeated parameter or an unknown one is 400 `INVALID_PARAM` naming it.

A focus profile is the owner's configuration. From any other caller `profile` is ignored on both methods, as if absent: none of its terms reach the rows, its `mention_namespaces` narrow nothing, and a name that matches no profile is not refused, so the answer tells nothing about which profiles exist.

### `POST /suggest/tags`, `POST /suggest/mentions`

Suggestions for content. Scope: `read:objects`.

```json
{"content": "redacted page or selection text", "url": "https://example.com/post", "title": "Post title", "profile": "work", "limit": 10}
```

| Field | Notes |
|---|---|
| `content` | text of the capture; the first 256 KiB are read |
| `url` | the page URL; its host and path words count as weak evidence |
| `title` | the page title; a match in it weighs more than one in `content` |
| `profile` | a configured profile name: its `tags` and `schema.topic_vocabulary` join the tag vocabulary and rank higher; its `mention_namespaces` keep mentions to those namespaces. Owner only: ignored from any other caller (see `GET` above) |
| `limit` | 1 to 50, default 10; `0` counts as absent |
| `no_hosted_model` | optional, default `false`. When `true`, the draft is sent to no hosted model even with `providers.suggest.allow_hosted`: the answer is existing values only and `model` is `none`. A local model is not affected. The same request and configuration always give the same answer. A client without its user's opt-in for a hosted model sets it on every draft. |

At least one of `content`, `title` and `url` is required. An unknown field, an unknown `profile` (owner only) or a `limit` out of range is 400 `INVALID_REQUEST`; a body over 1 MiB is 413 `PAYLOAD_TOO_LARGE`. Any other failure, on either method, is 500 `INTERNAL_ERROR`.

Tags: an existing tag is offered when its label appears in the title, content or URL as whole words, ignoring case and joiners (`machine-learning` matches "Machine learning"). Prefixed tags (`lang:go`), stop words and one-character labels are never matched from text. Mentions: an entity is offered when its title, an alias or its name appears the same way, or when the content holds it as a literal `@namespace.name`. With a model, its tags and `@namespace.name` mentions are added: one equal to an existing tag (compared as `GET /tags` compares labels) or resolving to a visible entity is existing, the others are new.

### Response

```json
{"data": [
  {"value": "go", "kind": "tag", "existing": true, "score": 0.82, "count": 14},
  {"value": "concurrency", "kind": "tag", "existing": true, "score": 0.41, "count": 3},
  {"value": "goroutine leaks", "kind": "tag", "existing": false, "score": 0.25, "count": 0}
], "model": "local", "embedding": "local"}
```

`model` is `none`, `local` or `hosted`, as defined under Model egress. Its meaning depends on the method:

- On a `POST` answer, it is the model the draft was actually sent to. `none` means nothing was sent.
- On a `GET` answer, it is the model a `POST` from the same caller would send its draft to. A `GET` sends nothing and calls no model. It reports `none` when that caller's drafts would reach no model: the caller is restricted, there is no usable model, or the model is hosted and `providers.suggest.allow_hosted` is off. Otherwise it reports `local` or `hosted`. A client reads it from the autocomplete lookup to disclose the model before it sends any draft. A later `POST` can still answer `none` when its text is too short for a model call or the model is reconfigured in between.

`embedding` is `none`, `local` or `hosted`, as defined under Embedder egress. On both methods it is the embedder related and seen-before would use on draft content from the same caller; the suggest request itself embeds nothing. It reports `none` when that caller's drafts would be embedded by no embedder: the caller is restricted, there is no default embedding model or its provider cannot be built (the stub included), or the embedder is hosted and `providers.suggest.allow_hosted` is off. Otherwise it reports `local` or `hosted`. It is read per request, so a change of the default model shows on the next answer. `model` and `embedding` are judged apart: a local model beside a hosted embedder answers `"model": "local", "embedding": "none"` while the flag is off.

| Field | Notes |
|---|---|
| `value` | the tag label as stored (as `GET /tags` shows it), or the mention as `@namespace.name` |
| `kind` | `tag` or `mention` |
| `existing` | `true` for a tag in use or in the profile's vocabulary, or an entity the viewer may list; `false` for a value only the model proposed |
| `score` | 0 to 1: how well the value fits (matches, weighted by where they occur), how much it is used, and, for the owner, the earlier accept/dismiss decisions for it |
| `count` | objects carrying the tag, or objects mentioning the entity, among those the viewer may see; `0` when new |

Every existing row comes before every new row; within each group, by `score` (highest first), then `count`, then `value`. No suggestion returns an empty `data` array. Entities follow the inbound entitlement gate as `GET /entities` does (an index browse, unmetered), and tag counts the viewer's visibility as `GET /tags` does. A restricted viewer needs the `entities` capability for mention suggestions, as for `GET /entities` (403 `NOT_SHARED` without it); tag suggestions are open to it.

### Commands

| Endpoint | Command |
| --- | --- |
| `GET /suggest/tags`, `GET /suggest/mentions` | `ctxt suggest tags`, `ctxt suggest mentions` with `--q-file F` (or `--q -` for stdin) |
| `POST /suggest/tags`, `POST /suggest/mentions` | `ctxt suggest tags --draft`, `ctxt suggest mentions --draft` |

`--format json` prints the answer as served. The prefix, the title and the draft text come only from a file or stdin (`--q-file`, `--q -`, `--title-file`, `--content-file`, `--stdin`); the URL comes from `--url` or `--url-file`. `--limit` sets `limit`, the global `--profile` sets `profile`. A prefix and `--draft` are exclusive (exit 2).

A draft carries `no_hosted_model: true` unless the command runs with `--allow-hosted`. stderr then shows `model: <model>; embedding: <embedding>; draft sent to: <where>` from the answer and `hosted models not allowed for this command (pass --allow-hosted)`. With `--allow-hosted` the field is left out, and before the draft is sent the CLI calls `GET /suggest/tags` with a fixed one-letter `q` (never any of the user's text) and prints the `model` and `embedding` it answers to stderr. A server that refuses `no_hosted_model` as an unknown field (one older than the field) fails the command with exit 2, `server does not accept no_hosted_model; upgrade dpkms or pass --allow-hosted`; the CLI does not resend the draft without it.

### Feedback

There is no feedback endpoint. Accept and dismiss decisions travel on the capture body as `suggestions_feedback`, an array of at most 100 items:

```json
"suggestions_feedback": [{"value": "go", "kind": "tag", "accepted": true}, {"value": "@person.ada", "kind": "mention", "accepted": false}]
```

`value` is a tag label or an `@namespace.name` mention, and `kind` is `tag` or `mention`. Decisions are recorded only when the capture is accepted, so a draft that is never submitted leaves nothing behind, and a replay of the same `idempotency_key` does not count them again. A bad item fails the whole array and the capture with `400 INVALID_REQUEST`.

Feedback is the owner's. A restricted caller sending any `suggestions_feedback` is refused `403 NOT_SHARED` and its capture is not enqueued; without the field it captures as usual. The server stores the kind, the value in compared form (tags as `GET /tags` compares them), how often it was accepted and dismissed, and when it was last decided. No content, URL, title or page is stored. Later suggestions for the owner rank an accepted value higher and a dismissed one lower.

---

## Approvals

Some changes take effect only once someone other than the person who asked accepts them (ADR-083 §9). Each one is a request on the approval queue: who filed it, a reason, the operation frozen with a digest, how many approvals it needs and when it expires (`approvals.pending_ttl`, 72 hours by default). Two kinds are registered. `steward.grant` (ADR-083 §2) refuses every request unless `steward.enabled` is set; `approvals.steward.required` sets its approval count (1 by default). `share.change` (ADR-083 §10 B) is a sharing change by an administrator other than the owner that could widen someone's view; `approvals.share.required` sets its approval count (1 by default). `POST /steward/grants` files a `steward.grant` request (see [Steward access](#steward-access) below); each request answers `202 Accepted` with the request record and `Location: /api/v1/approvals/{id}`.

Every route below takes `write:self`, which every role and every browser session holds. Who may see or decide a request is the request's own rule: its requester, its subject, the eligible approvers of its kind, and the owner, while the key or session it acts with holds an approval scope (an owner key narrowed below them sees and decides nothing). A request you may not see answers `404`, the same as one that does not exist.

- `GET /approvals?kind=&state=&limit=`: the requests you filed, are the subject of, or may decide (the owner sees all of them), newest first. `state` is one of `requested`, `approved`, `rejected`, `withdrawn`, `stale` or `expired`; `limit` is 1 to 500. Each record carries `state`, `approvals`, `approvals_required`, `payload`, `payload_digest`, `decisions` and `can_decide`.
- `GET /approvals/{id}`: one request.
- `POST /approvals/{id}/approve` and `POST /approvals/{id}/reject`, body `{"payload_digest": "...", "note": "..."}`: send the digest of the payload you reviewed; a different one is refused. The requester, the subject and anyone the change benefits cannot decide, and each person decides once. The last approval applies the change and answers with `state: approved`; if what the request was filed against changed in the meantime, it ends `stale` instead and nothing is applied. One rejection rejects the request.
- `DELETE /approvals/{id}`: the requester or the owner withdraws a pending request.

### Sharing changes that wait for approval

The owner's calls always apply at once, and so does `PUT /self/keys/{key}/policy`, since a key never sees more than its own principal. A change the server cannot show to be neutral or narrowing waits, whatever the route. Each route that files a request answers `202 Accepted` with the request record in the body and `Location: /api/v1/approvals/{id}`, and writes nothing until the request is approved. For any other caller, the sharing routes answer as follows.

| Route | Applied at once | Answers `202` and waits |
|---|---|---|
| `POST /share/audiences`, `POST /share/policies`, `POST /share/templates/{name}` | always | never |
| `PUT /share/audiences/{audience}/members/{principal}` | the expiry is the same or earlier than the current one | a new membership, or an expiry that is later or removed |
| `DELETE /share/audiences/{audience}/members/{principal}`, `DELETE /share/grants/{grant}` | always | never |
| `PUT /share/policies/{policy}` | no grant of the policy is in force and no key is bound to it, or the new document shows no more | a grant is in force or a key is bound, and the new document shows more |
| `POST /share/grants` | never | always |
| `PUT /principals/{id}/ceiling` | the new list includes every class the old one had | a class is dropped from the list |
| `PUT /share/keys/{key}/policy` | the key was unbound, or the new policy shows no more than the old one | the key is unbound, or the new policy shows more |

A request carries the change as its `payload` (ids, not names) and the state it was filed against as its `preconditions`. Approving it applies the change as the requester's, in the same transaction as the last approval. Approval needs `approve:shares` (or the owner); the requester and anyone the change benefits cannot decide. On an instance with no approval mechanism, a change that would wait answers `501 NOT_IMPLEMENTED` and writes nothing.

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_REQUEST`, `INVALID_PARAM`, `APPROVAL_KIND_UNKNOWN` | No `payload_digest`, a bad list parameter, or (filing) a kind that is not registered |
| 403 | `REQUESTER_CANNOT_DECIDE`, `BENEFICIARY_CANNOT_DECIDE`, `APPROVER_NOT_ELIGIBLE`, `NOT_REQUESTER`, `OWNER_CANNOT_REQUEST` | The caller may not take that action on this request; the owner files no request (its changes apply at once) |
| 404 | `NOT_FOUND` | No such request, or one the caller may not see; also when the instance has no approval mechanism |
| 409 | `APPROVAL_CLOSED`, `APPROVAL_EXPIRED`, `APPROVAL_STALE`, `ALREADY_DECIDED`, `DIGEST_MISMATCH`, `APPROVAL_KIND_UNKNOWN` | The request is no longer pending, the decision does not match it, or (deciding) its kind is no longer registered |

## Steward access

A steward grant lets one named person read beyond their own grants, for a set time and a frozen scope, after approval by someone other than the requester (ADR-083). Every route below answers `404 NOT_FOUND` while `steward.enabled` is off, whatever the caller holds, as if it did not exist. A request is filed here by a person (never a device or another non-person principal) and decided on the approval queue (`POST /approvals/{id}/approve`, which needs the `payload_digest` the approver reviewed); the approval that applies it writes the grant, and the request's `result_ref` names the grant.

- `POST /steward/grants` (`request:steward`), body `{"steward_id", "reason", "matter_ref", "scope" | "as_audience", "not_before", "expires_at", "renews_id"}`, files a `steward.grant` request and answers `202 Accepted` with the request record and `Location: /api/v1/approvals/{id}`. `steward_id` defaults to the caller and must name a person who holds the `steward-requester` role. `scope` is one share-policy spec without `redact`; `as_audience` instead copies the policies an audience holds now. `expires_at` is required, `not_before` defaults to now, and the window may not exceed `steward.max_duration`. A body with an unknown key is refused. The owner files nothing.
- `GET /steward/grants?state=&steward=&limit=` (`write:self`) lists the grants you are the steward or the requester of, newest first. A holder of `approve:steward` and the owner see them all. `state` is `approved` (the window has not opened yet), `active`, `expired` or `revoked`. Each record is the stored grant plus `state`, `effective_expires_at` (the end under today's `steward.max_duration`) and `requested_by`. `GET /steward/grants/{id}` (`write:self`) answers one grant. One you cannot see is `404`, like one that does not exist.
- `POST /steward/grants/{id}/revoke` (`write:self`), with an optional `reason` in the body, ends the grant for good and answers with it. The steward, the requester, a holder of `approve:steward` or the owner may revoke; the steward's next request under the grant is refused.
- `POST /steward/grants/{id}/elevate` (`request:steward`, a web UI browser session only) makes the session read under the grant, and nothing else, from its next request. The grant must pass the same checks every request under it runs, so a grant that would be refused is never stored on the session. The answer is `{grant_id, session_id, matter_ref, active_at, idle_expires_at, expires_at}`. Elevating into the same grant again refreshes it; a session already elevated into another grant is refused. `DELETE /steward/grants/{id}/elevate` ends the elevation and answers `204`, or `404` when the session is not elevated into that grant.

An elevation ends in three ways. The steward ends it. Or no request uses it for `steward.elevation_idle` (15 minutes by default), and the next request gets the ordinary view. Or a request under it is refused because the grant can no longer be used: that request answers the refusal, the elevation ends, and the next request gets the ordinary view. The browser session survives all three. No header, query parameter or body field elevates a request, and an API key never does.

Every request made under an elevation is written to the read audit (`GET /share/audit`) before its answer is sent, refusals included. If that record can't be written, the request is answered `503 AUDIT_UNAVAILABLE` and nothing else, and the elevation stays in place, even when the grant would have been refused. The refusal is recorded, and the elevation ended, at the next request once the audit is back.

A refused elevation is recorded like any request under one: a chained entry in the read audit, written before the refusal is answered, whose `steward_grant` check names the reason (`browser_only` for an API credential), and a `security.steward.elevation.refused` event. The same holds for a request refused under an elevation, and for a gRPC call under a grant that cannot be used. A session elevated into a grant never opens the event stream: `GET /events` answers `403 NOT_SHARED`, and gRPC streams are refused the same way.

Every transition is a security event (`security.steward.request.filed`, `.approved`, `.rejected`, `.withdrawn`, `.stale`; `security.steward.grant.revoked`; `security.steward.elevation.started`, `.ended`, `.refused`), written to the audit log and sent to the configured alert hooks. Each one carries ids and codes, never the reason text. gRPC has no steward routes. A request under a grant that cannot be used is answered there with `PermissionDenied` where HTTP answers `403` and `Unavailable` where it answers `503`, the code leading the message.

| Status | Code | When |
|---|---|---|
| 400 | `STEWARD_REQUEST_STEWARD_INELIGIBLE`, `STEWARD_REQUEST_SCOPE_INVALID`, `STEWARD_REQUEST_WINDOW_INVALID`, `STEWARD_REQUEST_WINDOW_TOO_LONG`, `STEWARD_REQUEST_RENEWAL_INVALID`, `APPROVAL_REASON_TOO_SHORT`, `INVALID_REQUEST`, `INVALID_PARAM` | The filing or the listing is refused |
| 403 | `OWNER_CANNOT_REQUEST`, `STEWARD_REQUEST_REQUESTER_KIND`, `STEWARD_REQUEST_REQUESTER_ROLE`, `STEWARD_ELEVATION_BROWSER_ONLY` | The owner filed, a principal that is not a person filed, the requester lacks `request:steward`, or an API credential asked to elevate |
| 403 | `STEWARD_GRANT_UNKNOWN`, `STEWARD_NOT_STEWARD`, `STEWARD_GRANT_NOT_ACTIVE`, `STEWARD_GRANT_EXPIRED`, `STEWARD_GRANT_REVOKED`, `STEWARD_ROLE_MISSING`, `STEWARD_SCOPE_CHANGED`, `STEWARD_SCOPE_INVALID`, `STEWARD_STEWARD_DISABLED`, `STEWARD_IDENTITY_UNKNOWN`, `STEWARD_KEY_POLICY_INVALID` | The grant cannot be used: answered to an elevation, and to any request made under one |
| 409 | `STEWARD_ELEVATION_ACTIVE`, `STEWARD_GRANT_CLOSED` | The session is elevated into another grant, or the grant is already revoked |
| 503 | `STEWARD_GRANT_UNAVAILABLE` | The grant could not be checked; nothing is served |
| 503 | `AUDIT_UNAVAILABLE` | A request under an elevation could not be recorded in the read audit; nothing is served and the elevation stays |

---

## Mention-Aware Retrieval Flow

```mermaid
flowchart TD
    Q[Query (RSQL + mentions)] --> AST[AST Parsing]
    AST --> MF[Mention Filters]
    MF --> PL[Query Planner]
    PL --> SG[Scatter–Gather Retrieval]
    SG --> GR[Graph Resolver (Entities)]
    GR --> RR[Reranker]
    RR --> OUT[Final Results]
```

---

## I18N Behavior

Applies uniformly:

- `language` on ingestion specifies raw input language.
- `origLang` filters knowledge objects by original language.
- `preferLang` requests transformed summaries/titles in preferred language.
- `translate=none` disables translation entirely.

## Focus Profile Behavior

Focus profiles influence:

- Pipeline selection during ingestion
- Reranking weights during retrieval
- Composition style and emphasis
- Entity resolution priorities
- Tag weighting and filtering

### Profiles

`GET /profiles` lists the focus profiles configured under `profile.profiles`, sorted by slug:

```json
[
  {"slug": "personal", "description": "Home", "tags": [], "default": false},
  {"slug": "work", "description": "Day job", "tags": ["job", "team"], "default": true}
]
```

- Scope `read:objects`. A private instance needs no key.
- `default` is true for the instance's default profile: `dpkms serve --profile` (or the start prompt) when given, else `profile.default`, else the one profile marked `default: true`, else the only profile.
- `tags` is always an array, empty when the profile sets none. No profiles configured: `[]`.
- Owner-only: any other principal gets 403 `NOT_SHARED`.
- Each request reads the current profile section. `dpkms profile` edits reload a running instance; after a hand edit of the config file, `dpkms reload` (SIGHUP) reloads it. A reload that would change anything outside the profile section is refused and the list stays as it was.

---

## Summary

The REST API supports:

- mention-aware ingestion and retrieval
- editable mentions
- entity resolution and graph navigation
- focus profiles for contextualized behavior
- composition endpoints (briefs, plans, summaries)
