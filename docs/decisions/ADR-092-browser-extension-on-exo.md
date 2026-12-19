# ADR-092 – Browser Extension on Exo: Chrome and Firefox MV3, One Panel, Worker-Only HTTP

> **Status:** Accepted (owner, 2026-12-12; rule 10 amended 2026-12-13, twice; rules 3, 7, 11, 12
> and 29 updated as built with the 2026-12-13 Exo bump; rules 10, 12 and 24 updated as built
> with the Exo `699ad51` bump; rule 7 updated and rules 10, 12 and 24 given Exo citations as
> built with the Exo `7cfc22f` bump; rules 7, 10, 12 and 24 citations rechecked at Exo `f188b7d`, `5b07db1` and `e0f8bdd`;
> rule 19 amended 2026-12-13 by capture gate decision with the anchor policy as built;
> rule 15 amended 2026-12-13 by revisit gate decision: highlights drawn in the closed root;
> rule 12 amended 2026-12-13 by capture-wiring gate decision: content-script registration;
> rule 15 amended 2026-12-13 by capture-wiring gate decision: in-page card host review;
> rule 27 amended 2026-12-13 by owner decision: a replay of a failed job re-runs it,
> replays uncapped and counted; rule 18 amended 2026-12-14 by ADR-093: routes backed by
> commands, `no_hosted_model` on suggest; rule 9 amended 2026-12-18 by ADR-093: the opt-in
> profile permission is `admin:profiles`; rules 16 and 17 amended 2026-12-18 by owner
> decision: a highlight's own colour is stored, its note and colour edited by the owner)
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
one full-height panel (Chrome side panel, Firefox sidebar); the service worker owns all HTTP
and is the only context that holds the bearer token; extraction and redaction happen in the
browser; stance is a typed server-side field; suggestions and related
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
   divergence lives only in the `targets.firefox` overlay: raw manifest keys under
   `browser_specific_settings` (the gecko id, minimum version, data declaration) and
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
   once it waits on a promise ([user actions][mdn-user-actions]). Shared app code opens the
   panel through Exo's panel primitive (`@exo/cli/panel`: `open`, `openOnActionClick`), which
   maps to `sidePanel` on Chrome and `sidebarAction` on Firefox. The worker sets the toolbar
   behaviour on every start, since a Firefox event page drops its click listener when it
   unloads, and a command opens the panel synchronously with the window it came from, which
   Chrome requires and Firefox ignores. The panel holds the capture form for every kind, pending captures, "this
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

5. **The worker owns all HTTP and the token.** The background service worker owns the HTTP
   client, the event stream, offline queue and retries (`@exo/jobs`, idempotency key per
   submission). Extension pages and content scripts never call the server; they ask the worker
   for operations through typed `defineService` RPC, no ad-hoc `runtime.sendMessage`. The
   token never leaves the worker context (rule 10).
6. **Event stream over `fetch`, not `EventSource`, held by the worker.** The browser's
   `EventSource` cannot send an `Authorization` header, and `/api/v1/events` requires one.
   While an extension page (side panel or options) holds an open messaging port to the worker,
   the worker reads `/api/v1/events` with `fetch()` and a streamed response body, sending the
   bearer header, and relays events to the page over that port. No token in a query string,
   where it would land in server and proxy logs; no new server endpoint such as a stream
   ticket. When the last port closes the worker drops the stream, and with no page open it
   polls job status on alarms. If the browser stops the worker, the stream ends and the page's
   port disconnects; the page reconnects, which starts the worker and the stream again. Pages
   still never render untrusted HTML (page titles, captured markdown, related objects) without
   sanitising it, and the default MV3 content security policy stays (`script-src 'self'`, no
   remote scripts).
7. **Sender checks at the worker.** Every worker service checks the RPC `sender`. No service
   returns the token to any context. Settings are served only to extension pages: `sender.id`
   equals `runtime.id` and the sender origin (or URL) is the extension's own origin. A page
   opened in a tab (options, a later dashboard) passes; a content script, whose sender URL is
   the web page, does not. The event-stream port (rule 6) passes the same check at
   `runtime.onConnect`; a port opened by a content script is disconnected unanswered.
   Writes are limited the same way: saving the token and changing `serverUrl` or any other
   setting are accepted only from extension pages, so a hostile page cannot point the worker
   at another origin (test duty: a content-script sender is refused). The token is bound to
   the server origin it was saved for; changing the server clears it, and the user enters it
   again for the new server.
   Content scripts, which run inside untrusted pages, reach only capture
   staging and page lookups. The manifest declares no `externally_connectable`, so no web page
   or other extension can message the worker, and lists no extension HTML page in
   `web_accessible_resources`, so a hostile page cannot frame a page that asks the worker for
   operations. The `extension-pages` guard below depends on both absences, so a manifest test
   fails if either built manifest declares either key.
   The checks use Exo's messaging guards: the token and settings services are served with
   `allow: 'extension-pages'` (refused calls reject before any member runs), and the worker's
   transport sets `allowPeers: 'extension-pages'`, which also gates its event-port connects:
   a refused event port gets one terminal refusal and is closed, so it neither reconnects nor
   keeps the worker alive (test-pinned, on the worker's end and on the content script's own
   bus). From Exo `7cfc22f` (cited at `e0f8bdd`) the hub posts the refusal and disconnects
   (`packages/messaging/src/extension-transport.ts:319-330`, called at `:336-342`), and the
   client's `PersistentPort` takes it as final: no reconnect, queue dropped, its own end
   closed (`packages/messaging/src/persistent-port.ts:165-171`, `:199-211`). Before `7cfc22f`
   Exo left a refused port open and inert.
   `allowPeers` covers only Exo's own bus ports, so the app's event-stream port keeps a connect
   check, made with Exo's sender classification and the same policy. The sender kind comes
   from browser-reported fields only.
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
   (ADR-023 scoped tokens), not an owner or admin credential. The base set, asked at first
   run: `read:objects` (search, related, events), `write:objects` (capture) and `read:jobs`
   (recent captures, job status). Test connection's "who am I" step (`GET /whoami`) needs no
   scope: any valid key may ask who it is. Three extras are opt-in, never asked at first run,
   and asked when a feature first needs them: `delete:objects` ("Remove from ctxt", removing a
   highlight), `read:pipelines` (the pipeline picker) and `admin:profiles`
   (creating, editing and deleting profiles; ADR-093, "Served profile writes"). Keys are
   created with `ctxt auth key create --scope ... --expires ...`. Keys never expire by
   default, so options suggest an expiry and the README describes rotation: create a new
   key, save it, revoke the old one.
10. **Token storage: the worker's own database, read only by the worker.** The token lives in
    the extension's own IndexedDB database `ctxt-secrets`, opened only by the worker, never in
    `storage.local`, `storage.sync` or `storage.session`, and is never logged. Only the worker
    reads it. Content scripts cannot open it: a content script's `indexedDB` is the page's.
    Content scripts and extension pages never receive or read it, from storage or over
    messaging; they get operations from the worker over RPC (rules 5 and 7). The options page
    hands a token the user types to the worker once, to save, and never reads it back; it shows
    only whether a token is set, and offers "Forget token". Forget token is the existing
    settings write with an empty token, served to extension pages only, so a content script
    cannot clear the token either. The token is bound to the server origin it was saved for;
    when a save changes the server origin, the worker clears the token before it writes the
    new server, so a worker stopped between the two writes leaves no token, never the old
    token beside the new server.

    **Trade-off, stated plainly.** The token is on disk, unencrypted, in the browser profile,
    like a saved password. Neither `chrome.storage` nor IndexedDB is encrypted; anyone who can
    read the profile directory, or run code as the user, can read the token. It survives
    extension reload, update and browser restart (owner decision, 2026-12-17, replacing the
    2026-12-12 session-storage choice: entering the token again after every reload, update and
    restart was not workable). Two consequences are accepted with it. First, the extension no
    longer follows Chrome's guidance to keep sensitive user data in `storage.session` (sources
    below); it keeps the token out of every storage area instead, so content scripts still
    cannot reach it. Second, the token now rests on a check this rule has not verified:
    Firefox's principal check on extension-origin IndexedDB opened over IPC from a compromised
    content process (the 2026-12-13 storage note below), which until now covered only the
    settings. Forget token, and a server change, remove the token from the extension but are
    not secure erasure: the old value can stay in the profile's IndexedDB files until the
    browser compacts them. If the profile may have been copied or the computer is shared,
    revoke the key on the server (`ctxt auth key revoke`) and create a new one (rule 9).

    Nothing calls `setAccessLevel` on the session area: its default is the boundary.
    Non-secret session state (the session's picked profile) stays in `storage.session` and
    reaches content scripts only over RPC, never by widening the area. Test duty: a spy on the
    browser's own `storage.session.setAccessLevel` (so calls from Exo are caught too) records
    no call.

    **Requirements.** (R1) No content script or page script can read the token, on either
    browser. (R2) Only the worker reads it. (R3) It survives the browser stopping and
    restarting the worker (Chrome service worker, Firefox event page), extension reload and
    update, and browser restart. (R4) The least exposure that meets R1-R3: no storage area a
    content script can reach, and no store whose readers or change notices serve pages.
    (R5) One code path in app code: no `target.browser` branch; a per-browser difference may
    come only from Exo or the overlay. Page scripts have no extension storage API, so R1 is
    about content scripts.

    **What the sources say** (retrieved 2026-12-12; IndexedDB and Chrome guidance checked
    again 2026-12-17).
    - Chrome, `storage.session`: "Session storage holds data in memory while an extension is
      loaded. The storage is cleared if the extension is disabled, reloaded, updated, and
      when the browser restarts. By default, it's not exposed to content scripts …"; "Items in
      the session storage area are stored in-memory and will not be persisted to disk"; and,
      under `storage.sync`, "If you're working with sensitive user data, instead use
      storage.session" ([storage API][chrome-storage]).
    - Chrome, `storage.local`: "By default, it's exposed to content scripts, but this
      behavior can be changed by calling browser.storage.local.setAccessLevel()"
      ([storage API][chrome-storage]). The compatibility data records `setAccessLevel` on
      every storage area only from Chrome 140, before that on `session` only
      ([compatibility data][mdn-bcd]).
    - Chrome, worker memory: "Any global variables you set will be lost if the service
      worker shuts down. Instead of using global variables, save values to storage."
      ([service worker lifecycle][chrome-sw-lifecycle]).
    - Chrome, sensitive data: "Operations using sensitive data (such as a user's private
      information) or Chrome APIs with access to the browser's functions should be performed
      in the extensions' service worker", and "Do not send sensitive data (e.g. secrets from
      the extension, data from other web origins, browsing history) to content scripts"
      ([stay secure][chrome-secure]).
    - Content scripts and IndexedDB: a content script's `indexedDB` belongs to the page's
      origin, not the extension's, on both browsers ([content scripts][mdn-content-scripts-pin]).
      The extension's own IndexedDB is stored in the browser profile on disk; neither
      browser's documentation claims it is encrypted.
    - Firefox, `storage.session`: "Items in `session` storage are stored in memory for the
      duration of the browser session and are not persisted to disk. By default, it's not
      exposed to content scripts …" ([storage.session][mdn-session]). Both this and the Chrome
      sentence go on to say the default can be changed with `setAccessLevel`, which nothing
      calls (above). Firefox's API schema gives the `storage` namespace `"allowedContexts":
      ["content", "devtools"]` and its `session` property `"allowedContexts": ["devtools"]`,
      so a content script gets no `storage.session` at all, and describes session items as
      "kept in memory, and only until the either browser or extension is closed or reloaded"
      ([Firefox storage schema][ff-storage-schema]). Bugzilla [1823714][bz-1823714], "Test
      storage.session is preserved when we restart the extension process, including for
      non-event pages", is RESOLVED FIXED. Firefox has `storage.session` from 115
      ([compatibility data][mdn-bcd]), below the 140 minimum (rule 11).
    - Firefox, `storage.local`: `setAccessLevel` is not implemented
      ([setAccessLevel][mdn-access-level], [compatibility data][mdn-bcd]). Bugzilla
      [1724754][bz-1724754], "Implement StorageArea.setAccessLevel to separate extension
      storage for privileged extension principals and unprivileged content scripts", and
      [1823717][bz-1823717], "Implement storage.session.setAccessLevel specifically", which
      depends on it, are both NEW. 1823717 is about changing the session default, not the
      default itself.
    - Mozilla's secure-extension guide ([build a secure extension][ew-secure]) gives no
      storage guidance; Mozilla's position is in the MDN pages and the schema above.

    **Candidates against the requirements.**

    | Candidate | Chrome | Firefox | Fails |
    |---|---|---|---|
    | extension-origin IndexedDB (worker only), own database `ctxt-secrets` | content scripts get the page's `indexedDB`; on disk, unencrypted | content scripts get the page's `indexedDB`; on disk, unencrypted; IPC principal check not verified | none |
    | extension-origin IndexedDB, in the settings database `ctxt-settings` | as above | as above | R4 |
    | `session` | not exposed by default; cleared on reload, update and restart | not exposed; cleared on reload and restart | R3 |
    | `local` + `setAccessLevel` | R1 only from 140; on disk | no `setAccessLevel` | R1, R4, R5 |
    | worker memory | lost when the worker stops | lost when the event page unloads | R3 |
    | `local`, exposure documented | as above | content scripts read it | R1, R4 |

    `storage.session` was the choice from 2026-12-12 until R3 was widened to reload, update and
    restart; it now fails R3. `storage.local` is on disk like IndexedDB, but content scripts can
    reach it: with `setAccessLevel` it fails R1 on Firefox, and the Firefox build would need a
    refusal path Chrome does not have (R5). Worker memory is lost each time the browser stops
    an idle worker or event page. The settings database would meet R1-R3, but the settings
    service reads, repairs and stamps every record in it and tells pages when it changes, so
    the token would sit in a store whose readers and change notices serve pages (R4). An own
    database keeps the token out of all of that.

    **Choice: a worker-only IndexedDB database, `ctxt-secrets`, on both browsers.** It is the
    only candidate that meets every requirement on both browsers. Content scripts cannot open
    it, it survives worker restarts, reload, update and browser restart, and the same Exo
    adapter (`createIndexedDbAdapter`) works on both, so app code has one path. It is a
    separate database from the settings, not "where the settings live" in the narrow sense,
    for the R4 reason above. Exo's change broadcast for IndexedDB carries key ranges, never
    values, and stays inside the extension origin. Extension pages share the extension origin
    and could open the database like any trusted context; that they never do is the code's
    duty (R2), pinned by the tests below. On Firefox, "Delete cookies and site data when
    closed" or clearing history may clear the database; the token then reads as unset and the
    user enters it again (fails safe). R3 on Firefox is claimed only once the smoke checklist
    passes with default privacy settings.

    > *Amended 2026-12-13 (owner decision).* The token store stays on Exo's plain session
    > adapter, `createChromeStorageAdapter("session")`; `@exo/storage` trusted-contexts
    > (`access: "trusted-contexts"`) is deliberately not used for the token. `storage.session`
    > is already closed to content scripts by default on Chrome and Firefox (sources above), so
    > the mode adds no boundary. On Chrome it calls
    > `storage.session.setAccessLevel({ accessLevel: "TRUSTED_CONTEXTS" })` at creation, which
    > sets the default again and adds nothing, and the spy test above would record it. On
    > Firefox, which has no `setAccessLevel`, `requireNativeEnforcement: true` throws at
    > creation (`packages/storage/src/chrome-storage-adapter.ts:221-225`, Exo `a4945c7`;
    > the Chrome call is lines 212-216), so there would be no token on Firefox. This
    > supersedes the token-storage part of the earlier Exo bump decision, which moved the
    > token onto trusted-contexts storage; the rest of that decision stands. Per-area
    > native enforcement is an Exo gap raised upstream (Consequences); the app carries no
    > workaround.

    > *As built at Exo `699ad51`.* Exo now enforces trusted-contexts per area: on an engine
    > without `setAccessLevel` (Firefox), `requireNativeEnforcement` no longer throws for
    > `session`, which the browser already closes to content scripts. The amendment stands
    > (owner decision): the mode still adds no boundary for `session`, and on Chrome it still
    > calls `setAccessLevel`. The token stays on `createChromeStorageAdapter("session")`.
    > Sources at Exo `e0f8bdd`, unchanged since `699ad51`: `session` is the area the browser
    > keeps from content scripts by default (`packages/storage/src/chrome-storage-adapter.ts:135-136`);
    > without `setAccessLevel`, `requireNativeEnforcement` throws only for other areas
    > (`:248-256`; test `packages/storage/tests/chrome-storage-area-enforcement.test.ts:79`);
    > with it, trusted-contexts calls `setAccessLevel` (`:239-243`). From `7cfc22f` Exo's storage
    > seam takes `browser.storage` before `chrome.storage` (`packages/storage/src/browser.ts:66`);
    > the worker start test's Firefox shape has the areas under `browser` only, with
    > `chrome.storage` a trap that fails the test if read (fails against `699ad51`'s storage).

    > *Amended 2026-12-13 (storage gate decision).* Settings, not only the token, are kept from
    > content scripts. The worker keeps them in its own extension-origin IndexedDB
    > (`ctxt-settings`), never in `storage.local` or `storage.sync`: content scripts can read
    > and write those areas on every Chrome (the default access level [storage API][chrome-storage];
    > this rule forbids `setAccessLevel`) and on every Firefox [ff-storage-schema-pin], while a
    > content script's `indexedDB` is the page's [mdn-content-scripts-pin]. A setting the
    > worker cannot read or validate is never replaced by a default where that would widen what
    > is sent or where it goes: the domain lists, the server, the default profile and the
    > default pipeline refuse; redaction turns on with the built-in patterns. Pages receive no
    > value for such a setting, and saving options leaves it untouched unless the user enters
    > it. Every per-day spend counter follows rule 27. Residuals, not
    > verified: Firefox's parent-side refusal of `storage.session` calls from a compromised
    > content process [ff-session-onchanged-pin], and its principal check on extension-origin
    > IndexedDB opened over IPC from one.

    > *Amended 2026-12-17 (owner decision).* The token leaves `storage.session` for the
    > worker-only IndexedDB database `ctxt-secrets` (opening paragraphs above). The two notes
    > on Exo's session adapter and trusted-contexts mode no longer describe the token; they
    > still hold for the session area, which keeps the session's picked profile. The IndexedDB
    > residual in the storage gate note now covers the token as well as the settings.

    **What the user sees.** The token is entered once. It stays across browser restarts and
    when the extension is reloaded, updated, or disabled and enabled again; removing the
    extension removes it. Options say where it is kept: on this computer, in the browser
    profile, unencrypted. Changing the server to another origin removes it, and options say
    so. "Forget token" removes it on request; options then show that no token is saved, and
    pending captures stay staged (rule 4) until one is entered. If the browser has cleared
    the extension's data (on Firefox, for example, with "Delete cookies and site data when
    closed"), the panel and options show the server as not connected and ask for the API key
    again. Options and the README say that Forget token does not erase every copy from disk,
    and that a key on a profile that may have been copied should be revoked on the server.

    **Tests.** A test fails if any content-script or extension-page code path reads the
    token: from storage, from a worker reply or from a message; the static isolation check
    also fails if any module outside the worker names the `ctxt-secrets` database or the
    token key. Unit tests over a fake IndexedDB pin that the token store uses the
    `ctxt-secrets` database and no storage area (spies on `storage.local`, `storage.sync` and
    `storage.session` record no token write); that the token survives a worker restart, an
    extension reload, an `onInstalled` update and a browser restart (a fresh worker over the
    same database); that Forget token clears it, goes through the settings write served to
    extension pages only, and is refused from a content-script sender; that a server-origin
    change clears it, and that a server write which fails after the clear leaves no token on
    disk; and that nothing calls `setAccessLevel` on the session area. An e2e test on Chrome
    checks that a content script finds no token in `storage.session` or `storage.local`, and
    that its `indexedDB.open('ctxt-secrets')` opens the page's empty database, with no token.
    The Firefox smoke checklist checks that a content script has no `storage.session` and
    finds no token in `storage.local`; that a content script's
    `indexedDB.open('ctxt-secrets')` finds no token; that the token survives the background
    script being terminated from `about:debugging`; and that, with default privacy settings,
    it survives a browser restart.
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
    runtime grant builds its pattern from `serverUrl` with Exo's `originMatchPattern(url,
    { target })`, given the build-time browser, not hand-built in app code. The wider grant does not
    widen where the token goes: the worker's HTTP layer attaches the bearer token only to a
    request whose origin (scheme, host and port) equals the configured server origin exactly,
    the event-stream reader in the worker included, and a unit test pins
    that a request to another port on that host carries no `Authorization` header. The grant
    still lets the worker and extension pages make cross-origin reads, without the token, to
    other ports on that host ([host permissions][mdn-host-permissions]). That is accepted only
    because the user granted that host, and options say the Firefox grant covers every port.
    Firefox drops the user action once the click handler waits on a promise
    ([user actions][mdn-user-actions]), so the grant request comes before any wait; the smoke
    checklist covers it.

    **Minimum Firefox (owner decisions, 2026-12-12).** Firefox's built-in data consent
    (rule 29) works in Firefox for desktop 140 and later ([built-in data
    consent][ew-consent]), so 140 is the minimum; it also covers `optional_host_permissions`,
    which Firefox supports from 128, MV3 only ([optional_host_permissions][mdn-optional-host]).
    The `targets.firefox` overlay sets the typed `strictMinVersion: "140.0"`, emitted as
    `strict_min_version` in `browser_specific_settings.gecko`, so an older Firefox does not
    install or run the extension ([browser_specific_settings][mdn-bss]); rule 28 asserts it. Exo has not yet
    proven `optional_host_permissions` parity on Firefox, and confirming it is asked of Exo.

    **Firefox for Android is out of v1 (owner decision, 2026-12-12).** It has no sidebar
    ([compatibility data][mdn-bcd]), so the panel has no surface there. The overlay carries no
    `gecko_android` entry; without one "the extension is only made available on desktop
    Firefox" ([browser_specific_settings][mdn-bss]). Rule 28 asserts the entry is absent, and
    no README, `catalog.json` or listing text offers Firefox for Android.
12. **Runtime grants elsewhere.** Install-time permissions are set per target, as the code
    pins them. Chrome: `activeTab`, `alarms`, `contextMenus`, `sidePanel`, `storage`. Firefox:
    the same minus `sidePanel`; Firefox has no `sidePanel` permission
    ([compatibility data][mdn-bcd]) and its sidebar needs none. The raw hatch lists the Chrome
    set and the `targets.firefox` overlay drops `sidePanel` with `permissions.exclude`, which
    Exo applies over hatch and derived grants
    (`packages/cli/src/manifest/finalize/grants.ts:77-98` at Exo `e0f8bdd`); each target
    builds from its own copy of the hatch (`structuredClone` in `packages/cli/src/targets.ts:57-59`,
    used at `:106` and `:123`), so Chrome's derived `sidePanel` stays out of the Firefox
    manifest.
    `tabs` is granted when the user enables page lookups;
    `scripting` and host access per origin on first capture there. Content scripts are
    registered at runtime per granted origin. Page lookups and highlight repaint default off
    against a remote server.

    > *Amended 2026-12-13 (content-script registration).* The content script is registered
    > through Exo's registrar (`registerForGrantedOrigins`, Exo `5b07db1`) for `*://*/*`, cut
    > to the granted hosts, and never runs on the configured server's origin: its
    > `excludeMatches` is the server's host pattern from `originMatchPattern` (port kept on
    > Chrome, dropped on Firefox like the grant), re-read on every round. With no server or an
    > unreadable one the exclusion is `<all_urls>` and the registration is removed. Grant
    > changes re-run it (Exo listens); a saved server calls `refresh()`; the registrar starts
    > once `scripting` is granted. The first clip on a site asks for `scripting` and that site
    > in one prompt from the side panel's click handler, before any await and before the
    > request reaches the worker (Firefox drops the user action after an await); the worker
    > never prompts, it checks `permissions.contains` and refuses a missing grant with the
    > existing grant-denied refusal (a shortcut or menu clip on a site not yet granted, too).
    > The in-page card never prompts. Refusals are split around the grant check: a private
    > window before it; scheme, server origin and domain lists before it when the URL is
    > already readable, and again after it, before the page is read, with the tab still on
    > its origin. Highlight repaint reaches only tabs the registration covers. Tests: the
    > registrar over fake `scripting` (Chrome, Firefox MV3) and `contentScripts` (Firefox MV2)
    > seams, and the worker entrypoint over a fake `chrome`.
    > Known limit: on a granted site that is on the domain deny list the script still runs,
    > since only the server's origin is excluded; the worker's domain checks refuse capture,
    > lookups and suggest there, so nothing is read, staged or sent.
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
    page-readable attributes, class names, text, styles or highlight names. Highlights are drawn
    inside the extension's closed shadow root, as boxes placed from the range's client rects;
    nothing is registered on the document, and no document-level style differs by stance.
    Residual risk, accepted: a page can detect that injected UI exists, and may infer from
    layout or timing that some passages are marked. To paint and show the hover card, the
    content script holds each painted highlight's stance and note in plain text, sent when
    the page loads (at most 500 highlights and 1 MiB per message, notes capped at the stored
    limit); the content script runs in the page's renderer process, so a compromised renderer
    could read them. Accepted because the hover card must show them without a round trip,
    and the values are never written into the page's DOM, styles or registries. Stance and
    note values stay out of the page.

    > *Amended 2026-12-13 (in-page card host review).* Page detectability: the card's host
    > element is added to the document only after the worker answers the card's defaults, so a
    > page watching its DOM learns that the extension is installed and that the worker admitted
    > the page (not private, not the server, allowed by the domain lists). Accepted: no
    > content script can hide a node from the page it is in. Clickjacking: the host sits at the
    > largest z-index, yet a page can stack an element above it or over it with
    > `pointer-events: none` and steer a click onto Capture. Mitigations: a card opens only on a
    > trusted release or a worker gesture; Enter acts only once the user reached into a
    > release-opened card; Capture (click or Enter) does nothing for the first 500 ms of a
    > release-opened card, which appears under the pointer. Residual, accepted: a steered click
    > after that stages a pending capture only, which is sent only on "Capture N" in the side
    > panel. A visibility check (IntersectionObserver v2) is Chrome-only and not adopted.

### Data and server responsibilities

16. **Stance is a typed field.** Five values: `agree | lean-agree | neutral | lean-disagree |
    disagree`, nullable, on every capture kind, changeable by `PATCH` with history kept. Color
    is presentation only and never stored. Whether a stance is about the claim or its
    usefulness lives in the note, not in a field.

    > *Amended 2026-12-18 (owner decision).* A highlight has its own colour, stored on the
    > server so restored highlights look the same in every browser: `highlight_color`, one of
    > `yellow`, `cyan`, `pink` (a closed set the server validates), nullable, apart from the
    > stance and its colours. Only an object carrying a text-quote anchor takes one. It is a
    > column of its own, written by `PATCH /objects/{id}` (CLI `ctxt edit --color`) and never
    > by a capture or a re-capture, so a body replacement keeps it. The stance colours stay
    > presentation only.
17. **Stance belongs to the owner.** Stance and its history are the owner's opinion data. In v1
    they are owner-private under sharing (ADR-080), which in the API means:
    - a shared or restricted viewer gets no stance and no stance history on another owner's
      object, from any route: object reads, search results, URL and page-captures lookups,
      related and seen-before;
    - stance spread and stance bars count only the caller's own objects, never another owner's
      stance on an object the caller can see;
    - RSQL stance filters (`stance==`, `stance=in=(...)`) are the owner's alone: a restricted
      viewer's query naming stance is refused (400 `INVALID_REQUEST`), because which objects a
      stance selects would tell the stance, one value at a time;
    - sorting by stance is the owner's alone: a restricted viewer's `sort=stance` is refused
      (400 `OWNER_ONLY_SORT`), and nothing is listed;
    - stance facet counts cover only the owner's own objects; a restricted viewer's facets
      answer has no stance key;
    - a restricted caller cannot set a stance (403 `OWNER_ONLY_FIELD`).

    Refusing, rather than treating another owner's stance as absent, is the stricter choice:
    an absent-but-silent answer would still differ from the owner's answer and needs care at
    every route; a refusal reveals nothing and is simple to test.

    The history is stored with the object and deleted with it.

    **Capture notes are owner-only in v1** (owner decision, 2026-12-13). A note can explain a
    private stance, so it follows the stance: a shared or restricted viewer never receives
    another owner's note. The server's render layer (ADR-080) never copies `inbox_note` into
    their view, and the page-captures lookup reads the note for the owner only and gives
    other callers no `note` key. v1 has no share-policy field for notes; including notes in a
    share is a possible later feature. A note written by a restricted principal is readable
    by the server owner, not by people the owner shares with, and the writer does not get it
    back. The capture form says so next to the note: "notes are private to you" when the
    credential is the owner's, and otherwise "the server owner can read your notes; people
    they share with cannot. you won't see it again".

    > *Amended 2026-12-18 (owner decision).* The note can be edited after capture, and the
    > highlight colour (rule 16) follows the note and the stance: `PATCH /objects/{id}` takes
    > `note` and `highlight_color` (CLI `ctxt edit --note`, `--clear-note`, `--color`,
    > `--clear-color`), under `write:objects`, no new scope. Both are the owner's: a restricted
    > caller that sends either is refused (403 `OWNER_ONLY_FIELD`, `details.field` naming it)
    > before anything is written, and its edit of any other field keeps the owner's note and
    > colour. A restricted viewer never receives the colour, from any route; federation,
    > events and external steps carry none. A note is not edited on an encrypted object,
    > where it is sealed with the content. One patch is written in one transaction, so a
    > hold or a stale `If-Match` refuses all of it. `If-Match` is the owner's too: the
    > version is owner-private, so a restricted caller's is refused (403
    > `OWNER_ONLY_FIELD`, `details.field` `version`) without naming any version.

    > *Amended 2026-12-18 (owner decision).* A page has one set note: the owner's note on all
    > its highlights, apart from each highlight's own note (named sets across pages may come
    > later). It is kept per page, by the page's canonical URL, and is written by
    > `PATCH /captures/note` (CLI `ctxt edit --page <url> --note`, `--clear-note`) under
    > `write:objects`; `GET /captures` (CLI `ctxt capture highlights`) carries it to the owner
    > as `set_note`. It follows the note: a restricted caller is refused (403
    > `OWNER_ONLY_FIELD`, `details.field` `note`) and never reads it; only the owner's erasure
    > (the expiry sweep and erasure obligations included) deletes it, and another principal's
    > erasure never touches, counts or checks the holds of one. A page is an http or https
    > address. A page with any encrypted capture, in any status, gets an encrypted set note: on such a page it is sealed and stored
    > under a keyed hash of the URL; without the key the write fails and nothing is stored.
    > A plain set note is sealed before an encrypted capture (a locally captured encrypted
    > selection included, not only a highlight arriving over federation) is stored on its
    > page, on every path that stores one; without the key that capture fails closed and
    > stores nothing. Once sealed, a set note stays sealed
    > and readable to the owner after the page's highlights go: no write stores it plain
    > again. Writes are versioned (`If-Match`, `--if-version`). An erasure of a page's
    > content erases its set note, plain and sealed, and is all-or-nothing: while the key is
    > unavailable and a sealed set note is stored, an erase erases nothing (the CLI exits 70;
    > an erasure obligation stays pending, with no receipt, until it is sent again once the key
    > is back); an ordinary delete of the page's highlights leaves it. Expiry deletes it only
    > with the page's last remaining capture: the expiry of one highlight while another
    > capture of the page is stored leaves it (owner decision, 2026-12-19). The set note is the
    > page's: while the page's URL or any capture of it is under an active hold, a write or
    > clear of it is refused and writes nothing, and an erasure that would delete it (the page
    > has a set note, or, without the key, may have a sealed one) is refused and erases nothing. It is per instance: never federated or synced.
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

    > *Amended 2026-12-14 (ADR-093, owner decision).* Every server route the extension calls is
    > backed by a `ctxt` command over the same service function, with the same path and shape
    > (route-to-command table in ADR-093, Implementation Notes). Two opt-ins exist and stay
    > separate: the extension's per-server, per-kind opt-in above, and the CLI's per-command
    > `--allow-hosted`. `POST /suggest/tags` and `POST /suggest/mentions` take the optional
    > request field `no_hosted_model` (default false; when true the server sends the draft to no
    > hosted model and answers `model: "none"`). The extension sends `no_hosted_model: true` on
    > suggest calls to a server until the user has opted in for that server; once opted in, it
    > stops sending it for that server. It keeps sending `no_hosted_embedding: true` on related
    > as before.
19. **Text-quote anchors for repaint.** A highlight carries `exact`, `prefix` and `suffix`.
    On revisit the extension repaints by anchor; an anchor that no longer resolves is listed
    as missing, never painted elsewhere.

    > *Amended 2026-12-13 (capture gate decision; anchor policy, as built).* An anchor is page text the user selected
    > and the text around it, so it is handled like the captured content:
    > - **Worker redaction.** The worker redacts `exact`, `prefix` and `suffix` with the outbound
    >   rules of rule 14, like every other text field of a capture body
    >   (`extensions/browser/src/models/outbound.ts:82-92`).
    > - **Server limits on every capture.** The server refuses an anchor whose `prefix` or
    >   `suffix` is longer than 64 characters (runes), or whose `exact` is longer than 16 KiB,
    >   with 400 and stores nothing (`internal/storage/anchor.go:24-25`, `:46-64`;
    >   `internal/server/http/handlers_capture.go:172-180`; `internal/service/submission.go:73`,
    >   `:153-164`). The check applies to every capture that carries an anchor, whatever its
    >   `auth_state`: the server passes `auth_state` through and no limit depends on it, and
    >   v1 fixes it to `unknown` (Context, `auth_state`). 64 is twice the 32 characters the
    >   extension keeps per side, so a client cannot use the context to send page text the
    >   user did not select.
    > - **Same visibility as the content.** A viewer whose share does not include the content
    >   gets no anchor (`internal/sharing/render.go:227-238`), and expiring the content drops
    >   the anchor too (`internal/service/expiry.go:281-286`).
    > - **Never in clear on an encrypted object.** Anchors live in object metadata, which is
    >   not sealed. So the server refuses an anchor on a capture that asks for encryption
    >   (`internal/service/submission.go:160-162`), and the job worker drops one that reaches
    >   an encrypted draft (`internal/jobs/worker.go:375-380`).
    >
    > The extension stages anchors with selection captures but sends none yet: one constant,
    > `SEND_ANCHORS` (`extensions/browser/src/jobs/capture-submit.ts:53`), keeps `exact`,
    > `prefix` and `suffix` out of every request body until selection capture with anchors
    > ships.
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
    uploads their zips as artifacts. A release has two sideload zips:
    `ctxt-browser-<version>-chrome.zip` and `ctxt-browser-<version>-firefox.zip`. The package is a release-please
    component with its own tag prefix, `ctxt-browser-v`, so its releases never collide with
    ctxt or dpkms tags, and it is mirrored to a read-only repository on tagged releases. No
    Chrome Web Store listing and no addons.mozilla.org (AMO) listing in v1. Publishing outside
    the repository is an owner-approved action: creating the mirror repository, the first
    mirrored push, every tagged release push, AMO signing (listed or unlisted) and any future
    store listing each need the owner's explicit sign-off. Automation may prepare them (the
    release-please PR, the built zips) but does not push without it. Firefox needs a gecko id
    to sign an MV3 extension, and AMO checks it is unique on first signing
    ([browser_specific_settings][mdn-bss]), after which it is the add-on's permanent identity.
    AMO requires new submissions to declare `data_collection_permissions` in
    `browser_specific_settings.gecko` ([browser_specific_settings][mdn-bss]); the overlay
    carries it (rule 29) before any signing step, with a privacy policy covering rule 29's
    data types, reviewed by counsel. Until AMO signs it, release Firefox loads the zip only as
    a temporary add-on.

    **Published zips are production builds (owner decision, 2026-12-13).** CI artifacts are
    development builds (`exo zip --mode development`: name `ctxt (dev)`, loopback default
    server), a development aid that is never published. Release zips come from a separate,
    owner-run production step: `pnpm run zip:prod` with `EXO_PUBLIC_CTXT_SERVER_URL` set and
    then the checks in the extension README's Release
    section. No automated building or publishing of release zips in v1. `exo build` and
    `exo zip` bundle with `NODE_ENV=production` whatever the `--mode` or the shell's
    `NODE_ENV`, so every zip, the development ones included, has production framework
    runtimes (no React `jsxDEV`); the mode changes only the env values (`MODE`,
    `EXO_PUBLIC_*`), the name and the default server URL. Exo scopes `NODE_ENV=production`
    around every build and zip (`packages/cli/src/toolchain/node-env.ts:69-71`, used in
    `packages/cli/src/toolchain/substrate.ts:570,721,741` at Exo `e0f8bdd`), and the zip test
    runs `zip:prod` with `NODE_ENV=development` in the environment and fails on any
    `jsxDEV` or `jsx-dev-runtime` in a zipped script.

    **Extension ids.** Chrome: the id is fixed by a public key set as the manifest `key`
    ([manifest key][chrome-key]) in the `targets.chrome` overlay only; the Firefox build never
    carries it. The derived id is `mibindpgfialdklihhfhnmhgagckgeeg` (SHA-256 of the DER public
    key, first 32 hex digits mapped `0-f` to `a-p`). The private key is kept outside the
    repository, its move to the owner's vault pending, and never enters a commit; losing it
    means a new id for packed builds signed with a new key. Firefox: the gecko id is
    `ctxt-browser@ideacrafters.com` (owner decision, 2026-12-12: email-style as Mozilla
    recommends, at most 80 characters), set by the `targets.firefox` overlay as the raw
    manifest key `browser_specific_settings.gecko.id`. It is an identifier, not a mailbox.
    Code duty before any signing step: the overlay constant and the manifest assertion carry
    this value. Test duty: a manifest
    assertion test checks that the Chrome build carries the `key`, that the id derived from
    it equals the recorded id, that the Firefox build has no `key`, and that its gecko id
    equals the value above.

    **Firefox release gate (owner decision, 2026-12-12).** Firefox v1 ships as a build-only
    zip with the manual smoke checklist; it is not offered on any store until the Firefox
    parity work in Consequences lands. Until then no README, `catalog.json` or release note
    presents Firefox as working.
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
      raise them (known gap, follow-up: the options value does not yet reach the counter, so
      only the ceiling above is enforced). A walk or batch that would pass a limit is refused
      whole before anything is sent, and the extension says why and what is left today. The
      day counters live in the worker's extension-origin IndexedDB, never `storage.local` or
      the session area; a restart or reload never resets a limit, and an update does not
      either while that database still holds the day's counts (test duty; residuals below).

      > *Amended 2026-12-13.* Content scripts can write `storage.local`
      > (rule 10), so a counter kept there could be reset or inflated by one. Every per-day
      > spend counter (captures now; across-pages walks and hosted pre-submit calls when
      > built) is a row of `DAY_COUNTERS` in `src/models/day-counter.ts` and is created only
      > through `createDayCounter`. It lives in the worker-only `ctxt-day-limits` database,
      > never in `storage.local`, `storage.sync`, `storage.session` or worker memory. A failed
      > read means "at limit for this server today": a corrupt or missing record saturates the
      > day, an unreadable one is at limit until the database answers again, and the next
      > local day starts at zero. Once the database is seeded, nothing writes a count lower
      > than the stored one for the same day, except the reseed residual below.

      *Amended 2026-12-13, separately from the amendment above.* Counts kept in
      `storage.local` by earlier development builds are not carried over: the update that
      brings this database starts today's count at zero on development builds. Nothing has
      been published (rule 24), so no released install loses a count.

      Residuals:
      - IndexedDB eviction of `ctxt-day-limits`, or loss of its `meta` record, followed by an
        update on the same local day reseeds the counters and resets that day's count, a
        saturated day included. Without such an update a lost record
        stays fail-closed (at limit for the day). At most one extra day's budget per event;
        only the publisher can ship an update.
      - A development install that predates the settings move (rule 10) keeps its old
        settings keys (server address, domain lists, redaction patterns) in `storage.local`,
        which content scripts can read. Nothing reads them any more, and uninstalling clears
        them. Never published; accepted while pre-stable.
    - Hosted calls before submit are limited too: at most 300 a day per server (same day and
      lowering rules) of suggest, related and seen-before requests that send draft content to
      a kind the server reports as `hosted`. Past that, suggest stays match-only and related
      and seen-before skip the embedding, and the extension says why.
    - Retries are bounded: at most 8 attempts, exponential backoff with each delay capped at
      1 h. After that the capture stays in the outbox marked failed, for the user to retry or
      discard. Nothing retries automatically beyond that. The idempotency key is stable across
      retries, so the server never runs a capture twice to completion; a replay of a failed job
      re-runs it.

      > *Amended 2026-12-13 (owner decision).* A replayed key whose job failed re-enqueues that
      > job under the same key and answers its job ID. The failed -> pending move is one
      > conditional update, so concurrent replays of one key enqueue exactly one run. Once per
      > failure: a re-run that fails may be replayed again. Never more than one run in flight,
      > never a second completed run; a pending, running or completed job is never re-run, and
      > the replay answers it as it is. Retry in Recent captures therefore covers server-failed
      > captures too, with the same key. A Retry of a server-failed capture counts against the
      > daily capture limit (one capture, per server origin) and is refused whole when none is
      > left; a Retry of a capture that never reached the server is not counted again.

      > *Amended 2026-12-13 (owner decision).* Replays of a failed job are not capped, and each
      > re-run starts with a full worker retry budget (`retry_count` reset), on every endpoint
      > that takes an idempotency key. A replay adds no spend capability beyond re-submitting
      > the same content under a new key, which no limit stops either; the extension's own
      > retries count against the per-server daily capture limit above. Replays are visible
      > instead: the server counts each re-run on the job (`replay_count`, bumped in the same
      > atomic update as failed -> pending, so concurrent replays that re-run once count once,
      > and a replay answered with a pending, running or completed job counts nothing), shows it
      > in the job detail, logs it with each re-run and sums it in the jobs stats. The count is
      > observability only: nothing caps replays or acts on it.

    A server-wide spend cap is not a dpkms requirement (owner decision, 2026-12-12) and is out
    of scope; the bounds above are the extension's whole spend control.

### Testing

28. **Chrome end to end, Firefox built and smoke-checked.** Chrome gets the full e2e suite
    (`@exo/e2e`). `@exo/e2e` runs Chromium only, so Firefox gets a build, a zip, assertions on
    its derived manifest (gecko id equal to rule 24's, `strict_min_version` `"140.0"` for
    `gecko`, no `gecko_android` entry, `data_collection_permissions` exactly as rule 29 gives
    it, `sidebar_action` in place of `side_panel`, `background.scripts`, install set per rule
    12, no `key` or other Chrome-only key; exact equality, never a partial match),
    assertions on the Chrome manifest (`key` present, derived id stable, rule 24; no
    `browser_specific_settings`), licence notices present in both zips, and a manual smoke
    checklist kept with the package, scripted where Exo allows. The checklist covers the host
    grant from a click (rule 11), daily counters surviving an add-on reload (rule 27) and the
    token checks of rule 10. A Firefox e2e runner is asked of Exo; the checklist stays until
    one exists.

### Firefox data collection declaration

29. **Declared in the Firefox overlay, `none` never used.** Firefox asks every new add-on to
    state in `browser_specific_settings.gecko.data_collection_permissions` what data it
    collects or transmits, and shows that at install ([built-in data consent][ew-consent]).
    The declaration lives only in the `targets.firefox` overlay, as Exo's typed
    `dataCollection` setting, never in app code or the Chrome build. Exo defaults it to
    `required: ["none"]` (extensions that transmit data must override).

    **Mozilla's terms.** Data types are personal (`personallyIdentifyingInfo`, `healthInfo`,
    `financialAndPaymentInfo`, `authenticationInfo`, `personalCommunications`, `locationInfo`,
    `browsingActivity`, `websiteContent`, `websiteActivity`, `searchTerms`, `bookmarksInfo`) or
    technical and interaction (`technicalAndInteraction`). Types in `required` must be accepted
    to install; types in `optional` are off until the user grants them after install through
    `permissions.request()` from a user action, except `technicalAndInteraction`, which can only
    be optional and is offered as a choice in the install prompt. `required: ["none"]` declares
    that the add-on collects or transmits no data; beside an `optional` list it declares that
    nothing is collected without consent ([built-in data consent][ew-consent],
    [browser_specific_settings][mdn-bss]). Mozilla defines transmission as "any data that is
    collected, used, transferred, shared, or handled outside of the add-on or the local browser"
    ([Add-on Policies][amo-policies], section 6, "Data Collection and Transmission Disclosure
    and Control"), and in the same section: "If the add-on uses native messaging, the Add-on
    Policies (including those related to user consent and control) apply to any data sent to
    the native application as well." None of these pages exempts a server the user
    configures or runs. A dpkms on localhost or the user's own host is outside the add-on and
    the browser, so the extension transmits data and does not declare `none`.

    **What is transmitted, by type.** The extension sends this only to the server the user
    configures. Whoever operates that server is the organisation collecting the data, and that
    operator's privacy terms apply; that includes this project's maintainers for any server they
    run for others.
    - `browsingActivity`, required: page URLs in submitted captures, and URLs in the opt-in
      lookups before submit (badge, "this page", repaint, ingest dry run; rule 8).
    - `websiteContent`, required: page, selection, element and list-item content, page titles
      and item fields in submitted captures, and redacted draft content, URL and title sent to
      suggest, related and seen-before (rule 8).
    - `authenticationInfo`, required: the bearer token the extension sends to that server
      (rules 9 and 10), the credential for the account the extension uses.
    - `technicalAndInteraction`, optional: accepted and dismissed suggestions reported inside
      capture bodies (rule 18). The extension sends them only while the user has granted this
      type; reading that grant goes through Exo, asked of Exo, and until Exo exposes it no
      suggestion feedback is sent from either build.

    Notes, stance, tags and mentions are what the user writes about the captured content and
    travel with it as `websiteContent`. Autocomplete `?q` tokens and panel searches go to the
    extension's own server, not to a search engine or the browser's search, so they are not
    `searchTerms`. Captures can contain personal communications, financial or health details
    when the user captures such a page; the extension does not seek them out, and they travel
    as `websiteContent`, not as separately declared types. The extension does not record
    scrolling, clicks or typing on pages, so it declares no `websiteActivity`. Counsel reviews
    these readings, and the `authenticationInfo` entry, before any signing step.

    **Required, not optional, for the core types.** The declaration is per data type, not per
    feature. Page lookups, suggest before submit and hosted models send only types that a
    submitted capture already sends, so they cannot be split into `optional`. They keep their
    own in-extension opt-ins (rules 8 and 18) on top of the install-time consent. Making the
    core types optional would leave an install with nothing to do until a runtime prompt.

    **The overlay value**, exactly:

    ```json
    "data_collection_permissions": {
      "required": ["authenticationInfo", "browsingActivity", "websiteContent"],
      "optional": ["technicalAndInteraction"]
    }
    ```

    Mozilla: "If your extension collects data and a user installs it on Firefox for desktop
    139 or earlier, or Firefox for Android 141 or earlier, it must display a custom data
    collection experience"; one of its options is to "Set strict_min_version to 140 and 142
    for gecko and gecko_android respectively …" ([built-in data consent][ew-consent]). The
    extension sets 140 for desktop and ships no Android entry (rule 11), and builds no
    consent screen of its own. Rule 28 asserts the declaration and minimums.

    **Privacy framing.** The install prompt is Mozilla's consent step for the add-on, not a
    privacy notice. Québec's private-sector privacy law, as amended by Law 25, sets consent and
    transparency duties for organisations that collect personal information; how they apply to
    this project and to server operators is for counsel, who reviews the README and any listing
    text describing what is sent and where.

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
- **Firefox parity depends on Exo.** The Firefox build is produced, zipped and checked from day
  one, but functional parity waits on Exo framework work: `optional_host_permissions` parity
  (rule 11), a data-collection grant check (rule 29) and a Firefox e2e runner (rule 28). The
  panel primitive (rule 3), port-free host-grant patterns (rule 11), per-target permission
  exclusion (rule 12) and per-area storage enforcement (rule 10) have landed in Exo; the app
  uses the first three and, by owner decision, not the last. Each gap is raised
  with the owner as an Exo issue, not patched in the extension. The gaps are fixed upstream in
  Exo, outside this project, and the pinned Exo commit is bumped when they land (owner decision,
  2026-12-12; rule 26).
- **Firefox install asks for data consent.** The install prompt lists authentication
  information, browsing activity and website content as required (rule 29), and Firefox
  before 140 cannot install the extension.
- **No Firefox for Android in v1.** The manifest has no `gecko_android` entry, so Firefox for
  Android is not offered the add-on (rule 11); Android users have the PWA share target.
- **The API key is kept on disk, unencrypted, in the browser profile.** The token lives in
  the worker-only database `ctxt-secrets` (rule 10) and survives reload, update and browser
  restart. Anyone who can read the profile directory or run code as the user can read it.
  It is cleared when the server changes and by Forget token; deleting it does not guarantee
  the bytes are gone from disk, so a key that may be exposed is revoked on the server
  (`ctxt auth key revoke`) and a new one saved.
- **The worker holds the event stream.** Live updates depend on the worker staying alive
  while a page is open; when the browser stops it, the page reconnects (rule 6).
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

[amo-policies]: https://extensionworkshop.com/documentation/publish/add-on-policies/
[bz-1724754]: https://bugzilla.mozilla.org/show_bug.cgi?id=1724754
[bz-1823714]: https://bugzilla.mozilla.org/show_bug.cgi?id=1823714
[bz-1823717]: https://bugzilla.mozilla.org/show_bug.cgi?id=1823717
[chrome-key]: https://developer.chrome.com/docs/extensions/reference/manifest/key
[chrome-network]: https://developer.chrome.com/docs/extensions/develop/concepts/network-requests
[chrome-permissions]: https://developer.chrome.com/docs/extensions/reference/api/permissions
[chrome-secure]: https://developer.chrome.com/docs/extensions/develop/security-privacy/stay-secure
[chrome-storage]: https://developer.chrome.com/docs/extensions/reference/api/storage
[chrome-sw-lifecycle]: https://developer.chrome.com/docs/extensions/develop/concepts/service-workers/lifecycle
[ew-consent]: https://extensionworkshop.com/documentation/develop/firefox-builtin-data-consent/
[ew-secure]: https://extensionworkshop.com/documentation/develop/build-a-secure-extension/
[ff-storage-schema]: https://searchfox.org/mozilla-central/source/toolkit/components/extensions/schemas/storage.json
[ff-storage-schema-pin]: https://github.com/mozilla-firefox/firefox/blob/4a6d5e67e2d8dc7efb009e2213ef8391d84ff784/toolkit/components/extensions/schemas/storage.json#L264
[ff-session-onchanged-pin]: https://github.com/mozilla-firefox/firefox/blob/4a6d5e67e2d8dc7efb009e2213ef8391d84ff784/toolkit/components/extensions/parent/ext-storage.js#L134
[mdn-access-level]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/API/storage/StorageArea/setAccessLevel
[mdn-bcd]: https://github.com/mdn/browser-compat-data/tree/main/webextensions
[mdn-content-scripts-pin]: https://github.com/mdn/content/blob/4c2dd661f375a02207fb78c49b876193224b400b/files/en-us/mozilla/add-ons/webextensions/content_scripts/index.md#L238
[mdn-bss]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/manifest.json/browser_specific_settings
[mdn-host-permissions]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/manifest.json/host_permissions
[mdn-match-patterns]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/Match_patterns
[mdn-optional-host]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/manifest.json/optional_host_permissions
[mdn-session]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/API/storage/session
[mdn-sidebar]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/API/sidebarAction
[mdn-user-actions]: https://developer.mozilla.org/docs/Mozilla/Add-ons/WebExtensions/User_actions
