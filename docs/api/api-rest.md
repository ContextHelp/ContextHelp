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

- Every `/api/v1` route requires one scope (`read:objects`, `write:objects`, `delete:objects`, `process:inbox`, `admin:audit`, ...). A token's roles (`admin`, `writer`, `reader`) expand to its scopes. Route-to-scope table: [config-and-permissions](../manual/reference/config-and-permissions.md#inbound-auth-roles-and-scopes).
- A missing or invalid token gets 401 `UNAUTHORIZED`.
- A valid token without the route's scope gets 403 `INSUFFICIENT_SCOPE`, with `details.required_scope` and a `WWW-Authenticate: Bearer error="insufficient_scope", scope="..."` header (RFC 6750).
- `GET /api/v1/whoami` returns the caller, with `via` (`token`, `session`, or `none` on a private instance):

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

Sharing routes (see [Share your network](../manual/workflows/sharing.md)): audiences, share policies, grants and the ceiling under `admin:shares`; a key's own policy binding under `write:self`. Audiences and policies may be named by id or by name in a path or a body. A policy document goes in the `document` field of a JSON body, as YAML or JSON text. The instance validates it and refuses one that does not parse with 400 naming the field. Every response is the plain record with its id. `POST /share/invites` takes an optional `audience` the person joins on accepting, and `GET /whoami` reports `shared: {owner, policies}` for a non-owner principal with a grant in force.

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
- `UNAUTHORIZED` (401)
- `INSUFFICIENT_SCOPE` (403)
- `CREDENTIAL_FOR_OTHER_PRINCIPAL` (403: a key, sign-in link, invite or identity for another principal, asked for by anyone but the owner)
- `INTERNAL_ERROR`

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
- `GET /jobs`
- `GET /jobs/{id}`
- `POST /jobs/{id}/retry`
- `POST /jobs/{id}/cancel`
- `GET /events` (SSE)
- `GET /objects`
- `GET /objects/facets`
- `GET /tags`
- `GET /objects/{id}`
- `GET /objects/{id}/related`
- `PATCH /objects/{id}`
- `DELETE /objects/{id}`
- `POST /objects/{id}/reprocess`
- `GET /objects/{id}/edges`
- `POST /edges`
- `DELETE /edges`
- `POST /aliases`
- `GET /aliases`
- `GET /aliases/{alias}`
- `DELETE /aliases/{alias}`
- `POST /find`
- `POST /consolidate`
- `POST /compose`
- `GET /search/graph`
- `POST /inbox`
- `GET /inbox`
- `GET /inbox/queue`
- `POST /inbox/{id}/triage`
- `POST /inbox/{id}/discard`
- `POST /inbox/clear`
- `GET /profiles`
- `GET /profiles/{name}`
- `POST /compose`
- `GET /registries`
- `GET /registries/{id}`
- `GET /entities` (`?q=` searches)
- `GET /entities/resolve`
- `GET /entities/{slug}`
- `GET /entities/{slug}/backlinks`
- `GET /entities/{slug}/labels`
- `GET /claims`
- `GET /claims/links`
- `GET /claims/{object}/{n}`
- `GET /entities/merge-candidates`
- `POST /entities/merge-auto`
- `POST /entities/distinct`
- `POST /entities/{slug}/merge`
- `POST /entities/{slug}/unmerge`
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
- `GET /suggest/tags` (optional)
- `GET /suggest/mentions` (optional)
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

- `note` is stored as the object's `inbox_note` (at most 2 MiB); `data` is a JSON object (at most 256 KiB encoded) stored as `metadata.data`. Both are on the draft every pipeline step receives; neither replaces the fetched content. Over a limit: `400 INVALID_REQUEST`.
- `source_key` is stored as the object's `source_key`. A submission whose key (or content hash) matches a stored object updates it instead of creating another: a non-empty `note` replaces the stored note, a non-empty `data` replaces `metadata.data`, `hints` and `mentions` are added, the object is reinforced, and the job's `result_id` is the stored object. The key is checked before the content hash, and a submission carrying a key, note or data is not dropped by `duplicates.policy: drop`. With `"raw": true` the same update applies and the response is the stored object's ID.
- Ambient capture fields (optional, sent by the ambient enqueue client): `ambient_source` and `fingerprint` are stored as the object's `metadata.ambient_source` and `metadata.fingerprint`; `session_id` is stored as the object's `session_id` (JSON `session_id` on object reads; empty for non-ambient captures); `metadata` is a JSON object (at most 256 KiB encoded) stored whole under `metadata.client`, never merged into other metadata keys, and never read by the server or pipeline steps. `ambient_source`, `fingerprint` and `session_id` are at most 512 bytes each. Over a limit: `400 INVALID_REQUEST`; a body over the request cap: `413 PAYLOAD_TOO_LARGE`, only on a protected or public instance (`server.access`) and only above `server.max_analyze_bytes` of content (default 64 MiB, plus room for the note, data and metadata; `0` = no cap). A private (loopback-only, the default) instance has no body cap. The per-field limits above apply in every mode. When the content matches a stored object, first capture wins: the stored `session_id`, `ambient_source`, `fingerprint` and `metadata.client` are kept. These keys are not shared with share-policy viewers or federation peers, and a reanalysis keeps them. The job record carries them as `user_ambient` (`source`, `fingerprint`, `session_id`, `metadata`). Fingerprint dedup is the client's job; the server does not dedup on it.
- `content_encoding` (optional) says how `content` maps to the captured bytes: empty (the default, UTF-8 text as sent) or `base64` (standard alphabet, padded). A JSON string carries UTF-8 only, so a client sends content that is not valid UTF-8 (a PNG, a PDF) base64-encoded with `"content_encoding": "base64"`; the server decodes it before anything else, so the stored content, the content hash and duplicate detection all see the file's bytes. The `ctxt` commands that send content (`capture`, `analyze`, `import`, the watcher, the ambient client) and `dpkms pipeline enqueue` encode content that is not valid UTF-8 themselves and send plain text unchanged; `ctxt capture --inbox` refuses binary, as `POST /inbox` takes no `content_encoding`. Any other value, or content that is not valid base64: `400 INVALID_REQUEST`. Binary content (not valid UTF-8, or holding a NUL byte) is stored in the blob store at any size, the object's `raw_content` holds its `blob://` ref and `text_content` is empty. The body cap applies to the request as sent, and base64 inflates content by about a third, so a binary capture of N bytes needs about 1.34 N of `server.max_analyze_bytes`. `POST /pipelines/enqueue` takes the field too. Over gRPC, `content` is a protobuf string and carries text only.
- Known limitation: reads still JSON-encode the content, which replaces every invalid UTF-8 byte with U+FFFD, so a binary object read through `GET /objects/{id}`, MCP, outbox events or federation push does not return the bytes that were captured. The stored bytes are exact; only these read paths are lossy.
- `POST /pipelines/enqueue` takes the same ambient fields, `note`, `data`, `source_key`, `hints`, `mentions` and `profile` fields.

- The `mentions` field accepts `@namespace.slug` strings for backward compatibility. The pipeline converts them to `ctxt://entity/namespace/slug` URIs stored as `mention_uris`.
- Mentions are **not resolved here**; resolution happens in the pipeline.

#### Response

```json
{
  "jobId": "job_123",
  "status": "pending"
}
```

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

### `POST /jobs/{id}/retry`

Puts the job back in the queue as `pending`, spends one retry and returns the job. Scope: `write:jobs`. An unknown job, or one whose `retry_count` reached `max_retries`, is 400 `INVALID_REQUEST`. CLI: `ctxt job retry`.

### `POST /jobs/{id}/cancel`

Cancels a `pending` or `running` job and returns it as `cancelled`. Scope: `cancel:jobs`, which only `admin` holds. An unknown ID is 404 `NOT_FOUND`; a job that already finished (`completed`, `failed`, `cancelled`) is 409 `CONFLICT` and is left as it is. CLI: `ctxt job cancel`.

---

## Knowledge Objects

Knowledge objects include **tags**, **hints** and **mentions**.

#### Object content

Content above `storage.blob.threshold` is stored in the blob store, but no response carries the `blob://<key>` reference it is stored as: `raw_content` and `text_content` always hold content, on REST, gRPC and MCP alike.

- **One object** (`GET /objects/{id}`, `PATCH /objects/{id}`): the whole content.
- **Lists and searches** (`GET /objects`, `/objects/{id}/related`, `/search`, `POST /find`, entity backlinks, inbox, reminders): at most `storage.blob.threshold` bytes of it, the size an object stored inline can have. A cut preview sets `metadata.content_truncated: true`; `metadata.blob_original_size` is the full length. Read the object by ID for all of it.
- A blob that cannot be read fails the request with 500, never a reference or empty content. So does a reference whose key is not a blob key (64 lowercase hex digits, a sha256): it is never resolved, so stored content cannot name a file or object outside the blob store.
- **Search** indexes the first `storage.blob.threshold` bytes of such content, never the reference. List results flag that stored prefix `metadata.text_content_truncated: true`; a read by ID returns the whole content as `text_content`.

### `GET /objects`

Lists the objects that match a filter, one page at a time. Scope: `read:objects`.

#### Query Parameters

Every parameter is optional and takes exactly one non-empty value. An unknown, repeated, empty or malformed parameter is a 400 `INVALID_PARAM` whose `details.param` names it. Filters combine with AND.

| Parameter | Matches |
|---|---|
| `type`, `subtype` | the object's type or subtype |
| `tagged` | objects by tag: `a,b` any of the labels; a leading `+` marks a label required (`+a,+b` all; `+a,b,+c` a and c required, b only ranks); with no `+` label one plain label must match. Every listed label an object carries counts one in the ranking, more first. The parameter may repeat; values join in order. Only commas separate labels, so a label may hold spaces (`machine learning` is `machine%20learning`); labels are case-sensitive. `+` is read raw from the query string, not as a space: `tagged=+a,b` and `tagged=%2Ba,b` both mean a required, and a `+` past a label's first character is literal. An unknown label matches nothing; an empty label, a bare `+`, or a leading `-` (reserved for exclusion) is 400 |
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
| `sort` | `created_at`, `updated_at` | `created_at` |
| `dir` | `asc`, `desc` | `desc` |
| `limit` | integer >= 0; `0` returns every match | `20` |
| `offset` | integer >= 0 | `0` |
| `changed_after` | integer >= 0, a change sequence | none |

`changed_after=N` lists by change order instead: the objects created or updated after change sequence `N`, oldest change first. Every insert and update moves an object's sequence past all earlier ones, whatever its `created_at` and `updated_at` say, so an old object edited since `N` appears here and not under `since=<created_at>`. It cannot be combined with `sort`, `dir` or `offset` (400 `INVALID_PARAM` naming that parameter): the order is fixed and the position is the cursor. `status` and the other filters still apply, `tagged` among them: required and any-mode tags select, but a `tagged` that ranks by tags matched (two or more tags with none required, or a plain tag beside a required one) is 400 (`tagged`) because it would reorder the page; `status` defaults to `active`, so pass `status=all` to see an object that was discarded. `0` starts from the first change. Not accepted by `GET /objects/facets`.

RSQL queries go to `GET /search?q=`; `q` is not a parameter here. `GET /search` accepts `profile` as the caller's focus profile, a lens: it never narrows the results, and what a caller sees is set by its viewer scope alone (ADR-080). The gRPC `Search` and `NodeAwareSearch` `profile_id` field works the same way.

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

Counts the objects that match a filter by `metadata.type`. Objects without one count under `(none)`. Scope: `read:objects`.

Takes the filter parameters of `GET /objects` (`type` through `until`), with the same validation. `limit`, `offset`, `sort`, `dir` and `changed_after` are rejected: counts cover every match.

```json
{"data": {"observation": 1, "task": 1, "(none)": 1}}
```

No match returns `{"data": {}}`.

### `GET /tags`

Lists the tag labels in use with the number of objects carrying each, for tag autocomplete. Only active objects count, and an object counts once per label. A restricted viewer's counts cover only the objects it may see, as `GET /objects/facets` does, so it never learns a label from an object it cannot. Scope: `read:objects`.

| Parameter | Values | Default |
|---|---|---|
| `prefix` | keep labels starting with it, ignoring ASCII case; omit for every label | none |
| `limit` | 1 to 100 | 20 |

Ordered by count, highest first, then by label (byte order). An empty `prefix`, a `limit` outside 1 to 100, a repeated parameter or an unknown one is 400 `INVALID_PARAM` naming it. Labels are matched and returned as stored, so `Go` and `go` are two entries.

```json
{"data": [{"label": "api", "count": 2}, {"label": "ux", "count": 2}, {"label": "design", "count": 1}]}
```

No match returns `{"data": []}`.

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

### `PATCH /objects/{id}`

Changes an object's editable metadata and returns the stored object. Scope: `write:objects`. REST only; gRPC has no equivalent method.

Send only the fields to change. Each field is optional, but the body needs at least one:

| Field | Type | Effect |
|---|---|---|
| `type` | string | replaces the type |
| `subtype` | string | replaces the subtype |
| `title` | string | replaces the summaries with this one; `ctxt list` and `show` print the first summary as the title |
| `summary` | string | replaces the first summary and keeps the others |
| `tags` | string array | replaces the tags; each label is trimmed and empty labels are dropped. A label already on the object keeps its `source` and `weight`; a new label gets `source: "manual"`. `[]` clears the tags |
| `mentions` | string array | replaces the mentions; each is `@namespace.slug` or `ctxt://entity/<namespace>/<slug>`. `[]` clears them |

`updated_at` moves to the time of the update.

```json
{"title": "Onboarding notes", "tags": ["ux", "onboarding"], "mentions": ["@ux.onboarding"]}
```

Errors, with nothing written:

- 400 `INVALID_REQUEST`: a body that isn't JSON, an unknown field, a field of the wrong type, no field, or `title` together with `summary` (both set the first summary).
- 400 `INVALID_MENTION`: a mention that doesn't parse.
- 404 `NOT_FOUND`: no object with that ID.

### `DELETE /objects/{id}`

Deletes the object and its edges. The entity pages it fed drop it as a source: a page keeps its other sources and is recompiled, and a page left with none is deleted. A hold on the object or on a page it fed refuses the delete with 409 `hold_in_force` before anything is deleted. A page that cannot be rewritten after the delete is logged and does not fail the call. Answers 204 with no body. Scope: `delete:objects`, which only `admin` tokens hold: a `writer` gets 403 `INSUFFICIENT_SCOPE`. An unknown ID is a 404 `NOT_FOUND`. REST only; gRPC has no equivalent method.

To delete by filter, list the IDs with `GET /objects` and delete each one; `ctxt delete` does this.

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

`type` is one of `extends`, `contradicts`, `supersedes`, `supports`, `related-to`, `derived-from`, or an inverse name (`extended-by`, `contradicted-by`, `superseded-by`, `supported-by`, `derived-to`). The inverse edge runs from `target` to `source` with the inverse type; `related-to` is symmetric and stores one edge. `context` is optional and is stored as each edge's `metadata.context`. The response is 201 with the stored edges, forward first:

```json
{"data": [
  {"id": "…", "from_type": "object", "from_id": "o-a", "to_type": "object", "to_id": "o-b", "edge_type": "extends", "weight": 1, "metadata": {"context": "newer research"}, "created_at": "…"},
  {"id": "…", "from_type": "object", "from_id": "o-b", "to_type": "object", "to_id": "o-a", "edge_type": "extended-by", "weight": 1, "metadata": {"context": "newer research"}, "created_at": "…"}
]}
```

Errors, with nothing stored: 400 `INVALID_REQUEST` for a missing `source`, `target` or `type`, an unknown type, an unknown field or a body that isn't JSON; 404 `NOT_FOUND` when either object is missing.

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

With `type`, only `source -[type]-> target` and `target -[inverse]-> source` go. Without it, every link either way between the two. Object edges that are not links (mentions, alternatives) stay. The response is 200 with the number of edges deleted, 0 when there were none:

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

## Search: Find

### `POST /find`

Full-text, vector or hybrid search, with the diagnostics `ctxt find` prints and, on request, a per-result score breakdown and facet counts. Scope: `read:objects`. REST only; gRPC has no equivalent method.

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
  "facets": false
}
```

- `query` is required.
- `mode` is `fts`, `vector` or `hybrid`. It defaults to `hybrid`.
- `limit` defaults to 10.
- `profile` is the caller's focus profile, a lens: it never filters. Both legs and the facet counts cover objects of every profile, and of none, whatever it says; what a caller sees is set by its viewer scope alone (ADR-080). The field is accepted and may be left out.
- `filter` and each of its fields are optional. `tagged` is the tag selection of `GET /objects` (`a,b` any, `+a,+b` all, `+a,b` a required, b optional). Results matching more of the listed tags rank first, then by relevance: a tier, not a score bonus, so `min_score` and `score_breakdown.total` are unchanged; the count is `score_breakdown.tags_matched`. `since` and `until` bound `created_at` (RFC 3339 or `YYYY-MM-DD`, midnight UTC). `mentioned_since` and `mentioned_until` are dates (`YYYY-MM-DD`), compared with an object's `dates_mentioned`.
- In `search`, any knob you leave out takes the built-in default shown above, which is also ctxt's config default. `rrf_k` and the pools must be positive. The weights, `min_score` and the boosts must not be negative. `min_score` applies to hybrid results.
- `explain` applies to `hybrid` mode only. Other modes ignore it.
- `facets` counts metadata types over every object `filter` matches, whatever the `limit`.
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

#### Errors

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_REQUEST` | The body isn't valid JSON, has an unknown field, lacks `query`, or has a bad `mode`, date or knob |
| 401 | `UNAUTHORIZED` | The token is missing or invalid (protected and public instances) |
| 403 | `INSUFFICIENT_SCOPE` | The token lacks `read:objects` |
| 422 | `SEMANTIC_UNAVAILABLE` | The request sets `fallback_to_fts: false` and the semantic leg can't run. `details.status` gives the reason, and `details.model_id` the model when there is one |

With `fallback_to_fts` on (the default), a semantic leg that can't run, for example because the embedding provider is down, doesn't fail the search. Vector and hybrid modes answer full-text only and report the reason in `diagnostics.semantic`.

The MCP `search` tool runs this search for agents; see [MCP agents](../manual/workflows/mcp-agents.md).

### `POST /consolidate`

The knowledge set of a topic or question: the statements every related object makes, in every language, duplicates merged, conflicts kept whole, each statement with the verbatim passages that state it (ADR-087 section 4). Scope: `read:objects`. REST only. It runs no model but the query embedding, writes nothing, and reads only what the caller's viewer sees: a hidden object's claims, an entity label only a hidden object carried, and a link with a hidden end never appear.

How the set is built:

1. The seed is the hybrid search's top 20 objects. Its full-text leg reads the question's content words (the function and question words of its language removed, as `doclang` profiles list them), matches any of them ranked by bm25, and adds every language's labels of the entities the question names, so a French question reaches an English document by name. `POST /find` is unchanged.
2. The question is linked to at most 5 entities by matching its word n-grams to entity labels in any language, longest name first. The set expands at most 8 entities: those, then the ones the seed objects mention, by seed frequency and rarity. An entity mentioned by more than 20% of the objects (and at least 5) is a hub and is not expanded.
3. Each entity's claims come from `claim_index` in every language, with the claims linked to them by `duplicates`, `complements`, `supersedes` and `contradicts` (one hop), capped at 400 candidates. A conflict partner joins even over the cap.
4. Claims that are linked as duplicates, or quote the same text, become one statement with one evidence entry per source. Statements linked by `supersedes` or `contradicts` form a thread. A thread is never split by a bound: it is returned whole on one page.
5. Objects with no claims (not yet re-derived, a pipeline without the step, or a claim layer cut by an extraction cap) supply passages of their text instead, and the set says so.

#### Request

```json
{
  "query": "Quand la tour Eiffel a-t-elle été terminée ?",
  "language": "fr",
  "filter": {"tagged": "paris", "since": "2020-01-01"},
  "search": {"rrf_k": 60},
  "limit": 60,
  "cursor": "p1",
  "translate": false
}
```

- `query` is required. `language` (`en fr es de it ar pt`) is the output language of entity labels and fixed words; it defaults to the instance's `language`, then `en`. Statements stay in the language of their passage. `filter` and `search` are `POST /find`'s and shape the seed search; `min_score` is not applied to the seed.
- `limit` is the statements of one page (default `knowledge.consolidate.max_statements`, 60; at most 500). `cursor` continues an earlier answer with its `next` value.
- `translate: true` asks for each statement that is not in the output language as `text_main`, written by the instance's language model under the rules of [`POST /compose`](#post-compose) (one call per 20 statements, at most `knowledge.compose.max_calls` calls). `translation` says what happened: `ok`, `partial` (some batches failed, hit the call cap or were withheld because their passages are classed and the writer is hosted) or `unavailable` (no usable model, hosted denied, budget), with a `notice`. A skipped translation is never silent; the quotes stay in the language they were written in.
- An unknown field gets 400.

#### Response

```json
{
  "query": "Quand la tour Eiffel a-t-elle été terminée ?",
  "language": "fr",
  "entities": [{"slug": "place/eiffel-tower", "label": "Tour Eiffel", "linked": true, "objects": 4}],
  "statements": [{
    "id": "s_1e59d57e76b1",
    "text": "La tour Eiffel a été achevée en 1889.",
    "lang": "fr", "kind": "fact", "as_of": "1889",
    "entities": ["place/eiffel-tower"],
    "evidence": [
      {"object_id": "o_fr", "claim_id": "o_fr/claim/0", "quote": "La tour Eiffel a été achevée en 1889.", "quote_start": 0, "quote_end": 37, "lang": "fr", "as_of": "1889", "title": "Tour Eiffel"},
      {"object_id": "o_en", "claim_id": "o_en/claim/0", "quote": "The Eiffel Tower was completed in 1889.", "quote_start": 0, "quote_end": 39, "lang": "en", "as_of": "1889"}
    ],
    "basis": "claims", "score": 0.81
  }],
  "threads": [{"id": "t_9c1e", "kind": "conflict", "statements": ["s_a", "s_b"], "links": [{"from": "s_a", "to": "s_b", "type": "contradicts"}], "dates": ["2019", "2020"]}],
  "facets": {"entities": {"place/eiffel-tower": 3}, "languages": {"fr": 2, "en": 2}, "years": {"1889": 1}},
  "coverage": {"basis": "claims", "objects": 2, "claims": 4, "statements": 3, "languages": {"fr": 2, "en": 2}, "returned": 3,
               "truncated": false, "link_coverage": "partial", "claims_truncated_objects": 0, "objects_only": 0, "seed": 2},
  "next": "p1",
  "semantic": {"status": "ok", "model_id": "arctic"}
}
```

- `statements` are ranked, best first; a thread's statements stay together. A statement's `evidence` holds at most 3 entries (`knowledge.consolidate.max_evidence`), `more_evidence` counts the rest. A `quote` is verbatim, in the language it was written in, at `quote_start`..`quote_end` (characters) of the object's text; when the claim quotes a part of a sentence, `context` is that sentence, verbatim, at `context_start`..`context_end`; a passage of an object without claims has `basis: "objects_only"` and no `claim_id`.
- A thread of kind `update` lists the current statement first (`role: current`, the others `superseded`); a `conflict` thread lists both sides by date. The system never says which side is true.
- `coverage` never cuts silently: `truncated` is true with `truncated_by` naming the bounds that cut (`candidates`, `statements`, `per_object` (5 statements of one object per page), `evidence`); `thread_overflow` counts statements a page carries beyond its bound only to keep a thread whole. `basis` is `claims`, `objects_only` (a viewer without the entities capability, or no claims stored) or `mixed`. `link_coverage` is `none` when no claim link touches the set, `partial` when links exist but not every object's claims are marked as fully linked, `full` when they are. `hub_skipped` lists entities not expanded. `claims_truncated_objects` counts objects whose claim layer an extraction cap cut.
- `semantic` reports the seed search's vector leg as `diagnostics.semantic` does for `POST /find`; with a leg that cannot run the seed is full-text only.
- `facets` count the whole set, before the page bounds.

#### Errors

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_REQUEST` | The body isn't valid JSON, has an unknown field, lacks `query`, names an unsupported `language`, has a bad filter or knob, or a `cursor` this endpoint did not issue |
| 401 | `UNAUTHORIZED` | The token is missing or invalid (protected and public instances) |
| 403 | `INSUFFICIENT_SCOPE` | The token lacks `read:objects` |
| 422 | `SEMANTIC_UNAVAILABLE` | The request sets `search.fallback_to_fts: false` and the semantic leg can't run |

`ctxt find "<q>" --consolidate` and the MCP `consolidate` tool run this endpoint; see [MCP agents](../manual/workflows/mcp-agents.md).

### `POST /compose`

The knowledge set of a topic or question written for a person (ADR-087 section 5): one of eight structures, in the instance's language, each statement credited to its original passage quoted verbatim in the language it was written in. Scope: `read:objects`. It writes nothing to the knowledge; it calls the instance's language model, and reads only what the caller's viewer sees.

It is [`POST /consolidate`](#post-consolidate) plus a writer. The set is read through up to `knowledge.compose.pages` pages (default 5), a structure is chosen, the model writes the statements, and code attaches the credits.

| Structure | Intent | Shape |
|---|---|---|
| `answer` | a fact lookup | the answer (one or two sentences), then its supporting evidence; a thread is shown only when a statement states a side of it |
| `brief` | an overview | a lead, then one section per aspect the writer names (no fact twice), conflicts and updates, sources |
| `timeline` | evolution | dated entries in strict chronology (the date is read by code from the passages, else the source's), the undated ones last under their own heading |
| `changes` | "what changed" | each change as the earlier value, the new value, when and from which source, under one heading |
| `comparison` | A against B | one subsection per aspect listing every subject in the same order (a subject the sources are silent on says so), then what differs |
| `faq` | recurring questions | question, answer, sources |
| `decisions` | what was decided and why | decision claims by date |
| `conflicts` | open questions, contradictions | every contradiction with both sides, every open question |

**Choosing the structure.** An explicit `structure` wins. Otherwise rules, no model: the question is read against the marker lists of every supported language (`conflicts`, then `comparison`, `timeline`, `decisions`, `faq`, `brief`; a French "chronologie" or "qu'est-ce qui a changé", an English "timeline" or "what changed"); then the shape of the set (two or more entities of one namespace that the question names: `comparison`; one short factual question: `answer`); else `brief`. The result's `selection` says which and why (`explicit`, `lexicon` with the marker, `set_shape`, `default`).

**What the model writes and what code writes.** (The language of a source prints by name in the output language, "(French, 2024)", since a bare code such as `en` is a function word of another language.) The model receives numbered statements (their text, language and date, and the entity names in the output language) and returns `{section, statement, ids}`. Code renders the document: a statement with no valid id is dropped (and counted in `dropped`); each quote, its object, offsets, language and date come from the stored claim, never from the model, and print as `[ref:<object>#<claim>]` markers. Quotes are capped at 300 characters, cut at a sentence; the offsets follow the cut. The statements are checked with the language detector: a mismatch retries the call once, then ships with the `language_mismatch` warning. Headings and markers ("Conflicts", "not checked for conflicts: N claims") are fixed strings of the output language.

**Contradictions are never resolved.** A thread prints under the conflicts heading with the conflict marker, a "sources disagree" line, and each side (date order) with its source count, language, date and quote. An update chain prints what it replaced, then the current statement, each with its date, source and quote; the writer is also asked which statements disagree or replace one another where the links found none, and what it finds prints under the same headings. A body statement that states a member of a thread carries the marker. When links do not reach every claim of the set the document says how many claims were not checked.

**Fat topics.** A set that does not fit one call (more than 60 statements, or more than `knowledge.compose.input_tokens` estimated input tokens) is written by groups: statements grouped by entity (by decade for timeline and decisions), at most `max_groups` (8) group calls two at a time, then one call for the lead and one for the relations the links missed; threads stay whole in one group. A group whose call fails prints "section unavailable"; the request does not fail. Calls are capped at `knowledge.compose.max_calls` (10) with retries, each bounded by `call_timeout` (the cap on a reply's tokens is not honored by every provider). Statements no call had room for are counted in `not_written`.

**Local and hosted models.**

| Case | Rule |
|---|---|
| Local model (this machine or its private network) | Allowed |
| Hosted, the owner | Allowed with a model the catalog prices and a budget (`budget_usd` of the request, else `knowledge.compose.budget_usd`, 0.25); an unpriced model is refused; the call stops when the recorded spend reaches the budget |
| Hosted, a viewer who is not the owner | 403 `COMPOSE_HOSTED_DENIED` unless `knowledge.compose.allow_hosted_for_shared` |
| Hosted, passages of classed objects | Never sent: those statements are left out (`withheld`), a thread with one is left out whole |
| `knowledge.compose.local_only: true` | A hosted model is refused, 503 `COMPOSE_LOCAL_ONLY` |

#### Request

```json
{
  "query": "Quand la construction de Notre-Dame s'est-elle achevée ?",
  "structure": "answer",
  "language": "fr",
  "filter": {"tagged": "paris"},
  "search": {"rrf_k": 60},
  "budget_usd": 0.1,
  "dry_run": false
}
```

`query` is required; `structure` is one of the eight (omit it to let the rules choose); `language`, `filter` and `search` are as in `POST /consolidate`. With `dry_run: true` nothing is written and no model is called: the answer holds the `plan`, the model that would write and the estimated cost, and `refusal` says why a real run would be refused. An unknown field gets 400.

#### Response

```json
{
  "query": "...", "language": "fr",
  "selection": {"structure": "answer", "basis": "lexicon", "detail": "fr:quel"},
  "text": "# ...\n\n## Réponse\n\n- La construction s'est achevée en 1345. [ref:o_fr#o_fr/claim/2]\n  > La construction s'acheva en 1345.\n  - Notre-Dame (fr, 1345)\n\n## Sources\n...",
  "statements": [{"section": "answer", "text": "La construction s'est achevée en 1345.", "ids": ["s_1e59"], "date": "1345",
                  "evidence": [{"object_id": "o_fr", "claim_id": "o_fr/claim/2", "quote": "La construction s'acheva en 1345.", "quote_start": 410, "quote_end": 443, "lang": "fr", "as_of": "1345"}]}],
  "threads": [], "dropped": 0, "calls": 1, "warnings": [],
  "coverage": {"basis": "claims", "link_coverage": "full", "statements": 12},
  "plan": {"selection": {"structure": "answer", "basis": "lexicon"}, "language": "fr", "entities": ["Notre-Dame de Paris"],
           "statements": 12, "threads": 1, "hierarchical": false, "calls": 1, "input_tokens": 1900},
  "model": {"name": "ollama/qwen3:4b-instruct-2507-q4_K_M", "local": true},
  "cost_usd": 0, "cost_known": true
}
```

`text` is the document. `statements` carry the same credits as data: `evidence` quotes are the stored ones, with offsets in characters of the object's text. A claim that quotes a clause is printed as the sentence of the object that holds it (verbatim, at the sentence's offsets); `further` holds the passages the document places as they are (the first evidence of statements the writer was given and did not state: the ones about the question first, figures first; each is placed where it belongs: under the aspect whose statements share a figure or a word with it, at its date in a chronology, or under "also in the sources"; 3 for an answer, 12 for a brief or a timeline, 8 for a FAQ or a decision log, none for `changes`, `comparison` and `conflicts`); a statement carries `when` (the date a timeline places it at, read from its passages) and, in a comparison, `subject` (the entity it is about). `trimmed` counts the written statements the bounds of a section left out (too many aspects, too many under one, too many entries in a chronology, statements about something else, facts that did not change in a `changes` document). `warnings` may hold `language_mismatch`, `statements_dropped`, `statements_not_written`, `statements_trimmed`, `empty_set` and `call_cap_reached`; `unavailable` lists the groups whose call failed. `coverage` is the knowledge set's (see consolidate). `cost_usd` is the recorded cost at catalog prices, 0 for a local model; `cost_known` is false when a price is not known.

#### Errors

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_REQUEST` | Invalid JSON, an unknown field, no `query`, an unknown `structure`, an unsupported `language`, a negative `budget_usd`, a bad filter |
| 400 | `COMPOSE_UNPRICED` | The hosted model has no catalog price |
| 400 | `COMPOSE_BUDGET` | The estimate is over the budget, or the spend reached it, or a call reported no usage |
| 401 / 403 | `UNAUTHORIZED` / `INSUFFICIENT_SCOPE` | No valid token; the token lacks `read:objects` |
| 403 | `COMPOSE_HOSTED_DENIED` | A hosted writer for a viewer who is not the owner |
| 503 | `NO_WRITER` | No language model is configured or it is unavailable |
| 503 | `COMPOSE_LOCAL_ONLY` | `knowledge.compose.local_only` forbids the configured hosted model |
| 422 | `SEMANTIC_UNAVAILABLE` | `search.fallback_to_fts: false` and the semantic leg can't run |

`ctxt compose <structure> --about "<q>"` and the MCP `compose` tool run this endpoint.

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
| `POST /inbox` | `write:inbox` | Captures content as an inbox item |
| `GET /inbox` | `read:inbox` | Lists inbox items |
| `GET /inbox/queue` | `read:inbox` | Lists the processing queue: pending, running and failed jobs, and raw objects |
| `POST /inbox/{id}/triage` | `process:inbox` | Makes the inbox item `active` and enqueues it. Body `{"pipeline": "<name>"}` is optional. Returns `{"job_id": "…"}` |
| `POST /inbox/{id}/discard` | `process:inbox` | Marks the inbox item `discarded`. Returns 204 |
| `POST /inbox/clear` | `process:inbox` | Discards every inbox item |

`process:inbox` is in the `admin` bundle only. A `writer` token captures but gets 403 `INSUFFICIENT_SCOPE` on triage, discard and clear. Triage and discard act only on an inbox item: an object with `status: inbox`, the set `GET /inbox` lists. Any other ID answers 404 `NOT_FOUND` (`no inbox item <id>`) and changes nothing: an unknown ID, or an object that is `active`, `discarded` or `raw` (already triaged, discarded or still in the pipeline). The status check and the change are one write, so two concurrent triages of the same item enqueue one job; the other gets 404.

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

### `GET /profiles`

List available focus profiles.

#### Response

```json
{
  "profiles": [
    {
      "name": "founder",
      "description": "Founder worldview for strategic decisions",
      "enabled": true
    },
    {
      "name": "engineer",
      "description": "Engineering worldview for technical depth",
      "enabled": true
    },
    {
      "name": "research",
      "description": "Research worldview for comprehensive analysis",
      "enabled": true
    }
  ]
}
```

### `GET /profiles/{name}`

Get profile details including configuration.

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

Returns the entity a mention names: the entity whose slug equals `mention`, else the one carrying `mention` as an alias, else the one whose label has the same match key (case, accents and punctuation folded, in any language) when exactly one does. The slug and alias comparisons are exact, and a leading `@` is part of the mention. A merged entity answers with the entity it is merged into. The read is metered as an `entity_resolve`, like `GET /entities/{slug}`. The body is the entity object that `GET /entities/{slug}` returns.

The static path takes precedence over `/entities/{slug}`, so an entity whose slug is `resolve` is read with `?mention=resolve`.

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_PARAM` | `mention` is missing or empty |
| 403 | `ENTITLEMENT_REQUIRED` | The entity's namespace is outside the principal's grant |
| 404 | `NOT_FOUND` | No slug or alias equals `mention` |
| 429 | `QUOTA_EXHAUSTED` | The principal's `entity_resolve` quota is spent |

### `GET /entities/{slug}`

Returns one entity by exact slug, with its aliases, description, provenance (`content_status`, `version_hash`, `registry_url`) and, for an entity merged into another, the redirect (`merged_into`, `merge_method`). Metered as an `entity_resolve`. An unknown slug is a 404 `NOT_FOUND`.

### `GET /entities/{slug}/backlinks`

Lists the objects that mention the entity: `{"data": [...objects]}`. The gate check is unmetered. An unknown slug returns `{"data": []}` to an ungated caller and a 404 to a gated one.

### `GET /entities/{slug}/labels`

Returns `{"data": [...]}`: the labels the entity shows, kind then language then match key. They are its own and those of the entities merged into it (`entity_slug` is the row that owns a label, `canonical` the entity it shows on). A label carries `lang` (an ISO 639-1 code, `und` when unknown, `mul` for a name that is the same in every language), `label` as written, `norm` (the match key: NFKC, case, accents and punctuation folded, whitespace collapsed), `kind` (`pref`, `alt`, `former`) and `source_object_id` (the object whose text carried it; empty for a label of the entity record itself). A restricted viewer sees a label only when it sees its source object. Gated and metered as `GET /entities/{slug}`; needs `read:objects`.

### Claims

A claim is one statement an object makes, with the verbatim passage that states it (`claim` graph node, ADR-087). Both routes need `read:objects`; a claim is read from the graph of its object through the caller's view, so it is visible only with the object and only as the object is rendered for that caller (a caller who is not shown the object's text is shown no claim).

`GET /claims?object=&entity=&lang=&kind=&limit=` returns `{"data": [...claims]}` for the objects the caller sees, most recent first. `object` narrows to one object (an unknown or hidden one is a 404), `entity` to claims about an entity (a slug, an `@namespace.slug` mention or a `ctxt://entity/` URI; a caller without the entities capability gets none), `lang` to the language of the passage, `kind` to `fact`, `event`, `decision`, `open_question` or `commitment`. `limit` is 1 to 500 (default 50). An unknown parameter or a bad `kind` is a 400 `INVALID_PARAM`.

`GET /claims/{object}/{n}` returns one claim, or 404.

`GET /claims/links?object=|claim=&type=&limit=` returns `{"data": [...links]}`: the typed links between claims (ADR-087 section 3) of one object (`object`) or one claim (`claim`, `<object>/claim/<n>`); one of the two is required (a 400 otherwise, a bad `claim` ID too). `type` keeps `duplicates`, `complements`, `supersedes` or `contradicts`; `limit` is 1 to 1000 (default 100). An unknown or hidden object or claim is a 404. A link is shown only when both claims' objects are visible to the caller and the caller is shown their text; reads write nothing and call no model. A link carries `type`, `from` and `to` (each `claim_id`, `object_id`, `lang`, `as_of`, `proposition`, `quote`), `confidence`, `reason`, `detected_by`, `model`, `detected_at`, and the flags `order_unknown` (a `contradicts` stored in place of a `supersedes` the dates could not order) and `number_mismatch`. For `supersedes`, `from` is the newer claim; `duplicates` and `complements` carry no direction. The inverse edges (`superseded-by`, `contradicted-by`) are the same link read from the other claim and are not listed twice.

A claim carries `claim_id` (`<object>/claim/<n>`), `object_id`, `proposition` (in the language of the passage), `quote` (verbatim from the object's text), `quote_start` and `quote_end` (character offsets, end exclusive), `lang`, `kind`, `as_of` and `as_of_basis` (`explicit`, `object`, `capture`) when a date is known, `stable_key`, `confidence` when the extractor gave one, `entities` (slugs), and `source_verified` when the caller is shown the object's text: whether the quote is the text at its offsets.

### Merging entities

An entity merged into another stays: its row, its slug and every edge that names it do not change. It becomes a redirect (`merged_into` on the entity object, with `merge_method`: `exact` when the labels are equal as written, `fold` when only their folded keys are, `semantic` when the semantic stages decided it, `manual`). `GET /entities/resolve` and the label match answer with the entity a redirect points to. Both entities must be in one namespace, the winner must not itself be merged, and the loser not already merged; a refused merge is a 409 `MERGE_REFUSED`, an unknown entity a 404. Every route needs `admin:entities`, which only `admin` holds.

| Route | Does |
|---|---|
| `GET /entities/merge-candidates?namespace=` | Lists `{"data": [...]}`: each pair of entities of one namespace that carry a label with the same match key, with the older as `winner`, the `method`, the shared `norm` and the two labels. Writes nothing |
| `GET /entities/merge-candidates?status=pending\|merged\|distinct\|all&namespace=` | Lists the review queue of the semantic merge: `{"data": [...]}`, each pair with `loser`, `winner`, the two labels, `method` (`key`, `skeleton`, `similar`, `vector`), `cosine`, `similarity`, `signals`, `cross_language`, `verdict` (`same`, `different`, `unsure`, empty when no model was asked), `status` and `reason`. A pending pair of which one entity has since been merged elsewhere is left out. Another `status` is a 400 |
| `POST /entities/merge-auto` `{"namespace": "", "dry_run": false, "semantic": false}` | Merges every pair that list holds, or with `dry_run` lists them: `{"data": [...], "dry_run": bool}`; each item says `merged`, `skipped` or `refused`. With `semantic` it then runs the semantic stages and adds `"semantic"`: `{"entities", "pairs", "embeddings", "model_calls", "candidates": [...], "merged", "pending", "distinct", "notes": [...]}`. A dry run embeds nothing and calls no model; `embeddings` and `model_calls` are what a run would need. Without a local embedding model only name matches are found; without a local language model nothing merges and every pair stays pending (`notes` say why) |
| `POST /entities/distinct` `{"a": "<slug>", "b": "<slug>", "dry_run": false}` | Records the two entities as different things (`metadata.distinct_from` on both) and closes their queue entry as `distinct`; no merge proposes the pair again. 400 without both slugs, 404 for an unknown entity |
| `POST /entities/{slug}/merge` `{"into": "<slug>", "dry_run": false}` | Merges `{slug}` into `into` (method `manual`); with `dry_run` checks the rules and writes nothing: `{"loser", "winner", "method", "merged", "dry_run"}` |
| `POST /entities/{slug}/unmerge` `{"dry_run": false}` | Clears the redirect: `{"loser", "winner", "unmerged", "dry_run"}`. The pair is remembered as split (`metadata.distinct_from` on both), so the automatic merge never joins it again. 409 `NOT_MERGED` for an entity that is not merged |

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
  "jobs": {"total": 3, "pending": 1, "running": 0, "completed": 2, "failed": 0},
  "entities": 1,
  "feeds": 2,
  "feeds_active": 1,
  "reminders_pending": 1,
  "resurfacing_candidates": 2
}
```

- `knowledge_objects` counts every object, whatever its status.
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

### `GET /suggest/tags`

### `GET /suggest/mentions`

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

---

## Summary

The REST API supports:

- mention-aware ingestion and retrieval
- editable mentions
- entity resolution and graph navigation
- focus profiles for contextualized behavior
- composition endpoints (briefs, plans, summaries)
