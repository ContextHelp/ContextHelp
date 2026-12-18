# Config and Permissions

## Goal

Run predictable, secure deployments by combining validated configuration, explicit runtime controls, and constrained extension permissions.

## Configuration controls

### Validate and inspect config

```bash
ctxt config path
ctxt config show
ctxt config validate
```

Edit config in default editor:

```bash
ctxt config edit
```

### Layering model

Configuration behavior is layered (defaults, system, user, env, flags). For full details:

- [`docs/configuration-structure.md`](https://github.com/ContextHelp/ContextHelp/blob/next/docs/configuration-structure.md)
- [`docs/environment-variables/README.md`](https://github.com/ContextHelp/ContextHelp/blob/next/docs/environment-variables/README.md)

## Runtime controls

### Server settings

```bash
dpkms serve --port 8080 --grpc-port 9090 --workers 4
dpkms serve --public
dpkms serve --bind loopback   # protected instance kept on this computer
```

The listener ports can also live in `dpkms.yaml` or the environment. The flag wins over the env var, the env var over the file:

| Listener | Flag | Env var | Config key | Default |
|---|---|---|---|---|
| HTTP | `--port` | `CH_SERVER_PORT` | `server.port` | 8080 |
| gRPC | `--grpc-port` | `CH_GRPC_PORT` | `server.grpc_port` | 9090 |
| Cookie bridge (loopback) | `--cookie-bridge-port` | `CH_COOKIE_BRIDGE_PORT` | `server.cookie_bridge_port` | 9377 |

A port set any of these ways is bound exactly; serve exits non-zero when it is busy. `0` takes an OS-assigned port. Only an unset port falls back from a busy default to a free one.

The other serve settings follow the same order (flag, env var, file, default):

| Setting | Flag | Env var | Config key | Default |
|---|---|---|---|---|
| Job workers | `--workers` | `DPKMS_WORKERS` | `server.workers` | 4 |
| HTTP and gRPC bind: `loopback` (127.0.0.1) or `all` (0.0.0.0) | `--bind` | `CH_SERVER_BIND` | `server.bind` | by access class: private `loopback`, protected and public `all` |
| Dev-server CORS | `--dev` | | `server.dev` | false |
| Reminder check interval | `--reminder-interval` | | `server.reminder_interval` | 1m |
| Idle event-stream heartbeat | | | `server.events_heartbeat` | 15s |
| Event outbox retention (how far a `Last-Event-ID` resume reaches) | | | `server.events_retention` | 168h (7 days) |
| Largest `/analyze` or `/pipelines/enqueue` content on a protected or public instance (413 above; private instances have no cap) | | | `server.max_analyze_bytes` | 64 MiB (`0` = unlimited) |
| External steps directory | `--steps-path` | | `steps.path` | `~/.config/contexthelp/steps` |
| Default focus profile | `--profile` | `CTXT_PROFILE` | `profile.default` | the only profile, if one is defined |
| Search history recording | | | `search.history.enabled` | true |

`--bind loopback` (or `server.bind: loopback`) keeps a protected or public instance off the network, for one only this computer uses or one behind a reverse proxy on the same host; its callers still need keys. `all` needs protected or public access, since a private instance authenticates nobody: on a private instance `ctxt config validate` fails and `dpkms serve` refuses to start before any listener binds, naming `server.access`, whether `all` came from the flag, the env var or the file. The check uses the access class after `--public` applies. A `--bind` value other than `loopback` or `all` exits 2. The cookie bridge binds 127.0.0.1 either way. See the access table in [SECURITY.md](../../SECURITY.md#access-classes).

`search.history.enabled` is read by dpkms. Searches a person runs (`ctxt find`, `POST /find`, `GET /search`) are recorded per principal; MCP search tool calls from agents are never recorded. When it is `false`, `ctxt find` and `GET /search` record nothing in search history; entries already stored stay until cleared. Clear your own history with `ctxt history clear` or `DELETE /api/v1/search-history` (all of it, entries recorded with no profile included), or one profile's with `--profile-id <id>` / `?profile_id=<id>`. Every caller, the owner included, clears only its own entries; both need `delete:searches`. The owner alone can clear every principal's history with `ctxt history clear --all-principals` / `?all_principals=true` (one profile's with the profile id too); any other principal is refused with 403 and nothing is removed. Set the option in `dpkms.yaml`, or per run with `dpkms serve -c search.history.enabled=false`; there is no env var.

### Inbound auth, roles and scopes

A private instance (the default: loopback only) needs no credential and grants every scope. A `protected` or `public` instance authenticates every request through an ordered chain of methods, `server.auth.methods`, against the principal registry in its database. Carried credentials (`api_key`, in `Authorization: Bearer` or `X-API-Key`) run before ambient ones (`session`, the web UI cookie) whatever order you list them in. The first match wins and the first refusal ends the request, so a bad key is never rescued by a cookie behind it. An expired or unknown cookie is treated as absent and cleared.

```yaml
server:
  access: protected
  public_url: https://dpkms.example.net   # base of every sign-in link; required unless sign_in is []
  auth:
    methods: [api_key, session]           # default
    sign_in: [invite, link]               # ceremonies that may mint a browser session; default
    keys:                                 # optional: keys declared by hash, for infrastructure as code
      - hash: sha256:3f9c...              # printf %s "$KEY" | sha256sum
        principal: owner
        roles: [reader]                   # narrows the key; default: the principal's roles
        expires: 2027-12-31
```

Keys are created on the dpkms host and stored as hashes. A `protected` or `public` instance's store is access-gated, so the host-side command takes the audited `--maintenance-override` and runs with dpkms stopped:

```bash
dpkms auth key create --principal owner --name "laptop CLI" --maintenance-override   # --expires 720h, or a date
```

The key is printed once. Every principal is a row in the instance database: `owner` is seeded by the schema, and every other principal (a person, a device, a federation peer) gets keys of its own, so one can be revoked without the others. A key holds its principal's role scopes, or fewer when it was narrowed at creation; it never reaches past its principal.

A `protected` or `public` instance refuses to start until the owner holds an active key, or a `server.auth.keys` entry names one. The refusal names `dpkms auth key create --principal owner --maintenance-override`. `server.auth.keys` takes hashes only, for infrastructure as code: a key written in the clear fails `ctxt config validate` and stops `dpkms serve`, naming the entry. A key declared in config cannot sign a browser in, since there is no identity row to bind the session to; use a created key for `ctxt ui open`. `server.public_url` is the base of every invite and sign-in link, so it is required whenever `sign_in` lists `invite` or `link`, which the default does. Set `sign_in: []` on an instance that mints no links.

Every `/api/v1` route and gRPC method requires one scope, except `GET /api/v1/whoami`, which any valid key may call. A route that declares no scope is refused to every key. A role is a fixed bundle of scopes:

| Role | Scopes |
|---|---|
| `admin` | every scope except `signout:ui` and the approval scopes (`request:steward`, `approve:steward`, `approve:shares`). The entity entitlement and metering gate still applies: only the instance owner skips it |
| `writer` | every `read:*` and `write:*` scope |
| `reader` | every `read:*` scope |
| `steward-requester` | `request:steward` |
| `steward-approver` | `approve:steward` |
| `share-approver` | `approve:shares` |

The three approval roles (`steward-requester`, `steward-approver`, `share-approver`) are held beside a verb role and grant one scope each, plus `write:self`. No other role holds their scopes, `admin` included. Administering an instance is not access to its data (ADR-083). Nothing yielded over the API holds more than the caller who asked for it, so only the owner, which holds `admin` and all three approval roles, can give a principal one. An owner key carries the scopes it was minted with: the owner needs a key minted with the approval scopes to approve requests or assign an approval role, and a key narrowed below them decides nothing.

`read:ui` (mint a web UI sign-in link) is a read scope, so every role holds it; a browser session never does, so a session cannot mint another. `signout:ui` (end your own browser session) belongs to browser sessions only: no role holds it.

A principal needs at least one known role; an unknown role on a declared key fails `ctxt config validate` and stops `dpkms serve`. A key without a route's scope gets 403 `INSUFFICIENT_SCOPE` naming the scope. A missing, revoked, expired or invalid key gets 401. `GET /api/v1/whoami` shows the caller's principal, roles and scopes, and how it signed in (`via`: `token`, `session` or `none` on a private instance). It needs no scope: any valid key may ask who it is.

| Scope | Bundles | Routes (under `/api/v1`) and gRPC methods |
|---|---|---|
| `read:objects` | reader, writer, admin | `GET` objects (list, facets, show, related, edges), search, the search graph, entities (list, search, resolve, show, backlinks), aliases, saved searches, search history; `POST /find`; `GET /events`; gRPC `QueryService/*`, `EntityService/*` |
| `read:mcp` | reader, writer, admin | the MCP mount (`/mcp`) |
| `content:generate` | admin | `POST /content`: write text from a scope of knowledge (`ctxt content`) and the MCP `content` tool; the caller must be the owner |
| `content:save` | admin | `options.save` of `POST /content` (`ctxt content --save`): store the result as a private `generated` object; asked on top of `content:generate` |
| `read:inbox` | reader, writer, admin | `GET /inbox`, `inbox/queue` |
| `read:feeds` | reader, writer, admin | `GET /feeds` |
| `read:jobs` | reader, writer, admin | `GET` jobs, `import/{id}`, `importers/runs/{id}`, `capture/recent`; gRPC `JobService/*` |
| `read:registries` | reader, writer, admin | `GET /steps/registries` |
| `read:system` | reader, writer, admin | `GET /system/reminders`; gRPC reflection |
| `write:self` | reader, writer, admin; browser sessions | a principal's own credentials (`ctxt auth`): `GET`, `POST /self/keys`, `DELETE /self/keys/{key}`, `GET /self/identities`, `DELETE /self/identities/{identity}`, `GET /self/sessions`, `DELETE /self/sessions/{session}`, `PUT /self/keys/{key}/policy` (bind one's own key to a share policy); a target that is another principal's is 403 `NOT_SELF`; the approval queue (`ctxt approval`): `GET /approvals`, `GET`, `DELETE /approvals/{id}`, `POST /approvals/{id}/approve`, `/reject`; who sees and decides a request is the request's own rule (see the Approvals section of `docs/api/api-rest.md`); steward grants (`ctxt steward list`, `show`, `revoke`): `GET /steward/grants`, `GET /steward/grants/{id}`, `POST /steward/grants/{id}/revoke`; a grant's steward, its requester, `approve:steward` holders and the owner see and revoke it |
| `read:pipelines` | reader, writer, admin | `GET` pipelines and steps |
| `read:watches` | reader, writer, admin | `GET` watches and watch files |
| `write:objects` | writer, admin | `POST /analyze`, `capture/*`, `import`, `importers/*/run`, `pipelines/enqueue`, `aliases`, `saved-searches`, suggestion approve and reject, `entities/{slug}/pull`; `PATCH /objects/{id}`, `POST /objects/{id}/reprocess`, `POST /edges`; gRPC `AnalyzeService/Analyze` |
| `write:inbox` | writer, admin | `POST /inbox` |
| `write:feeds` | writer, admin | `POST /feeds`, `feeds/sync`, `feeds/{id}/sync` |
| `write:jobs` | writer, admin | `POST /jobs/{id}/retry` |
| `write:system` | writer, admin | `POST /system/reminders/{id}/dismiss` |
| `delete:objects` | admin | `DELETE /objects/{id}` |
| `delete:edges` | admin | `DELETE /edges` |
| `delete:aliases` | admin | `DELETE /aliases/{alias}` |
| `delete:searches` | admin | `DELETE /saved-searches/{name}`, `DELETE /search-history` (the caller's own; `all_principals=true` is the owner's alone) |
| `delete:feeds` | admin | `DELETE /feeds/{id}` |
| `process:inbox` | admin | `POST /inbox/{id}/triage`, `inbox/{id}/discard`, `inbox/clear` |
| `cancel:jobs` | admin | `POST /jobs/{id}/cancel` (`ctxt job cancel`) |
| `sync:registries` | admin | `POST /steps/registries/fetch`, `steps/registries/{url}/update`, `entities/registry-sync` |
| `admin:pipelines` | admin | `POST /pipelines`, `pipelines/{name}/archive`, `pipelines/{name}/unarchive`; `DELETE /pipelines/{name}` |
| `admin:steps` | admin | `POST /steps/install`; `DELETE /steps/{name}` |
| `admin:watches` | admin | `POST /watches`, `watches/{id}/pause`, `watches/{id}/resume`; `PATCH` and `DELETE /watches/{id}` |
| `admin:profiles` | admin (so the owner); never a browser session or a capture key | the instance's profile definitions (`ctxt profile create`, `edit`, `rm`): `POST /profiles`, `PATCH`, `DELETE /profiles/{slug}`; the owner only. Ask for it on a key only to manage profiles from a client such as the browser extension |
| `admin:audit` | admin | `GET /audit-log`, `GET /share/audit` |
| `admin:principals` | admin | the principal registry (`ctxt principal`, `ctxt auth key --principal`): `GET`, `POST /principals`, `GET /principals/{id}`, `POST /principals/{id}/suspend`, `/revoke`, `/links` (a sign-in link); `GET`, `POST /principals/{id}/identities`, `DELETE /principals/{id}/identities/{identity}`; `GET`, `POST /principals/{id}/keys`, `DELETE /principals/{id}/keys/{key}` |
| `admin:shares` | admin; an admin's browser session | the sharing registry (`ctxt share`): `POST /share/invites` (with `audience`; the owner only); `GET`, `POST /share/audiences`, `GET /share/audiences/{audience}`, `PUT`, `DELETE /share/audiences/{audience}/members/{principal}`; `GET`, `POST /share/policies`, `GET`, `PUT /share/policies/{policy}`; `GET /share/templates`, `POST /share/templates/{name}`; `GET`, `POST /share/grants`, `DELETE /share/grants/{grant}`; `GET`, `PUT /principals/{id}/ceiling`; `PUT /share/keys/{key}/policy`. A change by an admin other than the owner that could widen someone's view is answered `202` and waits for approval (`ctxt approval`); the owner's changes apply at once. Only the `admin` role holds it, and an admin's browser session does too: the Sharing page |
| `read:ui` | reader, writer, admin; never a browser session | `POST /ui/login-codes` (`ctxt ui open`) |
| `signout:ui` | browser sessions only | `DELETE /ui/session` |
| `request:steward` | steward-requester; the owner | files a steward grant request (`ctxt steward request`, `POST /steward/grants`) and elevates a web UI browser session into a grant its holder is the steward of (`POST`, `DELETE /steward/grants/{id}/elevate`); the owner files nothing |
| `approve:steward` | steward-approver; the owner | approves and rejects steward grant requests (`ctxt approval approve`, `reject`), sees every steward grant and may revoke any (`ctxt steward list`, `show`, `revoke`) |
| `approve:shares` | share-approver; the owner | approves the `share.change` requests an admin other than the owner files for sharing changes that could widen a view (`ctxt approval approve`); never the requester or anyone the change benefits |

`POST /api/v1/federation/push` needs `write:objects` and, on non-private instances, the key of a principal of kind `peer`; any other principal gets 403 `PEER_REQUIRED`. `/health`, `/healthz` and gRPC health are open.

Two rules hold on every route that yields a credential. Nothing widens: a principal created, an identity bound, a sign-in link or a key minted over the API holds at most the effective scopes of the caller that asked for it, so a narrowed admin key or a browser session cannot mint its way up or take over a more privileged principal (403 `SCOPE_NOT_HELD`; a key scope the principal's roles do not grant is 400 `INVALID_SCOPE`). The owner is protected: only the owner's own key touches the owner's keys, identities and sign-in links over the API; another admin gets 403 `OWNER_PROTECTED`, and `dpkms auth key create --principal owner` on the host stays the way back in.

An administrator never receives another principal's credential. Only the owner can mint a key or a sign-in link, or bind an identity, for a principal other than the caller (`POST /principals/{id}/keys`, `/links`, `/identities`). Only the owner can mint an invite (`POST /share/invites`), a credential for a principal that does not exist yet. For now any other caller gets 403 `CREDENTIAL_FOR_OTHER_PRINCIPAL`, whatever its scopes. A working credential for a principal is that principal's view of the data, and administering an instance is not access to its data. Administrators still create principals, suspend and revoke them, remove their keys and identities and read their credential metadata, and every principal still mints its own keys under `write:self`.

The sign-in ceremonies (`POST /ui/auth/session`, `/ui/invite/session` and `/ui/signin/session`) share one budget per client address: ten attempts a minute, then 429 `RATE_LIMITED` with a `Retry-After`. A ceremony on a request that already carries a live session is refused with 409 `SESSION_ACTIVE`: the browser signs out first. Every ticket is single use; a second redemption is 401 `INVALID_TICKET`.

### Reach dpkms by another host name

dpkms checks the `Host` header of every HTTP request, so a web page
that points its own DNS name at your machine cannot use the API. A
private instance (the default) answers only to `127.0.0.1:<port>` and
`localhost:<port>`, where `<port>` is the port it bound. Any other name
gets `403` with the error code `HOST_NOT_ALLOWED`.

To reach it by another name, list that name under `server.allowed_hosts`:

```yaml
server:
  allowed_hosts:
    - dpkms.lan          # this host on any port
    - 192.168.1.20:8080  # this host on port 8080 only
```

Entries are host names or IP addresses, with an optional port. They are
not URLs: no scheme, path or wildcard.

Protected and public instances check `Host` only when
`server.allowed_hosts` is set, whatever `server.bind` says. Set it to
the names your clients and reverse proxy use; `127.0.0.1:<port>` and
`localhost:<port>` stay allowed.

To open the web UI of a remote instance in a browser, put it behind a
reverse proxy that signs you in and adds the token:
[Put dpkms behind a reverse proxy](../operations/reverse-proxy.md).

### Fetch intranet pages

When dpkms ingests a URL (a captured page, a feed, the links a feed
carries, or a redirect from any of them), it refuses to connect to a
private-network address: loopback, `10/8`, `172.16/12`, `192.168/16`,
unique-local IPv6, link-local (including the cloud metadata address
`169.254.169.254`), CGNAT `100.64/10`, multicast and unspecified
addresses, also in their IPv4-mapped IPv6 form. The job fails with
`fetch refused: <host> is a <range> address` and is not retried. This
stops a capture, or a page it redirects to, from making dpkms reach
the services beside it.

To capture pages from your intranet, allow them by name or by range:

```yaml
fetch:
  allowed_hosts:
    - wiki.corp.example   # exact name, whatever it resolves to
  allowed_cidrs:
    - 10.20.0.0/16        # a range, or a single address
```

`fetch.allow_private: true` turns the block off entirely. Host entries
are exact names: no scheme, port or wildcard. These fetches ignore
`HTTP_PROXY` / `HTTPS_PROXY`. Calls to configured endpoints (providers,
registries, federation peers) are not affected.

A page or feed fetched for a capture (the `url_fetcher` and
`feed_fetcher` steps) and each GitHub API answer are read up to
`fetch.max_response_bytes`, 10 MiB by default. A larger body fails the
job with `response body exceeds <n> bytes` and is not retried; the limit
holds while the body streams, so a page with no declared length is cut
off at the cap rather than read whole:

```yaml
fetch:
  max_response_bytes: 33554432   # 32 MiB
```

### Call the GitHub API

Repository URLs (`url.github.repo`) are read through the GitHub REST API. Without a token the API answers within the reduced anonymous rate budget. Tokens are never written in the config: each key names a secret in the configured [secrets backend](../../ctxt/configuration.md) (with the default `env` backend, the name is the environment variable).

```yaml
github:
  api_url: https://api.github.com   # GitHub Enterprise Server: https://ghe.example/api/v3
  credential: GITHUB_TOKEN          # secret holding the default token
  max_wait: 30s                     # longest sleep out of a rate limit
  accounts:                         # per-account tokens, by repository owner
    - name: work
      credential: GITHUB_TOKEN_WORK
      owners: [acme, acme-labs]
```

| Key | Default | Meaning |
|-----|---------|---------|
| `github.api_url` | `https://api.github.com` | REST API root. |
| `github.credential` | `GITHUB_TOKEN` | Secret holding the default token, used for every owner no account claims. An unset secret means anonymous calls. |
| `github.max_wait` | `30s` | A rate limit (reset time or `Retry-After`) longer than this is not slept out: the job fails with a rate-limit error and the job retry tries again later. |
| `github.accounts[].name` | | Label used in errors; `ctxt import github --star-lists --account <name>` selects the account by it. |
| `github.accounts[].credential` | | Secret holding the account's token. Required. |
| `github.accounts[].owners` | | Repository owners (users or organizations, case-insensitive) the token serves. Required; an owner may belong to one account only. |

`dpkms config validate` rejects a missing credential or owner list, an owner claimed twice, a negative `max_wait` and a non-HTTP `api_url`.

The same client calls the GraphQL API (`/graphql`; Enterprise Server `/api/graphql`, derived from `api_url`) for `ctxt import github --star-lists`. A GraphQL rate limit is slept out or fails like a REST one. GitHub Lists are readable only by their owner, so the account's token must belong to the user whose stars are imported; scope `user` (classic) or the fine-grained equivalent.

### Send write requests from scripts

A `POST`, `PATCH`, `PUT` or `DELETE` that carries a body must send
`Content-Type: application/json`; anything else gets `415` with the error
code `UNSUPPORTED_MEDIA_TYPE`. `curl -d` sends a form type by default, so
add the header:

```bash
curl -X POST http://127.0.0.1:8080/api/v1/inbox \
  -H 'Content-Type: application/json' \
  -d '{"content":"remember this"}'
```

Web pages from other origins cannot change anything: dpkms answers `403`
`CROSS_ORIGIN_REQUEST` to a write whose `Sec-Fetch-Site` or `Origin`
header names another site, including another port on `localhost`. The
web UI served by the instance, the ctxt CLI and the ctxt browser
extension are not affected.

### Browser-extension cookie bridge

`dpkms serve` also listens on `127.0.0.1:9377` (or a free port, printed
as `Cookie bridge listening on ws://…`) for the ctxt browser extension
to sync cookies. `--cookie-bridge-port N` binds exactly `N` instead, and
`0` an OS-assigned port. The extension connects to
`ws://127.0.0.1:9377`, so move the bridge only if the extension is
pointed at the new port too.

Whatever the instance's access class, the bridge accepts only WebSocket
handshakes that come from a browser extension (`chrome-extension://`,
`moz-extension://` or `safari-web-extension://` origin) and name
`127.0.0.1:<port>` or `localhost:<port>` in `Host`.
Web pages, other local tools and clients that send no `Origin` get `403`
`CROSS_ORIGIN_REQUEST`; other host names get `403` `HOST_NOT_ALLOWED`.
`server.allowed_hosts` does not apply to the bridge.

### Web UI sessions

On a protected or public instance the web UI needs a browser session;
`ctxt ui open` signs a browser in (see
[Sign in to the web UI](../workflows/web-ui-sign-in.md)). A private
instance has no sessions.

```yaml
server:
  ui:
    session:
      idle_ttl: 12h   # ends this long after the last request (default 12h)
      max_ttl: 168h   # ends this long after sign-in (default 7 days)
```

`idle_ttl` may not exceed `max_ttl`; negative values fail the config load.

- **Cookie**: `__Host-dpkms_<16 hex>`, named after the `Host` the browser
  used (two instances on one machine get different cookies), `HttpOnly`,
  `Secure`, `SameSite=Strict`, `Path=/`, expiring with the session.
  Browsers keep it only over HTTPS or on `localhost`.
- **Principal**: the principal of the API key that minted the link,
  with its roles. The session ends the moment that key, or the
  principal, is revoked: the store ends it in the same transaction, and
  the next request with the cookie gets `401` and the cookie cleared. A
  key declared in `server.auth.keys` cannot mint a link. For a browser
  signed in through an invite or a sign-in link, the session is bound to
  the `link` identity the redemption created, with the principal's role
  scopes narrowed to the web UI's set. `ctxt principal identity remove`
  on that identity ends the session; revoking the principal also ends it.
- **Scopes**: the key's scopes narrowed to the web UI's set: `read:objects`,
  `read:inbox`, `read:feeds`, `read:jobs`, `read:registries`,
  `read:system`, `delete:objects`, `write:jobs`, `write:self`,
  `admin:shares`, the approval scopes `request:steward`,
  `approve:steward` and `approve:shares`, plus `signout:ui`, which only
  sessions hold. Apart from
  signing itself out, a session never holds a scope its key lacks. A
  reader's session only reads and manages its own credentials. A
  writer's may also retry jobs. An admin gets the whole set except the
  approval scopes; the owner gets all of it. `admin:shares` is the one admin scope in the set, so the owner
  manages sharing from the web UI's Sharing page while a reader's or
  writer's session never holds it. A session never holds
  `read:ui`, so it cannot mint sign-in links. Every other route
  (pipelines, steps, registry changes, watches, the audit log,
  federation, the MCP mount, login links, other writes) answers `403`
  `INSUFFICIENT_SCOPE` naming the scope. `/ws/bus` keeps its own bus
  token and gRPC keeps API keys only; a session cookie opens neither.
  `GET /api/v1/whoami` with the cookie shows the session's scopes and
  times.
- **CSRF**: a request carrying the cookie must come from the instance's
  own pages. Writes need `Sec-Fetch-Site: same-origin` or a matching
  `Origin` (`403` `CROSS_ORIGIN_REQUEST`) and the header `X-Ctxt-CSRF: 1`
  (`403` `CSRF_HEADER_REQUIRED`). Reads sent by another site or another
  port on the host are refused. A request that also carries
  `Authorization` or `X-API-Key` is decided by that key first: a valid
  key lifts these rules, an invalid one is refused whatever the cookie.

`dpkms session list [--all] [--principal P]` and
`dpkms session revoke <id> | --principal P` manage sessions on the server
host. Sessions exist only on `protected` and `public` instances, so both
take the audited `--maintenance-override` and run with dpkms stopped.

### Profile controls

```bash
ctxt profile list
ctxt profile view <name>
ctxt profile set <name>
ctxt profile unset <name>
ctxt profile create <name> [--description <text>] [--tag <tag>]... [--default]
ctxt profile edit <name> [--description <text>] [--tag <tag>]... [--untag <tag>]... [--tags <a,b>] [--default[=false]]
ctxt profile rm <name> --confirm-token=<sha>
```

`create`, `edit` and `rm` write the instance's own config file over the API and need a key
holding `admin:profiles` and the owner. They write only a profile's name (at create),
description, tags and default; its other settings are edited on the instance with `dpkms
profile` or in the file. `edit` writes against the version it read and exits 4 when the
profile changed in between. `rm` goes through the instance's own confirm step: the
instance answers a delete without a version with a confirm token, and the command sends
it back. A change the instance refuses to reload is undone in the file (exit 4).

## Pipeline and extension permissions

### Pipeline governance controls

```bash
dpkms pipeline list --include-archived
dpkms pipeline show <name> --raw
dpkms pipeline step list
dpkms pipeline step registry list
```

### Pipeline overrides

`pipelines.overrides.<pipeline>` in `dpkms.yaml` changes one built-in pipeline. `dpkms config validate` checks every override against the pipelines and the installed steps, and `dpkms serve` refuses to start on the same errors.

| Key | Value |
|---|---|
| `providers.<role>` | Backend for this pipeline only: `llm`, `ocr`, `vision`, `transcription`, `diarization`, `video`, `frames`, `summarization`, `document`. `embedding` is ignored: each embedding model's registry entry decides its provider. |
| `skip_steps` | Step names to drop. Each must be in the pipeline (`dedup` counts when `duplicates.check_similar` adds it). |
| `insert_steps[].step` | Step to insert: a built-in step, or one installed with `dpkms pipeline step install`. |
| `insert_steps[].before`, `insert_steps[].after` | A step in the pipeline once `skip_steps` and earlier inserts apply, named exactly once. Set one or neither; neither appends. |
| `insert_steps[].on_error` | `fail` (default): the object fails and nothing is stored. `continue`: log the failure and pass the object on unchanged. Installed steps only. |
| `insert_steps[].timeout` | Duration that overrides the step's SKILL.md timeout (default 30s). Installed steps only. |
| `insert_steps[].isolation` | `container` runs the step in a container. It never lowers what the step or its registry requires. Installed steps only. |
| `insert_steps[].config` | Map written to the file `DPKMS_STEP_CONFIG_PATH` names and checked against the step's `config_schema`. `config show` prints it, so keep credentials out. Installed steps only. |

Install a step before you name it here, then restart `dpkms serve`. Walkthrough: [Add a custom step (PII masking)](../admin-extensibility/custom-steps.md).

### Registry update policy

```bash
dpkms pipeline step registry autoupdate <registry-url> --enable
dpkms pipeline step registry autoupdate <registry-url> --disable
```

## Permission and isolation policy references

- No plugin system: [`docs/decisions/ADR-078-no-plugin-system.md`](https://github.com/ContextHelp/ContextHelp/blob/next/docs/decisions/ADR-078-no-plugin-system.md)
- External step protocol and isolation: [`docs/decisions/ADR-058-external-step-execution-protocol.md`](https://github.com/ContextHelp/ContextHelp/blob/next/docs/decisions/ADR-058-external-step-execution-protocol.md)

## Operational safeguards

1. Always run `ctxt config validate` (and `dpkms config validate` for `dpkms.yaml`) before rollout.
2. Use explicit registry auto-update policies.
3. Prefer staged pipeline changes plus test enqueue runs.
4. Track runtime flags used in production for reproducibility.

## Story alignment

- Config/admin: `US-0027`, `US-0030`, `US-0031`
- Step/pipeline permissions: `US-0029`, `US-0112`
