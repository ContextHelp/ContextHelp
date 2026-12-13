# ADR-092 – Browser Extension on Exo: Chrome MV3 Side Panel, Worker-Only HTTP

> **Status:** Proposed
> **Date:** 2026-12-12
> **Author:** jadb
> **Applies to:** ctxt (browser extension under `extensions/browser/`), dPKMS (capture and
> lookup HTTP surface only)
> **Supersedes:** `docs/plans/2026-03-13-P420-browser-extension.md` (WXT plan)
> **References:** ADR-023 (authentication), ADR-056 (unified enqueue API), ADR-066 (ambient
> capture substrate), ADR-077 (ctxt is a pure dpkms API client), ADR-078 (no plugin system),
> ADR-080 (sharing and per-viewer visibility), ADR-081 (capture URL hygiene)

---

## Context

The browser is where most knowledge is met and least of it is kept. US-0207
(`docs/stories/capture/US-0207-web-tab-capture.md`) asks for page, selection and element
capture from a browser extension. The March plan
(`docs/plans/2026-03-13-P420-browser-extension.md`) proposed a cross-browser WXT build with a
popup, a cookie bridge and site adaptors. Its server half partly landed; its client never did.

**Server state, checked against the code.** The story says the `/api/v1/capture/*` endpoints
are not built. That is out of date. `internal/server/http/handlers_capture.go` serves
`POST /api/v1/capture/page`, `/selection`, `/element` and `GET /api/v1/capture/recent`, routed
with write/read scopes. The bodies carry `url`, `title`, content, `pipeline`, `auth_state`,
expiry and encryption fields; they do not carry hints, note, profile, source key, idempotency
key or stance. Without an explicit pipeline, page capture defaults to `url.generic` and
selection and element to `text.default`. The `web.page`, `web.selection` and `web.element`
pipelines the story names do not exist outside a test fixture.

**What changed since March.** Two new stories set the v1 scope beyond plain capture:

- US-0423, stance highlights: every capture can carry the reader's stance; highlights are
  repainted on revisit and the stance can be changed in place.
- US-0424, capture assist: suggested tags and mentions, autocomplete, related objects and
  seen-before at capture time, several captures staged from one page and sent as a batch, a
  preview of what will be ingested, and a profile switch.

List and grid item capture (US-0425) and a later knowledge dashboard inside the extension
(US-0426) follow the same design and must not need a rework of v1.

**Framework.** Exo is a browser-extension framework with a library tier on top of WXT and a
framework tier (`@exo/cli` scaffold and gates, `@exo/splice` page models, `@exo/storage`,
`@exo/jobs`, `@exo/messaging`, `@exo/permissions`, `@exo/adapter-react`, `@exo/testing`,
`@exo/e2e`). Its framework tier answers problems the March plan solved by hand: typed
cross-context RPC, durable jobs across service-worker eviction, runtime permission grants, a
permission-count gate. `@exo/*` is not published to a registry yet.

**Deliberate drift from US-0207.** The extension does not implement the story as written:

- **Element capture.** The story sends outerHTML plus a screenshot. Here an element is
  markdown plus a stable CSS selector, no screenshot: markdown is what pipelines ingest, and a
  screenshot adds a binary upload path and blob size for little search value.
- **Pipelines.** The story names `web.page`, `web.selection`, `web.element`. Here captures use
  generic pipelines (`url.generic`, `text.default`, `url.repo` for code hosts): extraction runs
  in the browser on the rendered page, so the server needs no web-specific pipelines.
- **`auth_state`.** The story reports the session's auth state. Here the field is wired and
  fixed to `unknown`: cookies are never sent, and detecting auth state reliably needs a cookie
  bridge, which is out of scope.
- **Server location.** The story assumes localhost. Here local and remote dpkms are both
  supported: owners run remote instances (ADR-066, ADR-077), and the extension is one more API
  client.

---

## Decision

**ctxt ships a Chrome MV3 extension built on the Exo framework tier. Its only surface is one
full-height side panel; the service worker is the only HTTP caller; extraction and redaction
happen in the browser; stance is a typed server-side field; suggestions and related objects
are computed by the server. The extension is a self-contained package under
`extensions/browser/` that talks to dpkms only over `/api/v1`.**

### Framework and target

1. **Exo framework tier.** Scaffold, build, gates (`exo check --strict`) and runtime primitives
   come from Exo. App code stays bundler-portable: no `@exo/cli` imports at runtime, so a move
   to the library tier on WXT is a build change, not a rewrite.
2. **Chrome MV3 only.** Firefox, Safari and Edge are out of v1. No MV2 build.

### Surface

3. **One side panel, no popup.** The toolbar button opens the Chrome side panel
   (`openPanelOnActionClick: true`). The panel holds the capture form for every kind, pending
   captures, "this page" (existing captures, stance filter, backlinks) and search. In-page UI is
   limited to the selection card, the capture-mode toolbar, highlights with their hover card and
   the ingest preview outline.
4. **Stage, then submit.** Capture gestures stage pending captures in IndexedDB. Nothing
   leaves the browser until the user submits ("Capture N"); pending captures survive panel
   close and worker eviction.

### Contexts and transport

5. **Worker-only HTTP.** The background service worker owns the HTTP client, bearer token,
   offline queue and retries (`@exo/jobs`, idempotency key per submission). Pages reach it
   through typed `defineService` RPC; no ad-hoc `runtime.sendMessage`.
6. **Pages own SSE.** The one exception to rule 5: an open extension page holds the
   `EventSource` for live job and object events. The worker never holds a stream; with no page
   open it polls job status on alarms.
7. **Client-side redaction.** Before any payload leaves the worker, including suggestion
   requests, the default rules of `internal/ambient/redact` run in TypeScript with the same
   replacement strings, plus user patterns. Redaction tags, never blocks.
8. **Runtime host grants.** Install-time permissions stay at `storage`, `alarms`,
   `contextMenus`, `sidePanel`. `tabs` is granted when the user enables page lookups;
   `scripting` and host access per origin on first capture there. Content scripts are
   registered at runtime per granted origin. Page lookups and highlight repaint default off
   against a remote server.
9. **No cookies.** The extension never reads or sends cookies.

### Data and server responsibilities

10. **Stance is a typed field.** Five values: `agree | lean-agree | neutral | lean-disagree |
    disagree`, nullable, on every capture kind, changeable by `PATCH` with history kept. Color
    is presentation only and never stored. Whether a stance is about the claim or its
    usefulness lives in the note, not in a field.
11. **Suggestions and related are server-side.** Tag and mention suggestions and related
    objects for a draft are computed by dpkms so the extension, CLI and other clients get the
    same answers. The extension renders them and never blocks a capture on them.
12. **Text-quote anchors for repaint.** A highlight carries `exact`, `prefix` and `suffix`.
    On revisit the extension repaints by anchor; an anchor that no longer resolves is listed
    as missing, never painted elsewhere.
13. **Ingest preview from the same extraction.** The preview outlines exactly what the client
    extraction will send. Pipelines that fetch server-side get a URL-only dry run; no page
    content leaves the browser before submit.
14. **Dashboard-ready layering.** UI primitives, data hooks, worker contracts and routes are
    page-agnostic, so a later full-tab dashboard page mounts them without new permissions or
    contract changes.

### Distribution

15. **Self-contained package.** `extensions/browser/` has its own `package.json`, version,
    README and `catalog.json` (schema `.github/catalog.schema.json`, see `docs/catalog-spec.md`),
    beside `extensions/raycast/`. It imports nothing from outside its directory and reaches the
    server only over HTTP. A lockfile is committed once `@exo/*` resolves from a registry.
16. **Marketplace-shaped, no store listing.** CI builds a sideload zip
    (`ctxt-browser-<version>-chrome.zip`) as an artifact. The package is versioned and released
    on its own by release-please, independent of ctxt and dpkms tags, and mirrored to a
    read-only repository on tagged releases. No Chrome Web Store listing in v1.
17. **Interim `@exo/*` consumption.** Until `@exo/*` is published, developers install through
    a local link overlay (`extensions/browser/scripts/link-exo.sh`) that rewrites `@exo/*` to a
    local Exo checkout without touching a lockfile. The overlay is dev-only and never runs in
    CI. Publishing `@exo/*`, and to which registry, is the Exo owner's decision.

---

## Consequences

**Positive**

- One capture client in the browser covering capture, stance, assist and revisit, on the
  existing capture endpoints extended rather than a parallel API.
- Extraction on the rendered page handles pages behind logins and client-side rendering
  without sending cookies or making the server fetch them.
- Clients agree: stance values, suggestions and related lists come from the server, so CLI,
  Raycast and the PWA share target can adopt the same field and endpoints.
- Durable queue and idempotent submit make captures survive worker eviction, restarts and an
  unreachable server.
- A separately versioned package keeps extension releases off the ctxt/dpkms release cadence.

**Negative**

- **Exo publish is a prerequisite.** CI cannot install, gate or build the extension until
  `@exo/*` is on a registry; until then only local development works and no lockfile is
  committed. The extension is Exo's first outside consumer of an experimental tier.
- **Permission-count budget.** Exo's gate limits install-time permissions; every new
  capability must fit as a runtime grant or carry a written justification. Badge and repaint
  stay off until the user grants `tabs`.
- **Large clips.** Page markdown is capped (512 KiB with a truncation marker). Bodies above
  the externalization threshold become blob references, which travel less well between
  instances than inline content. Very long pages lose their tail.
- **Server work first.** Capture bodies need hints, note, profile, source key, idempotency
  key, stance, attach target and sitting id; stance storage, suggest, related, page-capture
  lookup, URL dry run, item and list objects, a `source` index, CORS for extension origins and
  SSE heartbeats are new dpkms work.
- **Chrome only.** Firefox and Safari users get no extension in v1. The current draft README
  and `catalog.json`, which name Firefox, must be brought in line.
- **Two knowledge UIs for a while.** The dpkms web UI and the extension overlap until a
  separate decision settles the web UI's future.

**Neutral**

- US-0207's acceptance list no longer matches the implementation (see the drift table); the
  story is updated from what ships.
- `auth_state` stays in the wire format, fixed to `unknown`, ready for a cookie bridge.

---

## Alternatives Considered

**Exo library tier on WXT (the March plan's stack).** Rejected as the primary path: it leaves
RPC typing, durable jobs, permission gating and e2e fixtures to be hand-built, which is most of
what the framework tier provides. Kept as the fallback: bundler-portable app code makes the
switch a build change.

**Vendoring Exo into the repo.** Rejected: it forks an upstream that is still moving, puts a
second framework's source under ctxt's lint and review, and breaks the rule that the extension
directory is self-contained and consumes published packages. The link overlay covers
development until publish.

**PWA share target only.** Rejected: the share target already sends a URL or text to the inbox,
but it cannot read the rendered page, pick elements or items, repaint highlights, show a badge
or stage several captures. It stays as the mobile path.

**Popup plus side panel.** Rejected: two surfaces split the capture form and
"this page" across contexts, and the popup closes on focus loss, losing in-progress work.
