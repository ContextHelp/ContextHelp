# ADR-077 – ctxt Is a Pure dpkms API Client; Instances Resolve to Endpoints

> **Status:** Accepted (2026-09-27)
> **Date:** 2026-09-27
> **Author:** jadb
> **Applies to:** ctxt CLI (every command), dPKMS HTTP and gRPC surface, client endpoint configuration
> **Supersedes:** None
> **Amends:** ADR-075 §2 "Hook hosts" (the CLI stops being a host; see Consequences)
> **Amended by:** ADR-082 §10 (2026-10-16): only the local owner bypasses the inbound entitlement and metering gate; the `admin` role does not
> **Amended by:** ADR-082 §9 (2026-10-16): the PACT holder key is not a token and never comes from config or the environment (future work, gated on the PACT library's published tag); *amended 2026-10-20:* it is a 0600 file under `$XDG_STATE_HOME/ctxt/pact/`, and holder refusals have exit classes (§2)
> **Amended by:** ADR-093 (2026-12-14): profile definitions are instance configuration held and served owner-only by dpkms; ctxt reads them and keeps no copy (§6); `dpkms profile` writes them, an exception to §5
> **Amended by:** ADR-093 (2026-12-18): the owner also writes profile definitions over the API (`ctxt profile create|edit|rm`, under the opt-in `admin:profiles` scope; §6)
> **References:** ADR-023 (authentication and authorization), ADR-056 (unified enqueue API), ADR-066 (ambient capture substrate), ADR-070 (pipeline and index versioning), ADR-071 (embedding index versioning), ADR-074 (same-owner device sync), ADR-075 (external hook surface)
> **Plan:** [`docs/plans/2026-09-27-ctxt-remote-client.md`](../plans/2026-09-27-ctxt-remote-client.md) holds the per-command audit, the endpoint map, the missing endpoints and the phased tasks.

---

## Context

dpkms often runs on another machine: an always-on host reached over a private network, with `server.access: protected` and static bearer tokens (ADR-066 already treats this as the canonical topology). ctxt on the operator's laptop has to work fully against it. Today ctxt reaches its data three different ways:

- **Over HTTP.** `status`, `log`, `upgrade status`, `feed *`, `import *` and `capture [source]` resolve one endpoint (`serverEndpoint`, `cmd/ctxt/cmd/server_endpoint.go:33`; `captureEndpoints`, `cmd/ctxt/cmd/capture.go:289`) and send requests with the configured token. These work remotely.
- **HTTP with a local fallback.** `analyze` (and bare `ctxt <content>`), `capture tabs` and `capture history` try the configured instances, then write into a local database through `localDirectAnalyze` (`cmd/ctxt/cmd/write_gate.go:26`, wired at `analyze.go:230-233`, `capture_tabs.go:322-325`, `capture_history.go:526-529`). The fallback also runs after a 401 or 403 (`internal/idxbridge/analyze.go:78-87`). The user sees "Queued locally; the job will run when the daemon starts" (`analyze.go:264`, `:270`), but when dpkms is remote no daemon ever reads that database. `list --q` searches remotely but opens the local store first (`list.go:137`) and falls back to the local corpus after an auth rejection (`internal/idxbridge/idxbridge.go:309-316`).
- **Straight into the store.** About sixty leaf commands open the storage driver through `newService()` (`cmd/ctxt/cmd/helpers.go:50`). Every one of them, read-only ones included, runs migrations (`helpers.go:72`), loads detectors (`:88`) and caches the default registry manifest (`:96`). With no instance selected they create and fill `db.sqlite` under the data directory (`internal/config/config.go:1080`). A named instance resolves only through local pidfiles (`dbPathForInstance`, `helpers.go:177-201`), so a remote instance can never be selected. The HTTP commands ignore `--instance` altogether (`clientEndpoints`, `helpers.go:109-129`).

The result is three behaviours that depend on which command the operator typed. The worst of them silently puts captured content into a store nobody processes.

Authorization is also missing. The static provider attaches roles to the principal (`internal/auth/static.go:54-59`), but nothing checks them: `Principal.HasRole` (`internal/auth/auth.go:72`) has no caller. Any valid token can install steps, create server-side watches or delete pipelines.

---

## Decision

**ctxt never opens the dpkms store. Every ctxt command reaches dpkms through its API, over one code path, whether dpkms is local or remote. There is no local or remote mode. Instances are names for endpoints (a URL plus a token). dpkms enforces per-route authorization on every request.**

### 1. One client path

- Every ctxt command that reads or changes knowledge calls the dpkms REST API (`/api/v1`) through one client package. ctxt stops importing the storage drivers, the storage factory and the database lock. A dependency test on `./cmd/ctxt` enforces this.
- gRPC stays a dpkms surface for other consumers. ctxt does not use it.

### 2. No fallback, loud failure

There is no local write, local read or local search fallback. Failures map onto kit's exit classes:

| Condition | Exit |
|---|---|
| Nothing answers at the endpoint (dial or DNS failure, or a timeout before connecting) | 70 `PREREQUISITE` |
| TLS failure (untrusted certificate, https to a plain-http port) | 70 `PREREQUISITE`, with a TLS hint |
| 401 or 403 | 5 `UNAUTHORIZED` |
| 404 | 3 `NOT_FOUND` |
| 409, or a policy veto | 4 `CONFLICT` |
| 400 or 422 | 2 `USAGE` |
| 429 | 64 `RATE_LIMITED` (kit's own 429 mapping) |
| 5xx, or a timeout or dropped connection after connecting | 6 `TRANSIENT` |
| Any other status (405, 413, ...) | 1 `GENERIC` |
| PACT holder: the contract does not verify under the configured publisher keys, does not match the request, or has expired (*amended 2026-10-20; applies when the holder is built*) | 5 `UNAUTHORIZED` |
| PACT holder: no usable holder state or key, or the presentation cannot be built (*amended 2026-10-20; applies when the holder is built*) | 70 `PREREQUISITE` |
| PACT: the instance refuses the contract request or the presented request (*amended 2026-10-20; applies when the holder is built*) | the status's row above (401/403 → 5) |

A 401 or 403 always ends the request. It is never retried against another instance.

### 3. Instance → endpoint model

- **Named entries.** A `server.urls` entry takes an optional, unique `name`:

  ```yaml
  server:
    token: <default token>
    urls:
      - name: home
        url: https://dpkms.example.ts.net:7700
        token: <token for home>
      - name: laptop
        url: http://127.0.0.1:8080
  ```

- **Resolution order.** It extends today's `serverEndpoint()` order with the instance selector, which HTTP commands currently ignore:
  1. `--server <url>` pins that URL. The token comes from a `server.urls` entry with the same URL, else `server.token`. This is unchanged.
  2. `--instance <name|port>` or `CTXT_INSTANCE`:
     - first, the `server.urls` entry with that `name`;
     - otherwise, a running local dpkms whose pidfile name or port matches, as `http://127.0.0.1:<port>` with `server.token`;
     - otherwise, exit 70, and the error lists the configured names.
  3. The current-instance state file written by `ctxt instance use`, resolved as in step 2. A stale selection is an error, not a silent fall-through.
  4. The first `server.urls` entry. Other entries are reachable only by name or `--server`.
  5. The default, `http://127.0.0.1:8080`.

  Amended 2026-11-19: `server.urls` is the sole endpoint key; the old step 5, `server.url`, is removed (see below).
- **Layering and `server.url` (amended 2026-11-19).** Config layers (system, user, project `.contexthelp/ctxt.yaml` walking up from the working directory, `-c` paths) merge per leaf through kit's `config.Load`: scalars and lists are replaced, maps are merged. So the closest layer that sets `server.urls` replaces the list whole, and `server.token` layers like any scalar as the default token for entries without their own. `server.url` is removed. kit ignores unknown keys, so a config that still sets it, in any layer, fails to load with `server.url is no longer supported: use server.urls`; dropping it silently would fall back to the default endpoint. Before the amendment `server.urls` won over `server.url` whatever layer set each, so a project's `server.url` silently lost to a user's `server.urls`.
- **No failover.** Every step yields exactly one endpoint. When it can't be dialled, ctxt exits 70. It never tries another `server.urls` entry, because that would write into, or read from, a different corpus.
- **Instance key.** The resolver also returns a key: the entry's name, else the normalized URL. Client-side state (watch records, the browser-history position) is kept per key.
- **Tokens come only from config,** never from flags. This is unchanged. *Amended 2026-10-16 (ADR-082 §9):* when ctxt acts as a PACT holder for an enrolled agent, the holder private key is not a token and is never read from config or the environment; it lives in a file only its owner can read (0600) under `$XDG_STATE_HOME/ctxt/pact/<instance>/`, not the OS keychain and not config. ctxt writes no protocol crypto: it uses the `hop.top/pact-go` module. Future work, gated on that module's published tag.
- **`ctxt instance list | use | current`** shows and selects named endpoints as well as running local instances. `current` prints the resolved URL, the layer that chose it, and whether a token is attached.

### 4. Authorization: route scopes, role bundles

This follows ADR-023's capability model:

- **Every `/api/v1` route declares a required scope** in ADR-023's `verb:resource` grammar, for example `read:objects`, `write:objects`, `delete:objects`, `write:inbox`, `process:inbox`, `sync:registries`, `admin:steps`, `admin:embeddings`, `admin:upgrade`, `admin:audit`.
- **Every gRPC method declares one too,** through a matching interceptor, so gRPC cannot be used to bypass the HTTP checks.
- **The static provider's roles are fixed bundles of scopes:**
  - `admin` holds every scope.
  - `writer` holds every `read:*` and `write:*` scope. It's meant for capture-only devices, and gets no delete, inbox processing or admin scopes.
  - `reader` holds every `read:*` scope.
- A principal without the scope gets 403. A route with no declared scope fails a test, so every new route has to choose one.
- **Private instances** (no auth provider, loopback only) grant every scope, as today.
- **Admin principals bypass the inbound entitlement and metering gate** on entity reads. That gate exists for third-party consumers, not the owner. *Amended 2026-10-16 by ADR-082 §10:* administering an instance is not access to its data, so the bypass belongs to the local owner (principal kind `owner`) alone (`BypassesEntityGate`). A principal holding the `admin` role, IdP-mapped or not, is gated and metered like any other consumer.
- **`GET /api/v1/whoami`** returns the principal ID and its effective scopes, so `ctxt status` and `ctxt instance current` can show who the client is.

### 5. Where each operator command lives

The rule follows the ctxt/dpkms boundary (`docs/dpkms-or-ctxt.md`): ctxt decides intent, and dpkms executes and persists.

- **Commands stay in ctxt and call admin-scoped endpoints when they:**
  - express a decision about what knowledge the instance holds or how it is retrieved, such as the embedding-model lifecycle, registry subscriptions and knowledge lint;
  - or need a component that is only reachable where dpkms runs, such as the embedding provider probe.
- **No command moves to the `dpkms` CLI.** Work that used to run in-process against the database becomes a job the daemon runs behind an admin endpoint.
  - `ctxt upgrade run` calls `POST /api/v1/upgrade/runs`, which accepts a pipeline filter only.
  - The raw SQL `--where` escape hatch is deleted, because the storage schema is not part of the API.
  - `ctxt upgrade plan` and `ctxt upgrade status` stay as reads.
- *Exception (ADR-093, owner decision 2026-12-14):* profile definitions are written by `dpkms profile create|rm` and `dpkms profile schema …`, operator commands that edit the instance's own configuration file where the instance runs; they are not served over HTTP. `dpkms profile` is the first dpkms command that edits that file.

### 6. Brain settings travel with the request

Profile definitions, search strategy, resurfacing and lint thresholds are ctxt configuration. ctxt resolves them locally and sends the values it resolved in the request body, for example `rrf_k`, the weights and pools and `min_score` for search. dpkms applies what it receives. It does not read a second copy of the brain's configuration.

*Amended by ADR-093 (2026-12-14):* profile definitions are instance configuration. dpkms holds them in its own config and serves them owner-only (`GET /profiles`); each row carries the full definition (`slug`, `description`, `tags`, `default`, `mention_namespaces`, `rerank_boosts`, `search_strategy`, `schema`). ctxt reads them from dpkms (`ctxt profile list|view`, `ctxt find --profile`, every command that resolves a profile) and keeps no copy of the definitions: ctxt's config refuses `profile.profiles` with a pointer to `dpkms profile`. A principal that is not the owner cannot read definitions, so ctxt commands that need one exit 5. Which profile a client uses by default is that client's preference (`ctxt profile set|unset`, ctxt's `profile.default`). Clients without ctxt configuration (the browser extension) select one by name and ignore the definition keys. Only per-request search values (`rrf_k`, weights, pools, `min_score`) are still resolved and sent by the client. Profiles have two writers, both inside the instance, and no HTTP write route: the dpkms operator commands on the instance's own config (`dpkms profile create|rm`, `dpkms profile schema …`), and the instance's `aps.profile.*` event subscriber, which writes the config. Both changes reach the running instance through the same reload of the profile section (SIGHUP, sent by `dpkms profile` to an instance reading the file it edited), so they apply without a restart; a reload that would change anything outside the profile section is refused. Search strategy, resurfacing and lint thresholds other than a profile's own fields stay ctxt configuration, as before.

*Amended by ADR-093 (2026-12-18):* the owner also writes definitions over the API. `ctxt profile create|edit|rm` call `POST /profiles`, `PATCH /profiles/{slug}` and `DELETE /profiles/{slug}`, owner-only routes under their own scope, `admin:profiles`, which no capture key or browser session holds by default. Only a profile's name (at create), description, tags and default are writable; a patch carries the row's version (`If-Match`, `412` when it changed) and a delete needs a second call carrying the version the server answered the first with (`428 CONFIRM_REQUIRED`). The instance writes its own config file through the same writer as the event subscriber and puts the file back byte for byte when the reload is refused. ctxt still keeps no copy. ADR-093, "Served profile writes", has the rules.

### 7. Local capture stays local

- Clipboard, watched directories, browser tabs and history, and adapter sources (`ctxt ingest`) are read on the operator's machine. Their results are sent to dpkms over HTTP.
- **Dedup state stays with the client.** Directory-watch file records move out of the dpkms database (`watch_file_records`) into a state file that ctxt owns. It sits under `$XDG_STATE_HOME/ctxt/watch/` and is keyed per resolved instance. It follows the flock-plus-atomic-rename pattern of `internal/ambient/position`.
  - The paths are private to the laptop and mean nothing on the dpkms host.
  - An API for them would couple dpkms to a client concern.
  - dpkms's content-hash dedup after the pipeline stays the safety net.
- **The browser-history capture position is kept per instance** in the same way, so switching instances never skips history the other instance didn't receive.
- **`ctxt watch status` reports the local watcher only:** whether the process is running, the clipboard setting, and per-directory counts and last error.
- `ctxt watch` stops writing watch rows into the dpkms database.

---

## Rationale

- **One path is the only way to make `--instance` mean the same thing for every command.** It is also the only way to make "it worked" mean the content reached the instance the operator chose.
- **The fallback's premise, that a local daemon will pick the work up later, is false in the canonical topology.** For offline work, the answer is a local dpkms instance, which ADR-074's hub topology already describes. A ctxt that sometimes behaves as a second storage engine is not the answer.
- **Scopes on routes, with roles as bundles,** satisfy both ADR-023's capability model and the roles the static provider already issues, with no change to token configuration.
- **Moving knowledge-level decisions server-side would split the brain across two configurations.** Sending the resolved values keeps a single owner.

### Alternatives considered

| Alternative | Verdict | Reason |
|---|---|---|
| Keep the direct-store path for local instances, and use HTTP only for remote ones | Rejected | Two implementations of every command, and `--instance` still means different things. It is also the mode switch the owner ruled out. |
| Keep the local fallback, but make it loud | Rejected | The write still lands in a store the remote daemon never reads. |
| ctxt over gRPC | Rejected | The gRPC surface covers only analyze, jobs, search, object reads and entities (`api/proto`). REST already serves most commands, and ctxt already uses it. |
| Per-token scopes instead of a `writer` role | Deferred | Capture-only devices need a bounded token now. The `writer` bundle provides it; per-token scopes come later. |
| Failover to the next `server.urls` entry on a dial failure | Rejected | The next entry is a different corpus, so a capture or a search would land somewhere the operator didn't choose. |
| Move `upgrade run` to the `dpkms` CLI | Rejected | It needs a shell on the dpkms host. A filter-only admin endpoint keeps the laptop as the control plane and removes raw SQL from the interface. |
| Server-side directory-watch state (an API) | Rejected | It exposes client-private paths to the server and couples dedup to server storage for no gain. |
| Move the whole embedding and registry lifecycle to the `dpkms` CLI | Rejected | It forces an operator shell on the dpkms host for routine knowledge decisions. The provider probe has to run server-side anyway, and ADR-071 made `ctxt embeddings` the operator surface. |

---

## Consequences

### Positive

- Every command works against a remote instance with a token, and `--instance` selects the same target for all of them.
- Nothing in ctxt creates, migrates or fills a database. Read-only commands become read-only.
- An auth failure or an unreachable instance produces a correct, scriptable exit code. There are no false "queued" messages.
- dpkms gets real authorization, and a reader token can no longer change the instance.
- The in-process test fixture and the remote black-box suite exercise the same API that operators use.

### Negative

- **With no reachable dpkms, ctxt does nothing useful.** Offline capture exits 70; the owner accepted this. A local capture buffer on the capture machine (ADR-066) is a separate, later item, and a local dpkms instance (ADR-074) remains an option.
- **About forty endpoints have to be added or widened** before the direct paths can be removed. The plan lists them.
- **Commands that iterate** (bulk delete by filter, compose) make more round trips than an in-process loop did.
- **ADR-075 amendment.** This is the plan's first task:
  - The CLI stops being a hook host. Every covered mutation now runs its before-hooks and writes its outbox rows in the daemon.
  - `exec` hooks come from the daemon host's config, not the laptop's.
  - `ctxt events deliver` loses its "no daemon" purpose and is dropped.
  - ADR-075's first increment must host its `domain.Service` wrappers in the daemon only.
- **The ADR-070 upgrade banner** reads a shadow file next to the local pidfiles (`cmd/ctxt/cmd/root.go:126-130`). Against a remote instance it has to come from the API response instead. The plan covers this.
- **`storage.*` keys in a ctxt-only config file become inert.** `ctxt config validate` reports them.

## Implementation Notes

- **Order.** The plan first amends ADR-075. It then lands the client package, the endpoint resolver and route authorization first. It then removes the local fallbacks, moves commands resource by resource, and finally deletes `newService`, `resolveStoragePath`, `dbPathForInstance`, `write_gate.go` and the `idxbridge` fallbacks.
- **Tests.**
  - ctxt command tests run against an in-process dpkms (`httptest` around the real router on a temporary SQLite).
  - Every test binary goes through `internal/testguard`, and none reaches `127.0.0.1:8080` or `:8081`.
  - External providers use recorded `xrr` cassettes.
- **Operator impact.** Every task is ADR-070 `Operator-Impact: none`. Tasks that change what an operator sees add a `none` row to the release notes.

## References

- [ADR-023 – Authentication and Authorization Model](ADR-023-authentication-authorization-model.md)
- [ADR-056 – Unified Enqueue API](ADR-056-unified-enqueue-api.md)
- [ADR-066 – Ambient Capture Substrate](ADR-066-ambient-capture-substrate.md)
- [ADR-070 – Pipeline and Index Versioning](ADR-070-pipeline-and-index-versioning.md)
- [ADR-071 – Embedding Index Versioning](ADR-071-embedding-index-versioning.md)
- [ADR-074 – Same-Owner Device Sync](ADR-074-same-owner-device-sync.md)
- [ADR-075 – External Hook Surface](ADR-075-external-hook-surface.md)
- [`docs/dpkms-or-ctxt.md`](../dpkms-or-ctxt.md)
