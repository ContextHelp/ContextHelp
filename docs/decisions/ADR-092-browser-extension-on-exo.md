# ADR-092 – Browser Extension on Exo: Chrome and Firefox MV3, One Panel, Worker-Only HTTP

> **Status:** Proposed
> **Date:** 2026-12-12
> **Author:** @jadb
> **Applies to:** ctxt (browser extension under `extensions/browser/`), dPKMS (capture and
> lookup HTTP surface only)
> **Supersedes:** `docs/plans/2026-03-13-P420-browser-extension.md` (WXT plan)
> **References:** ADR-023 (authentication), ADR-056 (unified enqueue API), ADR-066 (ambient
> capture substrate), ADR-077 (ctxt is a pure dpkms API client), ADR-078 (no plugin system),
> ADR-080 (sharing and per-viewer visibility), ADR-081 (capture URL hygiene), ADR-091
> (assistant session ingest)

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

**What changed since March.** Three new stories set the v1 scope beyond plain capture:

- US-0423, stance highlights (`docs/stories/capture/US-0423-stance-highlights.md`): every
  capture can carry the reader's stance; highlights are repainted on revisit and the stance can
  be changed in place.
- US-0424, capture assist (`docs/stories/capture/US-0424-capture-assist.md`): suggested tags and
  mentions, autocomplete, related objects and seen-before at capture time, several captures
  staged from one page and sent as a batch, a preview of what will be ingested, and a profile
  switch.
- US-0425, list item capture (`docs/stories/capture/US-0425-list-item-capture.md`): items of a
  list or grid captured as separate objects, including "select all" across the list's pages.

A knowledge dashboard inside the extension (US-0426,
`docs/stories/search/US-0426-extension-knowledge-dashboard.md`) is later work and must not need
a rework of v1.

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
  generic pipelines and the server needs no web-specific ones. Content extracted in the browser
  always routes to a text pipeline (`text.default`). For hosts routed to a server-fetching
  pipeline (`url.repo` for `github.com`, `gitlab.com`, `bitbucket.org`), the extension sends the
  URL and no content, and the server fetches it.
- **`auth_state`.** The story reports the session's auth state. Here the field is wired and
  fixed to `unknown`: cookies are never sent, and detecting auth state reliably needs a cookie
  bridge, which is out of scope.
- **Server location.** The story assumes localhost. Here local and remote dpkms are both
  supported: owners run remote instances (ADR-066, ADR-077), and the extension is one more API
  client.

---

## Decision

**ctxt ships one MV3 extension for Chrome and Firefox, built from one codebase on the Exo
framework tier; Safari and Edge are out of v1 and there is no MV2 build. Its only surface is
one full-height panel (Chrome side panel, Firefox sidebar); the service worker owns HTTP
except the event stream, which extension pages read with the same bearer token; extraction and
redaction happen in the browser; stance is a typed server-side field; suggestions and related
objects are computed by the server. The extension is a self-contained package under
`extensions/browser/` that talks to dpkms only over `/api/v1`, with a bearer token and never a
cookie.**

### Framework and target

1. **Exo framework tier.** Scaffold, build, gates (`exo check --strict`) and runtime primitives
   come from Exo. App code stays bundler-portable: no `@exo/cli` imports at runtime, so a move
   to the library tier on WXT is a build change, not a rewrite.
2. **Chrome and Firefox MV3 from one codebase.** `exo.config.ts` declares
   `browsers: ['chrome', 'firefox']`; one `exo build` emits one extension per browser
   (`.exo/dist-chrome-mv3/`, `.exo/dist-firefox-mv3/`), each manifest derived for its own
   target, never a union manifest. App code stays in the browsers' shared surface. Firefox-only
   divergence lives only in the `targets.firefox` overlay: `extensionId` (the gecko id) and
   permission adjustments. App code never branches on `target.browser`. A surface Exo does not
   cover on both browsers is an Exo framework issue, escalated to the owner, never worked
   around in the extension (owner decision, 2026-12-12). Exo maps the background service
   worker to a Firefox background script; "worker" in these rules means either. Safari and
   Edge are out of v1. No MV2 build: both targets are MV3.

### Surface

3. **One panel, no popup.** The panel is the Chrome side panel and, on Firefox, the sidebar
   (`sidebar_action`); Exo maps the manifest's `side_panel` entry to `sidebar_action` in the
   Firefox build. On Chrome the toolbar button opens it (`openPanelOnActionClick: true`) and
   commands open it (`sidePanel.open`). Firefox has `sidebarAction.open()` and `toggle()`
   ([sidebarAction][mdn-sidebar]) and no `sidePanel` API, so no `setPanelBehavior`
   ([compatibility data][mdn-bcd]). Both Firefox calls need a user action, which a handler loses
   once it waits on a promise ([user actions][mdn-user-actions]). Exo has no cross-browser panel
   API, so shared app code cannot open the panel on Firefox. Opening it from the toolbar or a
   command on Firefox depends on an Exo panel primitive (open, open-on-action) mapped to
   `sidePanel` and `sidebarAction`; until Exo ships it, Firefox has no toolbar or command path
   to the panel. The panel holds the capture form for every kind, pending captures, "this
   page" (existing captures, stance filter, backlinks) and search. In-page UI is limited to the
   selection card, the capture-mode toolbar, highlights with their hover card and the ingest
   preview outline.
4. **Stage, then submit.** Capture gestures stage pending captures in IndexedDB. No capture and
   no pending item is sent to the server until the user submits ("Capture N"); pending captures
   survive panel close and worker eviction. What the extension does send before submit is
   listed exactly in rule 8. A capture is bound to the server origin it was staged for: a
   server change holds its queued captures, and nothing reaches the new server until the user
   resends them (same idempotency key, counted against the new server's limits, rule 27) or
   discards them.

### Contexts and transport

5. **The worker owns HTTP except the event stream, which extension pages read with the same
   bearer token.** The background service worker owns the HTTP client, offline queue and retries
   (`@exo/jobs`, idempotency key per submission). Pages reach it through typed `defineService`
   RPC; no ad-hoc `runtime.sendMessage`. Content scripts never call the server.
6. **Event stream over `fetch`, not `EventSource`.** The browser's `EventSource` cannot send an
   `Authorization` header, and `/api/v1/events` requires one. An open extension page (side
   panel or options; the extension's own origin, never a content script) reads
   `/api/v1/events` with `fetch()` and a streamed response body, sending the bearer header. The
   page gets the token from the worker over typed RPC. No token in a query string, where it
   would land in server and proxy logs; no new server endpoint such as a stream ticket. The
   worker never holds a stream; with no page open it polls job status on alarms. Consequence:
   the token is present in extension-page memory while a page is open, not only in the worker.
   Extension pages run the extension's own code at its own origin, so this does not widen the
   trust boundary; content scripts still never see it (rule 7). Because the panel now holds the
   token, it never renders untrusted HTML (page titles, captured markdown, related objects)
   without sanitising it, and the default MV3 content security policy stays (`script-src
   'self'`, no remote scripts).
7. **Sender checks at the worker.** Every worker service checks the RPC `sender`. Token and
   settings are served only to extension pages: `sender.id` equals `runtime.id` and the sender
   origin (or URL) is the extension's own origin. A page opened in a tab (options, a later
   dashboard) passes; a content script, whose sender URL is the web page, does not. Content
   scripts, which run inside untrusted pages, reach only capture staging and page lookups. The
   manifest declares no `externally_connectable`, so no web page or other extension can message
   the worker, and lists no extension HTML page in `web_accessible_resources`, so a hostile page
   cannot frame a page that holds the token.
8. **Egress before submit, stated exactly.** Before "Capture N" the only requests are:
   - suggest, related and seen-before for an open draft: redacted draft content, URL, title;
   - suggest autocomplete while a `#` tag or `@` mention is typed: `GET` with that short
     token, prefix included, as `?q` (at most 64 characters, else not sent), and nothing
     else from the draft;
   - URL lookups (badge, "this page") and the page-captures lookup for repaint: URL only;
   - the ingest dry run for pipelines that fetch server-side: URL only, fetched through the
     same private-address guard as URL pipelines (`internal/safefetch`).

   All of them obey the domain allow/deny list in options (deny wins). Against a non-loopback
   server they stay off until the user enables lookups, the same opt-in as the badge.

   **Lookup URLs** are canonicalised as ADR-081 does before they leave the browser: fragment
   dropped, tracking keys stripped. A URL with a credential-shaped query key (ADR-081
   `credential_query_key` plus `sig`, `password`, `auth` and signed-URL keys such as
   `X-Amz-*`) is not looked up at all. A capture sends its URL as posted: the user chose to
   keep that page, and a server-side fetch may need the full URL.

   **Lookups and search history.** URL lookups use the search route; the page-captures lookup
   is its own read route. Every lookup sends `history=false`, and a server that honours it
   confirms with the response header `X-Search-History: off`. If a lookup response lacks that
   header (an older server), the extension turns lookups off for that server and tells the
   user why. Before the first URL lookup to a server, and after any server change, the
   extension sends one search for a random nonce with `history=false`; URL lookups start only
   if that response confirms. An older server so records a meaningless nonce, never a URL.
   The extension claims nothing about search history beyond this.

   **Draft content stays out of URLs.** Suggest, related and seen-before carry draft content,
   so they are `POST` requests with the content, URL and title in the body, never in a query
   string: a query string lands in server, reverse-proxy and proxy access logs, the same leak
   rule 6 avoids for the token. dpkms does not persist that input unless it is captured, and
   does not log request bodies for these routes. The autocomplete `?q` token is the one
   exception: it is a typed prefix, not page content. The server leaves it out of its access
   digest, but a reverse proxy may still log it (recorded risk). Whether draft content reaches
   a model is decided in rule 18. No capture or pending item is sent before submit.
9. **Transport security.** A non-loopback `serverUrl` must be `https:`; options refuse to save a
   plain `http:` URL unless the host is loopback (`localhost`, `127.0.0.0/8`, `::1`). The
   recommended credential is a least-privilege key limited to the scopes the extension uses
   (ADR-023 scoped tokens): `read:objects` (search, related, events), `write:objects`
   (capture) and `read:jobs` (recent captures, job status), created with
   `ctxt auth key create --scope ... --expires ...`, not an owner or admin credential. Keys
   never expire by default, so options suggest an expiry and the README describes rotation:
   create a new key, save it, revoke the old one.
10. **Token storage.** The token lives in `chrome.storage.local` only, never `storage.sync`,
    never logged, never handed to a content script. Content scripts can read
    `chrome.storage.local` by default; the worker calls
    `chrome.storage.local.setAccessLevel({ accessLevel: "TRUSTED_CONTEXTS" })` on every worker
    start, before it registers any content script, so only extension pages and the worker can
    read it ([storage API][chrome-storage]: local storage "is exposed to content scripts, but
    this behavior can be changed by calling `storage.local.setAccessLevel()`"; available since
    Chrome 102). The token is written only after that call resolves; if it fails, the extension
    refuses to store the token. An e2e test checks that a content script reading the token gets
    nothing. Content scripts that need non-secret state get it from the worker over RPC.
    Firefox does not implement `setAccessLevel` ([setAccessLevel][mdn-access-level]), so it
    has no way to hide `storage.local` from content scripts through this API. The rule does
    not bend for Firefox. Only a call that exists and resolves counts as success: an absent
    `setAccessLevel`, a call skipped by optional chaining, a resolved no-op or a shim that does
    not enforce trusted-contexts access never does, and saving then refuses and writes
    nothing. A unit test that runs in CI pins this with a storage stub lacking
    `setAccessLevel`. So the Firefox build refuses to store the token and cannot connect to a
    server until Exo ships a trusted-contexts-only storage option with a documented, tested
    guarantee. The token is not moved to another store as a local workaround.
11. **Server access by runtime host grant, no CORS widening.** When the user saves or tests
    the connection, the extension requests the configured server origin as an optional host
    permission (`optional_host_permissions`, granted from that click, as
    [`permissions.request()`][chrome-permissions] requires a user gesture). Chrome and Firefox
    let the worker and extension pages make cross-origin `fetch()` calls to origins the
    extension holds host permissions for; content scripts stay under the page's CORS rules
    ([cross-origin network requests][chrome-network]). Therefore dpkms does **not** widen CORS
    for remote hosts. On localhost, CORS answers only extension origins, `chrome-extension://`
    and `moz-extension://` (owner decision, 2026-12-12, superseding the earlier Chrome-only
    localhost rule); `safari-web-extension://` stays dropped.
    `Access-Control-Allow-Credentials` is never sent; extension calls are bearer-only and the
    session-cookie path is never used by the extension.

    **Firefox host grant.** Firefox does not support a port in match patterns
    ([match patterns][mdn-match-patterns]), so on Firefox the grant drops the port: for
    `http://localhost:8080` it is `http://localhost/*` and covers every port on that host. The
    runtime grant builds its pattern from `serverUrl`; normalising that pattern per target is
    asked of Exo (a permissions helper), not hand-built in app code. The wider grant does not
    widen where the token goes: the worker's HTTP layer attaches the bearer token only to a
    request whose origin (scheme, host and port) equals the configured server origin exactly,
    the event-stream reader in extension pages applies the same check, and a unit test pins
    that a request to another port on that host carries no `Authorization` header. The grant
    still lets the worker and extension pages make cross-origin reads, without the token, to
    other ports on that host ([host permissions][mdn-host-permissions]). That is accepted only
    because the user granted that host, and options say the Firefox grant covers every port.
    Firefox drops the user action once the click handler waits on a promise
    ([user actions][mdn-user-actions]), so the grant request comes before any wait; the smoke
    checklist covers it.

    **Minimum Firefox (interim, pending the owner's decision).** Firefox supports
    `optional_host_permissions` from version 128, MV3 only
    ([optional_host_permissions][mdn-optional-host]), so 128 is the interim minimum. The
    `targets.firefox` overlay sets `strict_min_version: "128.0"` in
    `browser_specific_settings.gecko`, so an older Firefox does not install or run the
    extension ([browser_specific_settings][mdn-bss]); rule 28 asserts it. Exo has not yet
    proven `optional_host_permissions` parity on Firefox, and confirming it is asked of Exo.
12. **Runtime grants elsewhere.** Install-time permissions are set per target, as the code
    pins them. Chrome: `activeTab`, `alarms`, `contextMenus`, `sidePanel`, `storage`. Firefox:
    the same minus `sidePanel`, once Exo allows it; Firefox has no `sidePanel` permission
    ([compatibility data][mdn-bcd]) and its sidebar needs none. The Firefox overlay drops it
    with `permissions.exclude: ['sidePanel']`, which Exo accepts only once shared code holds no
    unguarded `chrome.sidePanel` call, so it lands with the panel primitive (rule 3). Until
    then Exo emits `sidePanel` in the Firefox manifest, which carries an unknown-permission
    warning (an Exo gap, Consequences).
    `tabs` is granted when the user enables page lookups;
    `scripting` and host access per origin on first capture there. Content scripts are
    registered at runtime per granted origin. Page lookups and highlight repaint default off
    against a remote server.
13. **No cookies.** The extension never reads or sends cookies. Every extension `fetch` sets
    `credentials: "omit"`: dpkms reads a session cookie whenever one is present, and the user
    may be signed in to the dpkms web UI in the same browser.
14. **Redaction is best-effort tagging of secret-shaped strings.** Before any payload leaves the
    worker, including suggestion requests, the default rules of `internal/ambient/redact` run in
    TypeScript with the same replacement strings, plus user patterns. The rules catch keys,
    tokens, SSNs and card numbers; they are not PII anonymization. The patterns are rewritten
    for JavaScript, whose regex engine backtracks, rather than copied from Go's linear-time
    RE2: no nested or overlapping quantifiers. User patterns are literal strings in v1, matched
    as text, never compiled as regular expressions, so no saved pattern can backtrack. Shared
    fixtures run by both the Go and TypeScript tests keep
    the replacement strings identical.

    Known false positives: the 40-character AWS secret key rule also matches 40-character hex
    SHAs and similar tokens, so captures from code hosts can be altered; redacting inside
    `exact`, `prefix` or `suffix` can break a highlight anchor. Redaction tags and continues
    instead of failing closed. ADR-091 fails closed because assistant-session ingestion is
    automatic and nobody reviews each item; here every capture is an explicit user gesture with
    an ingest preview of what will be sent, so blocking would stop a capture the user already
    looked at. For the same reason there is no default domain deny list: capture needs a
    gesture, and lookups against a remote server are opt-in (rule 8). Users add domains to the
    deny list in options.

    **The off switch covers submitted captures only.** The user can turn redaction off in
    options for captures sent with "Capture N"; while it is off the panel shows a persistent
    indicator. Requests sent before submit (suggest, related, seen-before; rule 8) are always
    redacted, whatever the setting. The reasons above for letting a user drop redaction rest on
    the gesture and the preview, and pre-submit requests have neither: they fire while a draft
    is open, carry content the user may never capture, and may reach an LLM provider.
15. **In-page isolation.** All in-page UI (selection card, capture-mode toolbar, hover card,
    preview outline) lives in closed shadow roots. Stance and note never appear in
    page-readable attributes, class names or text. Highlights are painted with the CSS Custom
    Highlight API under neutral names that do not encode stance, styled by a stylesheet the
    extension injects. Residual risk, accepted: the highlight registry belongs to the document,
    so a page script may be able to enumerate the highlighted ranges and see which passages
    share a style; and a page can detect that injected UI exists. Stance and note values stay
    out of the page.

### Data and server responsibilities

16. **Stance is a typed field.** Five values: `agree | lean-agree | neutral | lean-disagree |
    disagree`, nullable, on every capture kind, changeable by `PATCH` with history kept. Color
    is presentation only and never stored. Whether a stance is about the claim or its
    usefulness lives in the note, not in a field.
17. **Stance belongs to the owner.** Stance and its history are the owner's opinion data. In v1
    they are owner-private under sharing (ADR-080), which in the API means:
    - a shared or restricted viewer gets no stance and no stance history on another owner's
      object, from any route: object reads, search results, URL and page-captures lookups,
      related and seen-before;
    - stance spread and stance bars count only the caller's own objects, never another owner's
      stance on an object the caller can see;
    - RSQL stance filters (`stance==`, `stance=in=(...)`) match only the caller's own objects; for
      anyone else's object the stance is treated as absent, so a viewer cannot probe a hidden
      stance one value at a time;
    - facet counts and sorting by stance use only the caller's own objects, for the same reason.

    The history is stored with the object and deleted with it. A capture's note is part of
    the captured object's content: sharing the object shares its note, as with any other field.
    The capture form says so next to the note, because a note can explain a private stance.
18. **Suggestions and related are server-side.** Tag and mention suggestions and related
    objects for a draft are computed by dpkms so the extension, CLI and other clients get the
    same answers. The extension renders them and never blocks a capture on them. Draft content
    reaches a model only under these rules:
    - **Owner only.** Draft text goes to a model only for a caller holding the owner's own key.
      Restricted and shared callers get match-only suggestions.
    - **Server redaction.** The server applies its own secret redaction before any model call,
      whatever the client already redacted.
    - **Two model kinds, reported separately.** Two backends can touch draft content: the
      suggest model and the embedder used for related and seen-before, each reported as
      `none | local | hosted`. Suggest responses (`GET` and `POST`)
      carry `model` (the suggest model) and `embedding` (the embedder for related and
      seen-before); related and seen-before responses carry `embedding`. The `GET ?q`
      autocomplete carries no draft content, so the extension learns both kinds before
      sending any.
    - **Hosted backends off by default.** A hosted suggest model, or a hosted embedder used on
      draft content, runs only if the operator sets an explicit server flag (default off).
      The one flag covers both kinds. Local backends are allowed by default.
    - **User opt-in per server, per kind.** When either kind is `hosted`, the user opts in for
      that server in one prompt that names every hosted kind; a kind that becomes `hosted`
      later asks again, and its calls count toward the daily limit on hosted calls (rule 27).
      Until then the calls that use that kind receive no draft content:
      draft content goes to suggest only after opt-in when `model` is `hosted`, and to related and
      seen-before only after opt-in when `embedding` is `hosted`. Without the flag or the
      opt-in, related and seen-before fall back to same source and shared mentions.
    - **Match-only suggest calls no model.** Until the user opts in to a hosted suggest model,
      suggest stays match-only: the `POST` sends URL and title, no draft content, and the
      server calls no model for a request without content.
    - **Feedback travels with the capture.** Accepted and dismissed suggestions are reported
      only inside submitted capture bodies, never as a separate request before submit.
19. **Text-quote anchors for repaint.** A highlight carries `exact`, `prefix` and `suffix`.
    On revisit the extension repaints by anchor; an anchor that no longer resolves is listed
    as missing, never painted elsewhere.
20. **Ingest preview from the same extraction.** The preview outlines exactly what the client
    extraction will send. Pipelines that fetch server-side get a URL-only dry run (rule 8).
21. **List items and select-all across pages are v1.** Items of a list or grid become separate
    pending captures. "All across pages" is user-initiated and walks the list's pager on the
    list's own origin only; a pager link to another origin asks for that host grant or stops.
    Pages load one at a time in a background tab with the user's session, with a short delay
    between pages, up to the caps in rule 27. The user can cancel at any time and keeps the
    items staged so far. Starting the walk shows a one-line notice that the user is
    responsible for respecting the site's terms. Failed pages are listed for a manual retry and the
    walk moves on; nothing is retried in a loop. Risk: walking a site's pages under the
    user's session may break that site's terms of service or trip its rate limits or bot
    checks; the cap, the delay and the explicit start keep it a user action, not a crawler.
22. **Dashboard-ready layering.** UI primitives, data hooks, worker contracts and routes are
    page-agnostic, so a later full-tab dashboard page mounts them without new permissions or
    contract changes. The dashboard will need more key scopes than rule 9 lists (inbox,
    activity), so it widens the recommended key; "without new permissions" means browser
    permissions.

### Distribution

23. **Self-contained package.** `extensions/browser/` has its own `package.json`, version,
    README and `catalog.json` (schema `.github/catalog.schema.json`, see `docs/catalog-spec.md`),
    beside `extensions/raycast/`. It imports nothing from outside its directory and reaches the
    server only over HTTP. A lockfile is committed once `@exo/*` resolves from a registry.
24. **Marketplace-shaped, no store listing.** CI builds both targets in a build matrix and
    keeps two sideload zips per release as artifacts: `ctxt-browser-<version>-chrome.zip` and
    `ctxt-browser-<version>-firefox.zip`. The package is a release-please
    component with its own tag prefix, `ctxt-browser-v`, so its releases never collide with
    ctxt or dpkms tags, and it is mirrored to a read-only repository on tagged releases. No
    Chrome Web Store listing and no addons.mozilla.org (AMO) listing in v1. Publishing outside
    the repository is an owner-approved action: creating the mirror repository, the first
    mirrored push, every tagged release push, AMO signing (listed or unlisted) and any future
    store listing each need the owner's explicit sign-off. Automation may prepare them (the
    release-please PR, the built zips) but does not push without it. Firefox needs a gecko id
    to sign an MV3 extension, and AMO checks it is unique on first signing
    ([browser_specific_settings][mdn-bss]), after which it is the add-on's permanent identity.
    The `targets.firefox` overlay sets `extensionId: 'ctxt-browser@context.help'`, an interim
    value pending the owner's decision (which also confirms control of that domain); the code
    uses the same constant. It is an identifier, not a mailbox. AMO requires new submissions to
    declare `data_collection_permissions` in `browser_specific_settings.gecko`
    ([browser_specific_settings][mdn-bss]); the overlay carries it before any signing step.
    Until AMO signs it, release Firefox loads the zip only as a temporary add-on.

    **Firefox release gate (pending the owner's decision).** Until the Firefox parity work in
    Consequences lands, no README, `catalog.json` or release note presents Firefox as working.
    Whether a tagged release before then waits for parity or ships the Firefox zip labelled
    build-only, the owner decides when signing off the first tagged release.
25. **Licensing.** The package is AGPL-3.0-only, like the repository (owner decision,
    2026-12-12): it has its own `LICENSE` file and `"license": "AGPL-3.0-only"` in
    `package.json`, and the `LICENSE` names the same copyright holders as the root one.
    Each sideload zip ships the `LICENSE` and a link to the mirror as its corresponding
    source. Its dependencies are compatible: the UI kit
    (React, shadcn/ui, Radix, Tailwind CSS, cmdk, clsx, tailwind-merge, TanStack Query) is MIT,
    class-variance-authority and Mozilla Readability are Apache-2.0, lucide-react is ISC,
    turndown is MIT, and `@exo/*` is expected to be MIT; its licence is confirmed from the
    published packages before the first mirrored release. Third-party runtime dependencies are
    exact-pinned, and each release zip carries their licence notices.
26. **Interim `@exo/*` consumption.** Until `@exo/*` is published, developers install through
    a local link overlay (`extensions/browser/scripts/link-exo.sh`) that rewrites `@exo/*` to a
    local Exo checkout without touching a lockfile. CI uses the same overlay against Exo
    checked out at a pinned commit (`EXO_REF`, a full SHA in the workflow, bumped by PR) with
    a read-only token, built, then linked (owner decision, 2026-12-12). CI builds both the
    Chrome and the Firefox target from that same pinned commit. This is interim until
    Exo 0.1.0 is on a registry; then CI installs from the registry with a committed lockfile
    and the overlay goes back to dev-only. Publishing `@exo/*`, and to which registry, is the
    Exo owner's decision. Until then
    `extensions/browser/.npmrc` pins the `@exo` scope to a registry that does not resolve, so
    a plain install fails closed instead of pulling `@exo/*` from the public registry. Once
    the owner publishes Exo, the scope points to that registry.

### Spend

27. **Extension-initiated model spend is bounded by design.**
    - Hosted suggest is off by default (rule 18), so default suggest spend is zero.
    - Capture pipelines run on the server's configured providers, as any other capture does.
    - "All across pages" stops at 20 pages and 200 items, and the panel asks for confirmation
      before submitting more than 50 items in one batch. The confirmation shows the item
      count and the server's reported `embedding` kind.
    - Per-day limits, per server, per local calendar day: at most 5 "all across pages" walks
      and 500 captures (every submitted capture counts). Options can lower these limits, not
      raise them. A walk or batch that would pass a limit is refused whole before anything
      is sent, and the extension says why and what is left today.
    - Hosted calls before submit are limited too: at most 300 a day per server (same day and
      lowering rules) of suggest, related and seen-before requests that send draft content to
      a kind the server reports as `hosted`. Past that, suggest stays match-only and related
      and seen-before skip the embedding, and the extension says why.
    - Retries are bounded: at most 8 attempts, exponential backoff with each delay capped at
      1 h. After that the capture stays in the outbox marked failed, for the user to retry or
      discard. Nothing retries automatically beyond that. The idempotency key keeps a retried
      capture from being ingested twice.

    A server-wide spend cap is not a dpkms requirement (owner decision, 2026-12-12) and is out
    of scope; the bounds above are the extension's whole spend control.

### Testing

28. **Chrome end to end, Firefox built and smoke-checked.** Chrome gets the full e2e suite
    (`@exo/e2e`). `@exo/e2e` runs Chromium only, so Firefox gets a build, a zip, assertions
    on its derived manifest (gecko id present, `strict_min_version` `"128.0"`, `sidebar_action`
    in place of `side_panel`, `background.scripts`, install set per rule 12, no Chrome-only
    key), licence notices present in both zips, and a manual smoke checklist kept with the
    package, scripted where Exo allows. The checklist covers the host grant from a click (rule
    11) and daily counters surviving an add-on reload (rule 27). A Firefox e2e runner is asked
    of Exo; the checklist stays until one exists.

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

- **Exo publish is still pending.** Until `@exo/*` is on a registry, CI builds against Exo at
  a pinned commit (rule 26), needs a read-only token for the Exo repository, and no lockfile is
  committed, so transitive versions are held by exact pins and the release-age floor rather
  than a lockfile. The extension is Exo's first outside consumer of an experimental tier.
- **Permission-count budget.** Exo's gate limits install-time permissions; every new
  capability must fit as a runtime grant or carry a written justification. Badge and repaint
  stay off until the user grants `tabs`.
- **Large clips.** Page markdown is capped (512 KiB with a truncation marker). Bodies above
  the externalization threshold become blob references, which travel less well between
  instances than inline content. Very long pages lose their tail.
- **Server work first.** Capture bodies need hints, note, profile, source key, idempotency
  key, stance, attach target, sitting id and suggestion feedback. New dpkms work: stance
  storage, suggest, related, the page-captures lookup route, URL dry run, item and list
  objects, a `source` index, `POST` suggest and related routes that neither retain nor log
  their bodies, owner-only stance reads and filters, SSE heartbeats, a per-request
  `history=false` on search and the page-captures lookup answered with `X-Search-History: off`,
  owner-only model use with server-side redaction for suggest, the hosted-backend server flag
  covering suggest models and draft embedders, `model` and `embedding` kinds on suggest
  responses and `embedding` on related and seen-before responses, and the `?q` token kept out
  of the access digest. No
  CORS change for remote hosts is needed (rule 11).
- **Private page content leaves the browser.** Captures from logged-in pages (mail,
  intranets, banking) send private page content to the configured server, which may be
  remote. Redaction only tags secret-shaped strings and can be turned off; it does not remove
  personal data. The ingest preview and the explicit gesture are the control, not a filter.
- **Draft content reaches the server before submit.** With lookups enabled, suggest, related
  and seen-before send redacted draft content for pages the user may never capture. A model
  sees it only for the owner's key, after server redaction, and a hosted suggest model or
  embedder only when the operator enabled it and the user opted in for that server and that
  kind (rule 18). Redaction tags secrets; it does not remove personal data, so an opted-in
  hosted model or embedder can see personal data.
- **URL lookups reveal browsing on allowed domains.** Lookups put the canonical URL in the
  query string, so a server or proxy access log can record visited URLs, and the server's
  access digest hashes it, so someone holding the digest can confirm a guessed URL. Search
  history is skipped only on servers that confirm it (rule 8). Lookups are opt-in against
  remote servers and limited by the domain allow/deny list.
- **Autocomplete tokens can reach proxy logs.** The `#`/`@` token travels as `?q`. The server
  keeps it out of its access digest, but a reverse proxy may log it.
- **Spend is bounded, not capped.** Rule 27 keeps extension-initiated model spend small by
  default and limits it per day on the client, but captures still run the server's configured
  providers, and dpkms has no server-wide spend cap (not a requirement, owner decision
  2026-12-12). The daily limits count per browser profile, not per tenant: two browsers or
  profiles against one server each get the full limits.
- **No automatic updates.** A sideloaded zip needs developer mode (Chrome) or loads as a
  temporary add-on that is removed on restart (release Firefox, unsigned), and never
  auto-updates, so security fixes reach users only when they install a new zip by hand.
- **Redaction false positives.** Hex SHAs and similar 40-character strings are tagged as AWS
  secret keys, which can alter captures from code hosts and break highlight anchors.
- **Firefox parity depends on Exo.** The Firefox build is produced, zipped and checked from
  day one, but functional parity waits on Exo framework work: a cross-browser panel primitive
  (rule 3), per-target cleanup of the `sidePanel` permission (rule 12), trusted-contexts-only
  token storage (rule 10), port-free host-grant patterns and `optional_host_permissions`
  parity (rule 11), and a Firefox e2e runner (rule 28). Until then the Firefox panel has no
  toolbar or command path and the Firefox build cannot store a token. Each gap is raised with
  the owner as an Exo issue, not patched in the extension. The gaps are fixed upstream in
  Exo, outside this project, and the pinned Exo commit is bumped when they land (owner
  decision, 2026-12-12; rule 26).
- **Firefox gets less test coverage.** Firefox is covered by manifest assertions and a manual
  checklist, not by e2e tests, so a Firefox-only regression can reach a release.
- **Safari and Edge users get no extension in v1.** The README and `catalog.json` name Chrome
  and Firefox and describe sideloading for both.
- **Two knowledge UIs for a while.** The dpkms web UI and the extension overlap until a
  separate decision settles the web UI's future.

**Neutral**

- US-0207's acceptance list no longer matches the implementation (see "Deliberate drift from
  US-0207" above); the story is updated from what ships.
- The planned server CORS change shrinks: remote hosts need no CORS widening, because the
  extension reaches them through a host grant. On localhost the extension-origin rule stays,
  limited to Chrome and Firefox extension origins, and a test asserts
  `Access-Control-Allow-Credentials` is never sent (owner decision, 2026-12-12).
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

**Firefox divergence in app code.** Rejected: guarding Firefox paths with `target.browser`
branches, or hand-rolled shims for panel, storage and permission APIs, would fork the app code
and hide framework gaps. Divergence stays in the `targets.firefox` overlay, and gaps go to Exo.

**Popup plus side panel.** Rejected: two surfaces split the capture form and
"this page" across contexts, and the popup closes on focus loss, losing in-progress work.

[chrome-network]: https://developer.chrome.com/docs/extensions/develop/concepts/network-requests
[chrome-permissions]: https://developer.chrome.com/docs/extensions/reference/api/permissions
[chrome-storage]: https://developer.chrome.com/docs/extensions/reference/api/storage
[mdn-access-level]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/API/storage/StorageArea/setAccessLevel
[mdn-bcd]: https://github.com/mdn/browser-compat-data/tree/main/webextensions
[mdn-bss]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/manifest.json/browser_specific_settings
[mdn-host-permissions]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/manifest.json/host_permissions
[mdn-match-patterns]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/Match_patterns
[mdn-optional-host]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/manifest.json/optional_host_permissions
[mdn-sidebar]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/API/sidebarAction
[mdn-user-actions]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/User_actions
