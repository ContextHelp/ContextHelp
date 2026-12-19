# ADR-093 – The CLI Is the API: Every Server Capability Is a Command First

> **Status:** Accepted (owner, 2026-12-14)
> **Date:** 2026-12-14
> **Author:** jadb
> **Applies to:** ctxt and dPKMS (every `/api/v1` route, the `ctxt` and `dpkms` command trees, the service layer)
> **Supersedes:** None
> **Amends:** ADR-077 §5 and §6 (profile definitions live in dpkms; `dpkms profile` edits the instance's config), ADR-092 (the extension's routes are backed by commands; `no_hosted_model` on suggest)
> **Amended:** 2026-12-18 (owner decision): profile definitions are also written over REST, under the opt-in `admin:profiles` scope, by the same service as `ctxt profile create|edit|rm` (Implementation Notes, "Served profile writes")
> **References:** ADR-023 (authentication and authorization), ADR-077 (ctxt is a pure dpkms API client), ADR-080 (sharing and per-viewer visibility), ADR-083 (steward access), ADR-084 (no kit command projection), ADR-092 (browser extension on Exo)

---

## Context

ADR-077 made ctxt a pure client of dpkms: every ctxt command reaches the instance over `/api/v1`.
It did not say the reverse, that every route has a command. Routes kept being added for one
client only. The browser extension work (ADR-092) added a dozen of them in `internal/server/http`
(suggestions, related drafts, entity stance, the capture family, recent captures, page
highlights, list items, profiles) with no `ctxt` or `dpkms` command behind them, and a
machine-generated audit of `next` (at 62bd32bf) found 54 routes in the `apiRoutes` table that no command
reaches.

A capability that only HTTP reaches cannot be scripted, tested or inspected from the CLI, has its
business logic inside a handler, and drifts from the commands that cover the neighbouring routes.

The serving layer already exists: `apiRoutes` is "the only place /api/v1 routes are declared"
(`internal/server/http/routes.go`, comment on `apiRoute`); every row is mounted through
`RequireScope`, the capability table closes owner-only routes (`internal/server/http/capabilities.go`),
and a test walks the router. ADR-084 kept that table as the one route surface and did not adopt
kit's command projection.

---

## Decision

**Every server capability is a service function and a `ctxt` and/or `dpkms` command first. The
existing serving layer, the `apiRoutes` table, exposes it through a thin adapter row. No route
exists without a command behind it. A capability reachable only over HTTP is a defect.**

### 1. Shape of a capability

- **Service function.** The behaviour (validation, orchestration, owner-aware shaping of the
  result) lives in `internal/service` and is the same for every caller.
- **Command.** A `ctxt` command (or a `dpkms` command, for operator verbs of the instance)
  calls the route through `dpkmsclient`. ctxt stays a pure API client (ADR-077).
- **Adapter row.** The `apiRoutes` row decodes the request, makes one service call and encodes
  the answer. No business logic, orchestration or DTO shaping in the handler. Transport
  concerns stay in the serving layer: CORS, the cross-origin guard, scope and capability gates,
  owner-only routes, the entity gate wiring, body byte caps (413), the op-digest of the
  request, ETag and `If-Match`.
- **Same path and shape.** Moving an existing handler behind a command changes no REST path,
  status, error code or response shape; the eva contracts pass unmodified. "Delete the
  hand-written handlers" means no handler without a command behind it, not a new wire format.
- ADR-084 stands: commands are served by table rows, not by kit's command projection.

### 2. Enforcement

Every `apiRoutes` row declares exactly one of:

- `CLI`: the command path that reaches it (a ctxt cobra path, or `dpkms:` and a dpkms path), or
- `Exempt`: a typed reason, never free text. `ExemptOwnerWaiver{Group, Until, FollowUp}` for the
  dated waivers of Attachment A, `ExemptPermanent{Category, Reason}` for the permanent
  exemptions of §5. A third kind for rows not yet migrated exists only on a branch while the
  migration is in progress; a test that no such row remains runs before that branch merges.

Tests, all hermetic (the dpkms fixture is in-process):

- **Naming.** Every row has exactly one of `CLI` or `Exempt`, and every `CLI` names a command
  that exists in the ctxt or dpkms cobra tree.
- **Reachability.** The fixture records `(method, route pattern)` and status for each request;
  the command harness attributes the recorded routes to the command it ran. When the whole
  command package runs, every non-exempt row must have been hit by its named command with a
  non-5xx status. It runs unfiltered in CI's unit target (`make ci-test-unit`, `go test ./...`
  with no `-run`) and does not skip under `-short`; a test fails if that target gains a `-run`
  filter or stops covering `./...`.
- **Shrink-only, dated, owned.** The exempt set is pinned in one file, row by row. A new exempt
  row fails; a pinned row that now has a command fails (the pin is deleted in the commit that
  adds the command, so the list only shrinks). Every waiver has an end date after today (an
  expired waiver fails: ship the command or record an owner extension of `Until` in a reviewed
  change; never a skip) and a `FollowUp` that is a plain description of at least three words,
  not a placeholder and without a tracker id. Every permanent exemption has a non-empty reason
  and a category from the closed set of §5; a new category fails.

### 3. Transports

These surfaces are served over REST; gRPC/MCP are added per surface when a client needs them,
through the same service + command, never as a separate implementation.

The four existing gRPC services (analyze, jobs, query, entity; `internal/server/grpc/server.go`)
are outside the reachability guard. Health and the non-table mounts are listed in §5.

### 4. Errors and logs

- **The error code is the contract; message text is not.** A 500 body carries the route's
  existing code and a generic message, `internal error (request id <id>)`, never `err.Error()`.
  No status or code changes.
- **Request id.** The server already sets `X-Request-ID` (`RequestID`,
  `internal/server/http/middleware.go`). A client value is accepted only if it matches
  `^[A-Za-z0-9._-]{1,64}$`; otherwise the server mints a UUID and uses that value everywhere:
  request context, response header, 500 message and log records. A valid client id is echoed
  as before.
- **Classification order** in the shared error table, before any message is made generic:
  `storage.ErrNoViewer` → 500 (a transport bug); `storage.ErrRestrictedViewer` → 403
  `NOT_SHARED`; the route's own sentinels; anything else → 500 with the route's code.
- **Logs.** At error level a classified 500 logs only the error class (`no_viewer`,
  `restricted_viewer`, `sentinel:<Name>`, `unclassified`), the code, the route pattern (never
  the raw path or query) and the request id. The full error text goes only to a debug-level
  record. Store error strings, which can carry user content, are never logged above debug;
  request bodies and draft text are never logged at any level.
- **Scope.** The rule covers every error- and warn-level log call in `internal/server/http`,
  with no exception, guarded by `TestLogNoErrorTextAboveDebug` (go/ast over the package's
  non-test files: an error value or a raw request path on a call above debug fails; there is no
  exemption list).
- **Debug in production.** dpkms logs at warn unless run verbose (`logger.InitWithWriter`,
  `internal/logger/logger.go`), so debug is off by default; turning it on is an operator action
  on one instance, and nothing in this repo ships debug output off-host or keeps it longer than
  other logs (stderr only; a supervisor's log file is the operator's).
- **Remaining 500 sites.** Handlers outside the migrated routes that still put error text in a
  500 body, and `GET /search`'s 400 with internal text, are one dated waiver, Attachment B. It
  covers 500 body text only, not log calls. The string backstop in `WriteError`
  (`internal/server/http/errors.go`), which turns an `ErrRestrictedViewer` text in a 500 into
  403, stays until that waiver's site list is empty, and is deleted with it.

### 5. Permanent exemptions

Each of these keeps its route without a command. Nothing else is permanently exempt.

| Category | Routes | Reason |
|---|---|---|
| Federation peer push | `POST /federation/push` | Instance-to-instance protocol sent by `dpkms serve`; a command would be a CLI speaking the peer protocol to itself. |
| UI browser session and login codes | `DELETE /ui/session`; `POST /ui/auth/session` (mounted outside the table) | Browser cookie session lifecycle; `ctxt ui` already mints the login code. |
| MCP | `ANY /mcp`, `ANY /mcp/` | An agent protocol with its own tool dispatch. |
| Steward elevation | `POST /steward/grants/{id}/elevate`, `DELETE /steward/grants/{id}/elevate` | Browser-session only by design (ADR-083; `cmd/ctxt/cmd/steward.go`: "no command elevates"; `internal/server/http/handlers_steward_elevate.go`: "An API credential never elevates"); a CLI path would weaken that boundary. |

Mounts outside `apiRoutes` are not capabilities and not exemptions: `/health`, `/healthz`,
`/manifest.json`, the UI static assets (`/ui`, `/ui/*`) and the access protocol routes
(`mountAccessRoutes`: `/profile`, `/access/{business}`, `/obligations`, `/.well-known/bos-peer`).

Obligations are not an exemption (amended 2026-12-18). The owner applies them through a row of
the table, `POST /api/v1/obligations`, whose command is `ctxt obligation apply`. That row is
distinct from the access authority's mount (`POST /bos/v1/obligations`): it runs as the
operator (holds, releases and erasures recorded with source and actor `operator`, never
`bos`), keeps its own id space (obligation records are keyed by origin and id), cannot release
a hold the authority placed (the authority can release the operator holds it places), and
refuses a browser session. Reading an obligation's status,
`GET /bos/v1/obligations/{id}`, stays on the access mount only and answers the authority's
obligations alone; the owner has no status route or command yet.

### 6. Hosted models from the CLI

- **Refused by default.** `ctxt related --draft` sends `no_hosted_embedding: true`, and
  `ctxt suggest … --draft` sends `no_hosted_model: true`. Only `--allow-hosted` drops the field.
- **`no_hosted_model`** is an additive optional request field (bool, default false) on
  `POST /suggest/tags` and `POST /suggest/mentions`. When true the server never sends the draft
  to a hosted model and answers match-only, deterministically; the POST answer's `model` is then
  `"none"`, the model the draft was sent to. A local model is unaffected. There is no
  probe-then-refuse path on the client.
- **Disclosure.** With `--allow-hosted` the CLI first calls `GET /suggest/tags` with a fixed
  constant `q` (never any part of the user's input) and prints the reported `model` and
  `embedding` kinds to stderr before sending the draft. Without it, the CLI prints that hosted
  models were not allowed for the command and never claims the server has one.
- **Version skew fails closed.** A CLI that sends `no_hosted_model` to a dpkms without the field
  gets 400 (strict decode) and exits 2 with a message naming the field; no draft is sent.
- **Spend.** CLI calls are not counted against the extension's per-browser daily limits
  (ADR-092 rule 27), and dpkms has no per-tenant or server-wide cap (owner decision,
  2026-12-12). The CLI widens reach (any owner-token script), not kind.

### 7. Sensitive text is never only on argv (standing rule)

- Draft and content text (suggest prefix and draft, related draft title and content, capture
  title, note, selection, content, element contents (`--elements-file`, `--content-file`), item
  fields, list query) and `auth_state` are accepted only
  from a file (`--*-file F`) or stdin (`-`). No flag takes them as an argv value. URLs, ids,
  selectors, slugs and enum values stay argv; each URL-taking command's help says a URL is kept
  in shell history and offers `--url-file`.
- No telemetry or extension layer records argv or flag values. ctxt's telemetry sink is a no-op
  today (`tel`, `cmd/ctxt/cmd/root.go`); whoever lands a real backend behind it adds the test
  that it records no argv.

---

## Rationale

- **One behaviour for every client.** With the logic in a service function and a command over it,
  the extension, the CLI, scripts and tests get the same answers; the handler cannot drift.
- **Observed, not declared.** A naming check alone would accept a command that never calls its
  route. Recording which command reached which route, and failing unreached rows, makes the rule
  a fact of the test run.
- **Waivers are honest debt.** Moving all 54 routes at once would stall the extension. The
  routes the extension calls move now; the rest are waived by the owner explicitly, each dated
  and described, and the list can only shrink.
- **Transport is separate from capability.** Requiring gRPC or MCP for every surface would add
  implementations nobody calls. A transport added later goes through the same service and
  command.
- **Error text is not an interface.** Internal text in a 500 leaks store details and user
  content, and clients that display it bind to wording. The code already carries the contract.
- **Not chosen:** kit's command projection (ADR-084, unchanged: second error envelope, unknown
  query parameters dropped, routes outside the table); a separate CLI implementation beside the
  handlers (two code paths for one capability).

---

## Consequences

### Positive
- Every capability can be scripted and tested from `ctxt` or `dpkms`.
- Handlers shrink to decode, call, encode; owner-aware shaping is tested once, in the service.
- The REST-only debt is listed, dated and enforced by a test that fails on expiry.
- No 500 body or error-level log carries internal or user text.

### Negative
- Each new route costs a command, a client method and command-level tests.
- Clients that display `message` (the extension does) show the generic text instead of the cause.
- The reachability test needs the whole command package to run unfiltered.

### Neutral or Considerations
- Waiver end dates are commitments: an expired one fails CI until the command ships or the owner
  extends it in a reviewed change.
- The exact wire schema of the four additive `GET /profiles` keys is under Implementation Notes.

---

## Implementation Notes

The extension's routes, each backed by a command (same path and shape):

| Route | Command |
|---|---|
| `GET` / `POST /suggest/tags`, `GET` / `POST /suggest/mentions` | `ctxt suggest tags`, `ctxt suggest mentions` (`--draft` for POST) |
| `POST /related` | `ctxt related --draft` |
| `GET /objects/{id}/related` | `ctxt related <object-id>` |
| `GET /entities/{slug}/stance` | `ctxt entity stance <slug>` |
| `POST /capture/page`, `/capture/selection`, `/capture/element`, `/capture/item`, `/capture/preview` | `ctxt capture page`, `selection`, `element`, `item`, `preview` |
| `GET /capture/recent` | `ctxt capture recent` |
| `GET /captures` | `ctxt capture highlights <url>` |
| `GET /lists/{id}/items` | `ctxt items <list-id>` |
| `GET /profiles` | `ctxt profile list`, `ctxt profile view` |
| `GET /events` (SSE, served as is) | `ctxt events --follow` |
| `GET /tags` | `ctxt tags` |
| `GET` / `DELETE /search-history` | `ctxt history list`, `ctxt history clear` |
| `POST /inbox`, `POST /analyze`, `PATCH /objects/{id}` (stance, `If-Match`) | `ctxt capture --inbox`, `ctxt capture` / `ctxt analyze`, `ctxt edit --stance` |

- `GET /profiles` (owner-only) carries, per row and beside `slug`, `description`, `tags`,
  `default`, four additive keys, and `etag`, the row's version (amended 2026-12-18; see
  "Served profile writes"). No `omitempty`: every key is always present and inherit
  sentinels are carried verbatim; only the client's search resolver interprets them.

  ```json
  {
    "mention_namespaces": ["string"],
    "rerank_boosts": {"<entity type>": 1.5},
    "search_strategy": {
      "mode": "",
      "rrf": {"k": 0, "fts_weight": 0, "vector_weight": 0},
      "candidate_pool": {"fts": 0, "vector": 0},
      "min_score": -1
    },
    "schema": {
      "version": 0,
      "entity_types": [],
      "topic_vocabulary": [],
      "classification_rules": [{"pattern": "string", "type": "string"}]
    }
  }
  ```

  | Key | JSON type | Unset / inherit encoding |
  |---|---|---|
  | `mention_namespaces` | array of string | `[]`, never `null` |
  | `rerank_boosts` | object, string → number | `{}`, never `null`; 1.0 = no boost |
  | `search_strategy.mode` | string: `""`, `fts`, `vector`, `hybrid` | `""` = inherit |
  | `search_strategy.rrf.{k,fts_weight,vector_weight}` | integer, number, number | `0` = inherit |
  | `search_strategy.candidate_pool.{fts,vector}` | integer, integer | `0` = inherit |
  | `search_strategy.min_score` | number | negative or `0` = inherit; carried verbatim, so `-1` and `0` stay distinct |
  | `schema.version` | integer | `0` when no schema |
  | `schema.entity_types`, `schema.topic_vocabulary` | array of string | `[]`, never `null` |
  | `schema.classification_rules` | array of `{pattern, type}` | `[]`, never `null` |

  The definitions have three writers, all inside the instance and all reaching the running
  instance through one reload of the profile section:
  - `dpkms profile create|edit|rm` and `dpkms profile schema add-*|remove-*`, operator commands
    that edit the instance's own config file, then ask a running instance that reads it to
    reload (SIGHUP).
  - The instance's `aps.profile.*` event subscriber, which creates, updates and removes
    definitions from aps profile events.
  - The served writes below (`ctxt profile create|edit|rm` and the routes they call).

  The subscriber and the served writes share one profile writer in the running instance:
  under one lock it checks the request's precondition, edits the file, reloads, and when the
  reload is refused puts the file back byte for byte, so the file never holds a definition
  the instance did not accept. The operator commands run in another process and keep their
  own behaviour: a refused reload leaves the file written and the command exits 1.

  The reload changes only the profile section: a reload that would change anything else is
  refused, and one whose profile section does not validate keeps the current config. `GET
  /profiles` and suggest read the profiles from the current config snapshot per request, so
  a request already running finishes on the profiles it started with. After a hand edit of
  the file, `dpkms reload` triggers the same reload; it and `dpkms profile` report the
  outcome the instance records beside its pidfile. Reloading is a local operator command,
  with no HTTP or gRPC route.

### Served profile writes (amended 2026-12-18)

The owner may create, edit and delete profiles from a client (the browser extension), with
these measures:

| Route | Command | Answer |
|---|---|---|
| `POST /profiles` | `ctxt profile create <name> [--description] [--tag]… [--default]` | `201`, the row, `ETag` |
| `PATCH /profiles/{slug}` | `ctxt profile edit <name> [--description] [--tag]… [--untag]… [--tags] [--default[=false]]` | `200`, the row, `ETag` |
| `DELETE /profiles/{slug}` | `ctxt profile rm <name>` | `204` |

- **Scope.** All three need `admin:profiles`, a scope of its own: `write:objects` must not let
  a capture key rewrite instance config. It is in the `admin` bundle (so the owner holds it),
  mintable on a key, and in no browser session's scopes and no capture key's base set: the
  extension asks for it only when the user first manages profiles (ADR-092 rule 9). The routes
  are owner-only (capability table): any other principal gets `403 NOT_SHARED`, whatever its
  scopes, as for `GET /profiles`.
- **Fields.** Only `name` (create only, the profile name rule), `description`, `tags` and
  `default` are writable. The body is decoded strictly: any other key (endpoints, providers,
  credentials, boosts, search strategy, schema, mention namespaces, or `name` on a patch) is
  `400 INVALID_REQUEST` and nothing is written. A patch names only the fields it changes and
  leaves every other key of the entry alone; `tags` replaces the whole set. Tags follow the
  typed-tag rule (one tag per value, control, bidirectional and invisible characters refused,
  at most 100, repeats dropped by the tag comparison); a description holding a control
  character, a line break included, is refused.
- **Version.** A row's version is a content hash of the row as served (SHA-256 of its JSON
  without the hash, first 16 bytes, hex). `GET /profiles` rows carry it as `etag`; create and
  patch answer it in the `ETag` header, quoted. A patch with `If-Match` of another version is
  `412 PRECONDITION_FAILED` naming the current one, and nothing is written; without
  `If-Match` it applies to the current version. `ctxt profile edit` always sends the version
  it read, so two concurrent edits of one profile write once and answer the other `412`.
- **Delete confirm step, held by the server.** A delete without `If-Match` deletes nothing: it
  is `428 CONFIRM_REQUIRED` with the profile's current version as `details.confirm_token`
  (and in `ETag`). The delete applies only when sent again with `If-Match: <token>`; a token
  for an older version is `412`. No state is kept between the two calls, and a client cannot
  delete a profile it has not just seen. `ctxt profile rm` keeps kit's typed
  `--confirm-token` like every destructive command, then makes both calls; the extension
  shows its own confirm before the second.
- **Layers.** Only the instance's own config file is written: the file `dpkms serve` was
  given with `--config`, else `CTXT_CONFIG`, else the user config file. A profile another
  config layer defines is `409 PROFILE_NOT_IN_LAYER`. A write the rest of the cascade would
  overrule (another file sets the default) is `409 DEFAULT_OVERRULED`. Setting `default`
  clears the mark from every other profile in the file, as `dpkms profile edit --default`.
- **Failures.** An existing name is `409 PROFILE_EXISTS`; an absent one `404 NOT_FOUND`; a
  reload the instance refuses is `409 RELOAD_REFUSED`, the file restored byte for byte; a
  config file (or its directory) the process cannot write, a read-only mount, or an instance
  holding its config fixed is `503 CONFIG_NOT_WRITABLE`, nothing written. Messages are fixed
  text and never quote a path or a value from the file.
- **Transports.** REST only (§3); no gRPC. No migration: the config file stays the only copy
  of a definition.

- Each migrated route gets a CLI↔REST parity test and, where the answer is owner-aware, the
  owner and non-owner cases through the CLI.
- Error mapping moves to a per-route table (route → ordered sentinels → status, code), not one
  global map, so routes that answer the same sentinel differently keep their answers. A golden
  test pinning `(status, code)` for every error case of the migrated routes lands before any
  handler is refactored.
- The pinned exemption file and Attachment A hold the same rows; a change to one changes the
  other in the same commit.

---

## Attachment A – Owner waivers (dated, shrink-only)

Machine-generated from the route table: the `apiRoutes` rows of `next` (at 62bd32bf) that no command reaches,
minus the routes the extension calls (migrated now) and the permanent exemptions of §5. Paths are
under `/api/v1`.

| Group | Follow-up | End date |
|---|---|---|
| W-ent | ctxt find --graph, ctxt entity pull, ctxt registry sync, pending, approve, reject over the entity routes | 2027-02-28 |
| W-imp | ctxt import dropbox server-run mode, ctxt import status | 2027-02-28 |
| W-rem | ctxt remind system list, dismiss over the system reminder routes | 2027-02-28 |
| W-watch | ctxt watch server add, list, show, edit, rm, pause, resume, files over /watches | 2027-03-31 |
| W-alias | ctxt alias add, list, show, rm over /aliases | 2027-02-28 |
| W-saved | ctxt search save, list, show, rm over /saved-searches | 2027-02-28 |
| W-share | ctxt share ticket, share audience, share grant, share ceiling, auth key policy commands over the sharing routes | 2027-03-31 |
| W-share-ds | ctxt auth delete-self and ctxt auth subscriptions list, rm over the self routes | 2027-01-31 |

The sharing commands (W-share, W-share-ds) each get their own security review; `ctxt auth
delete-self` asks for explicit confirmation (or `--yes`) and takes no secret on argv.

| # | Method | Pattern | Group | Until |
|---|---|---|---|---|
| 1 | GET | `/search/graph` | W-ent | 2027-02-28 |
| 2 | POST | `/entities/{slug}/pull` | W-ent | 2027-02-28 |
| 3 | POST | `/entities/registry-sync` | W-ent | 2027-02-28 |
| 4 | GET | `/entities/registry-pending` | W-ent | 2027-02-28 |
| 5 | POST | `/entities/registry-pending/approve` | W-ent | 2027-02-28 |
| 6 | POST | `/entities/registry-pending/reject` | W-ent | 2027-02-28 |
| 7 | POST | `/importers/dropbox/run` | W-imp | 2027-02-28 |
| 8 | GET | `/importers/runs/{id}` | W-imp | 2027-02-28 |
| 9 | GET | `/system/reminders` | W-rem | 2027-02-28 |
| 10 | POST | `/system/reminders/{id}/dismiss` | W-rem | 2027-02-28 |
| 11 | POST | `/watches` | W-watch | 2027-03-31 |
| 12 | GET | `/watches` | W-watch | 2027-03-31 |
| 13 | GET | `/watches/{id}` | W-watch | 2027-03-31 |
| 14 | PATCH | `/watches/{id}` | W-watch | 2027-03-31 |
| 15 | DELETE | `/watches/{id}` | W-watch | 2027-03-31 |
| 16 | POST | `/watches/{id}/pause` | W-watch | 2027-03-31 |
| 17 | POST | `/watches/{id}/resume` | W-watch | 2027-03-31 |
| 18 | GET | `/watches/{id}/files` | W-watch | 2027-03-31 |
| 19 | POST | `/aliases` | W-alias | 2027-02-28 |
| 20 | GET | `/aliases` | W-alias | 2027-02-28 |
| 21 | GET | `/aliases/{alias}` | W-alias | 2027-02-28 |
| 22 | DELETE | `/aliases/{alias}` | W-alias | 2027-02-28 |
| 23 | POST | `/saved-searches` | W-saved | 2027-02-28 |
| 24 | GET | `/saved-searches` | W-saved | 2027-02-28 |
| 25 | GET | `/saved-searches/{name}` | W-saved | 2027-02-28 |
| 26 | DELETE | `/saved-searches/{name}` | W-saved | 2027-02-28 |
| 27 | POST | `/share/signup-tickets` | W-share | 2027-03-31 |
| 28 | GET | `/share/signup-tickets` | W-share | 2027-03-31 |
| 29 | DELETE | `/share/signup-tickets/{id}` | W-share | 2027-03-31 |
| 30 | GET | `/self/subscriptions` | W-share-ds | 2027-01-31 |
| 31 | DELETE | `/self/subscriptions/{topic}` | W-share-ds | 2027-01-31 |
| 32 | DELETE | `/self` | W-share-ds | 2027-01-31 |
| 33 | GET | `/share/audiences/{audience}` | W-share | 2027-03-31 |
| 34 | GET | `/share/grants` | W-share | 2027-03-31 |
| 35 | GET | `/principals/{id}/ceiling` | W-share | 2027-03-31 |
| 36 | PUT | `/share/keys/{key}/policy` | W-share | 2027-03-31 |
| 37 | PUT | `/self/keys/{key}/policy` | W-share | 2027-03-31 |

37 rows: 3 end 2027-01-31, 18 end 2027-02-28, 16 end 2027-03-31.

## Attachment B – 500 message text (dated, shrink-only)

| Entry | Covers | Follow-up | End date |
|---|---|---|---|
| W-500 | Handler functions outside the migrated routes that still put error text in a 500 body, plus `GET /search`'s 400 with internal text (`Search`, `internal/server/http/handlers_search.go`) | generic message and request id in every remaining 500 body and the search 400; then remove the string backstop | 2027-03-31 |

The site list (handler file and function, no line numbers) is generated from the pinned waiver
in `internal/server/http/exemptions_pinned.go`, which `TestMessageTextWaiver` checks against the
code. A new site fails; a pinned site that no longer passes error text fails (delete the pin in
the same commit). When the list is empty the entry and the `WriteError` string backstop are
deleted. It covers no log calls (§4).

62 handler functions:

| # | File | Function |
|---|---|---|
| 1 | `handlers_aliases.go` | `writeAliasError` |
| 2 | `handlers_audit_log.go` | `ListAuditLog` |
| 3 | `handlers_edges.go` | `CreateEdge` |
| 4 | `handlers_edges.go` | `ObjectEdges` |
| 5 | `handlers_edges.go` | `DeleteEdges` |
| 6 | `handlers_entities.go` | `ListEntities` |
| 7 | `handlers_entities.go` | `GetEntity` |
| 8 | `handlers_entities.go` | `ResolveEntity` |
| 9 | `handlers_entities.go` | `EntityBacklinks` |
| 10 | `handlers_entity_pull.go` | `PullEntity` |
| 11 | `handlers_entity_pull.go` | `SyncRegistryEntities` |
| 12 | `handlers_expiry.go` | `SetObjectExpiry` |
| 13 | `handlers_expiry.go` | `ClearObjectExpiry` |
| 14 | `handlers_federation.go` | `FederationPush` |
| 15 | `handlers_feeds.go` | `CreateFeed` |
| 16 | `handlers_feeds.go` | `ListFeeds` |
| 17 | `handlers_feeds.go` | `SyncFeed` |
| 18 | `handlers_feeds.go` | `DeleteFeed` |
| 19 | `handlers_holds.go` | `ListHolds` |
| 20 | `handlers_holds.go` | `PlaceHold` |
| 21 | `handlers_holds.go` | `ReleaseHold` |
| 22 | `handlers_import.go` | `CreateImport` |
| 23 | `handlers_inbox.go` | `ListInbox` |
| 24 | `handlers_inbox.go` | `ListInboxQueue` |
| 25 | `handlers_inbox.go` | `ClearInbox` |
| 26 | `handlers_inbox.go` | `writeInboxItemError` |
| 27 | `handlers_jobs.go` | `ListJobs` |
| 28 | `handlers_jobs.go` | `RetryJob` |
| 29 | `handlers_pages.go` | `ListPages` |
| 30 | `handlers_pages.go` | `GetPage` |
| 31 | `handlers_pages.go` | `RefreshPage` |
| 32 | `handlers_pipelines.go` | `CreatePipeline` |
| 33 | `handlers_pipelines.go` | `ListPipelines` |
| 34 | `handlers_pipelines.go` | `DeletePipeline` |
| 35 | `handlers_pipelines.go` | `ArchivePipeline` |
| 36 | `handlers_pipelines.go` | `UnarchivePipeline` |
| 37 | `handlers_registries.go` | `FetchRegistry` |
| 38 | `handlers_registries.go` | `UpdateRegistry` |
| 39 | `handlers_registries.go` | `ListRegistries` |
| 40 | `handlers_registry_pending.go` | `ListPendingEntities` |
| 41 | `handlers_registry_pending.go` | `pendingAction` |
| 42 | `handlers_retrieve.go` | `Retrieve` |
| 43 | `handlers_search.go` | `Search` |
| 44 | `handlers_search_graph.go` | `SearchGraph` |
| 45 | `handlers_share_audit.go` | `ListShareAudit` |
| 46 | `handlers_stats.go` | `Stats` |
| 47 | `handlers_steps.go` | `ListSteps` |
| 48 | `handlers_steps.go` | `InstallStep` |
| 49 | `handlers_steps.go` | `UninstallStep` |
| 50 | `handlers_system.go` | `ListReminders` |
| 51 | `handlers_system.go` | `DismissReminder` |
| 52 | `handlers_topic_index.go` | `GetTopicIndex` |
| 53 | `handlers_topic_index.go` | `GetTopicEntries` |
| 54 | `handlers_topic_index.go` | `RebuildTopicIndex` |
| 55 | `handlers_watches.go` | `CreateWatch` |
| 56 | `handlers_watches.go` | `ListWatches` |
| 57 | `handlers_watches.go` | `GetWatch` |
| 58 | `handlers_watches.go` | `UpdateWatch` |
| 59 | `handlers_watches.go` | `DeleteWatch` |
| 60 | `handlers_watches.go` | `PauseWatch` |
| 61 | `handlers_watches.go` | `ResumeWatch` |
| 62 | `handlers_watches.go` | `ListWatchFiles` |

---

## References

- ADR-077 (ctxt is a pure dpkms API client; §5 and §6 amended by this ADR)
- ADR-084 (no kit command projection; stands)
- ADR-092 (browser extension; amended by this ADR)
- ADR-083 (steward access; elevation is browser-session only)
- `internal/server/http/routes.go` (`apiRoutes`), `internal/server/http/capabilities.go`
