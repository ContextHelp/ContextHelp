# ctxt browser extension (early draft)

Chrome and Firefox for desktop (Manifest V3; Chrome 116+, Firefox 140+) extension that
captures pages into a ctxt server, from one codebase. Built on
[Exo](https://github.com/ExoFramework/exo). Talks to `dpkms serve` over HTTP
only.

- Side panel: the only extension surface (there is no popup). It opens in
  the browser's side panel (Firefox: sidebar) or, per the "Open ctxt in"
  setting, in a popup window (see Where ctxt opens). A header over every
  screen but settings holds the mark, the server pill and the settings gear, with the
  Capture / Recent nav under it (see Panel shell). Its start view is the
  capture form: kind tabs Page / Selection / Element, hints with
  `@mention` / `#tag` completion and suggested chips, an optional note
  (same completion) and the stance; the panel footer says where captures
  go and holds the submit button (see Capture form).
- Settings: a root listing Servers, Defaults, Open ctxt in and Privacy,
  each with a line saying what it holds now, and one page at a time with
  its own Save (see Settings). The options page opens in a tab of its own
  on every browser; the side panel's gear shows the same settings in the
  panel, in place of the capture form (see Where ctxt opens).
- Keyboard commands: "Capture the current page" (`clip-page`, Alt+Shift+C),
  "Capture the selected text" (`clip-selection`, Alt+Shift+S) and "Switch
  profile" (`switch-profile`, Alt+Shift+P); Option+Shift on macOS.
  Ctrl/Command+Shift+C is taken by DevTools inspect and Ctrl/Command+Shift+P
  opens a private window in Firefox. Chrome allows at most four suggested
  keys; three are used. The clip commands open the side panel and ask the
  worker for a capture of the tab, which is not built yet;
  `switch-profile` opens the side panel on its profile list. Change them at
  `chrome://extensions/shortcuts` (Firefox: `about:addons` → gear →
  Manage Extension Shortcuts).
- Context menus: on a page "Capture page to ctxt", "Capture element to
  ctxt", "Open ctxt side panel"; on selected text "Capture selection to
  ctxt", "Capture page to ctxt", "Capture element to ctxt" (element capture
  also on links, images, media and fields); on the toolbar button "Open side
  panel". Each opens the side panel; the capture items also ask for a
  capture.
- Only `http` and `https` pages can be captured. `utm_*` parameters and the
  URL fragment are removed before sending.

## Screenshots

Taken by `make screenshots-browser-ext` (`e2e/screenshots.shots.ts`): the
production build in Playwright's Chromium against a throwaway dpkms, on a
fixture page served from localhost, with fixed data, ports and server
timestamps, so a rerun writes the same files. Side panel views are
360x800, the rest 1280x800. Not shown: the toolbar badge and the
browser's own permission prompt, which the browser draws outside any page
the harness can capture.

| View | Light | Dark |
|---|---|---|
| Capture form, Page tab: the page captured before, hints with suggested chips | [capture-page.png](docs/screenshots/capture-page.png) | [capture-page-dark.png](docs/screenshots/capture-page-dark.png) |
| Capture form, Selection tab | [capture-selection.png](docs/screenshots/capture-selection.png) | [capture-selection-dark.png](docs/screenshots/capture-selection-dark.png) |
| Capture form, Element tab | [capture-element.png](docs/screenshots/capture-element.png) | [capture-element-dark.png](docs/screenshots/capture-element-dark.png) |
| Captured before, Details open: captures, mentions and Related | [seen-before-related.png](docs/screenshots/seen-before-related.png) | [seen-before-related-dark.png](docs/screenshots/seen-before-related-dark.png) |
| Profile switcher open | [profile-switcher.png](docs/screenshots/profile-switcher.png) | [profile-switcher-dark.png](docs/screenshots/profile-switcher-dark.png) |
| Settings root: four pages, each with a summary | [settings-root.png](docs/screenshots/settings-root.png) | [settings-root-dark.png](docs/screenshots/settings-root-dark.png) |
| Defaults with the pipeline list open; the whole page | [settings-defaults.png](docs/screenshots/settings-defaults.png), [settings-defaults-full.png](docs/screenshots/settings-defaults-full.png) | |
| Open ctxt in; Privacy; review of queued captures on | [settings-open-in.png](docs/screenshots/settings-open-in.png), [settings-privacy.png](docs/screenshots/settings-privacy.png), [settings-review-on.png](docs/screenshots/settings-review-on.png) | |
| Servers page, configured (the token field stays empty: a saved token is never shown) | [options.png](docs/screenshots/options.png) | [options-dark.png](docs/screenshots/options-dark.png) |
| Servers page on first run, not configured | [options-first-run.png](docs/screenshots/options-first-run.png) | [options-first-run-dark.png](docs/screenshots/options-first-run-dark.png) |
| Server access before Save: asked for when you save | [site-access.png](docs/screenshots/site-access.png) | [site-access-dark.png](docs/screenshots/site-access-dark.png) |
| Server access once granted | [site-access-allowed.png](docs/screenshots/site-access-allowed.png) | [site-access-allowed-dark.png](docs/screenshots/site-access-allowed-dark.png) |
| In-page card on a text selection | [in-page-card.png](docs/screenshots/in-page-card.png) | [in-page-card-dark.png](docs/screenshots/in-page-card-dark.png) |
| Element picker over a figure | [element-picker.png](docs/screenshots/element-picker.png) | [element-picker-dark.png](docs/screenshots/element-picker-dark.png) |
| Server down: a queued capture in Recent captures, the header unreachable | [offline-outbox.png](docs/screenshots/offline-outbox.png) | [offline-outbox-dark.png](docs/screenshots/offline-outbox-dark.png) |

<img src="docs/screenshots/capture-page.png" alt="Capture form, Page tab" width="240"> <img src="docs/screenshots/seen-before-related-dark.png" alt="Captured before and Related, dark" width="240"> <img src="docs/screenshots/in-page-card.png" alt="In-page card on a selection" width="480">

## Layout

```
exo.config.ts        browsers, firefox overlay, permissions, permission policy, justifications, raw manifest hatch
catalog.json         contribution catalog entry (.github/catalog.schema.json)
public/icon/         toolbar and store icons (16, 32, 48, 128): the accent "c" tile
src/entrypoints/     background.ts, content.ts, sidepanel/, options/
src/ui/              tokens, shadcn primitives, ctxt composites (any page)
src/data/            DataProvider, hooks, event feed, worker RPC source (any page)
src/routes/          route targets, memory/hash history, route components (any surface)
src/models/          readable-page model, html to markdown, payload cap; captures outbox (IndexedDB),
                     capture state machine, daily capture limit; lookups cache (IndexedDB);
                     page-captures cache (memory)
src/content/         content-script side: extract, selection anchor, element picker, in-page card,
                     ingest preview, highlight repaint and hover card (repaint/)
src/jobs/            capture.submit job: retries, backoff, outbox repair
src/worker/          worker-only: API token store, settings, api and capture services, content client,
                     navigator, URL lookups, highlight repaint (revisit), knowledge, the sidebar's page
                     sections
src/services/        service contracts pages call (contracts.ts: capture, lookup, settings, api; knowledge.ts;
                     navigate.ts; page.ts), pipeline routing by host
src/badge/           toolbar badge: error, queued, page count, lookups-off dash
src/permissions/     content script registration (runtime, granted origins)
src/                 shared modules (api, env, hint, url, redact, settings, commands, menus, gestures)
tests/fixtures/      HTML pages the extraction tests run on
tests/               dashboard-ready.test.tsx: route components on hash history in a full-width page
e2e/                 Playwright specs (exo test:e2e); screenshots.shots.ts, the README screenshots
playwright.screenshots.config.ts  Playwright config for the screenshots only (*.shots.ts)
docs/                firefox-smoke.md: manual Firefox checklist; screenshots/: the README screenshots
scripts/             Exo link overlay, third-party notices generator
```

exo derives the manifest from `src/entrypoints/`: `sidepanel/index.html`
becomes `side_panel` (Firefox: `sidebar_action`), `options/index.html` becomes
`options_ui`. Do not add a `popup/` entrypoint.

Entrypoints are additive: any other page under `src/entrypoints/` (e.g.
`dashboard/index.html`) builds with no config change and no manifest change:
no new permission (opening it with `chrome.tabs.create(runtime.getURL(...))`
needs none), the same CSP, and `src/ui/styles.css` scans all of `src/`.
`src/entrypoints.build.test.ts` proves it on a throwaway page in a temp copy
of the project.

## Browsers

`browsers: ['chrome', 'firefox']` in `exo.config.ts`: every build and zip
command handles both, with no per-browser script. App code uses only the
surface both browsers share; per-browser settings live in the `targets`
overlays, one constant per value in `exo.config.ts`:

- `targets.chrome`: the manifest `key` (`CHROME_PUBLIC_KEY`, a public
  key), which pins the Chrome extension id to
  `mibindpgfialdklihhfhnmhgagckgeeg` for unpacked and packed builds alike.
  Only the public key is in the repo; builds need nothing else. The Firefox
  build carries no `key`.
- `targets.firefox`: exo's typed gecko settings, emitted under
  `browser_specific_settings.gecko`: the add-on id `extensionId`
  (`ctxt-browser@ideacrafters.com`, `GECKO_ID`) and `strictMinVersion`,
  Firefox 140 (`FIREFOX_MIN_VERSION`), which Firefox's built-in data
  consent needs; exo derives the same floor and refuses a lower one.
  Firefox for desktop only: there is no `gecko_android`, so the add-on is
  not offered on Firefox for Android, which has no sidebar.
- Data collection (Firefox, `DATA_COLLECTION`, typed `dataCollection`,
  emitted as `data_collection_permissions`):
  required `authenticationInfo`, `browsingActivity`, `websiteContent`
  (the token, page URLs and page content sent to the configured server);
  optional `technicalAndInteraction` (suggestion feedback). Never `none`:
  a server the user runs is still outside the add-on. Accept/dismiss
  decisions on suggested chips are staged with the capture, but neither
  build sends the server's `suggestions_feedback` capture field until Exo
  can report that grant: `SEND_SUGGESTIONS_FEEDBACK` in
  `src/jobs/capture-submit.ts` is off, the only switch, and
  `src/jobs/capture-submit.test.ts` pins it off.

exo emits the service worker as `background.scripts` for Firefox.

Firefox is built, zipped, checked and manifest-tested. The toolbar button,
the keyboard shortcuts and the server grant run on Exo's panel and
per-target host-pattern primitives, one code path on both browsers. The
Firefox manifest carries no `sidePanel` permission: the `targets.firefox`
overlay excludes it (`permissions.exclude` wins over the raw hatch, and
each target builds from its own copy of the hatch). Firefox stays
build-only, for sideloading, until it passes the
[smoke checklist](docs/firefox-smoke.md).
`make check-browser-ext` runs `exo check --strict` on every declared
browser. Chrome is covered by `pnpm e2e`; Firefox by the manual
[smoke checklist](docs/firefox-smoke.md).

App code stays bundler-portable: `@exo/cli` is imported only by
`src/entrypoints/*` (`defineBackground`, `defineContentScript`) and by
`src/env/build.ts`, the one build env adapter. A unit test enforces it.

## Permissions

| Grant | When | Why |
|---|---|---|
| `storage` | install | the side panel's state (its picked profile and the view to open), until the browser closes; the extension gives web pages and its content scripts no access to it. The API token, settings and daily limits are not kept in this area: they are in the extension's own databases on this device |
| `sidePanel` | install, Chrome only | the side panel (Firefox's sidebar needs no permission) |
| `activeTab` | install | the page under a toolbar click or shortcut |
| `alarms` | install | retry captures across worker restarts; ask the server about sent captures while no extension page is open |
| `contextMenus` | install | the five menu items above: capture page, selection and element; open ctxt side panel; open side panel |
| `tabs` | runtime, when page lookups are turned on; given back when they are turned off | read the active tab URL for lookups |
| `scripting` + page hosts (`<all_urls>`) | runtime, first clip on each origin, asked by the side panel's Clip button | run the capture script on granted sites, never the server |
| server origin (`<all_urls>`) | runtime, when the user saves or tests the connection | send captures |

No host is granted at install. `<all_urls>` is the only optional host
pattern; it covers both page capture and any server. Chrome exempts a granted
origin from CORS, so the server needs no rule for the extension origin.

The install-time set is pinned in the raw manifest hatch of `exo.config.ts`;
Firefox drops `sidePanel` through its overlay's `permissions.exclude`, so it
gets four. None shows an install warning. Chrome's five trip exo's
`permission-count` rule, so the config waives that rule (and only that rule).
`src/manifest.build.test.ts` builds production for both browsers and checks
each emitted `manifest.json` against its exact set, so adding a permission or a required
host fails `pnpm test`. Justifications live in `exo.config.ts`; `exo zip`
writes them to `.exo/permissions.md` for store review.

## Setup

Requires Node as pinned in the repo `mise.toml` (also `engines.node`) and pnpm
as pinned in `packageManager`.

`@exo/*` is not on the registry yet. Until `@exo/*` 0.1.0 is published, link
a local, built Exo checkout:

```sh
# in the exo checkout: build the packages once
pnpm install && pnpm --filter @exo/cli... build

# here
EXO_LOCAL=/path/to/exo scripts/link-exo.sh
```

`.npmrc` points the `@exo` scope at a registry that never resolves, so a plain
`pnpm install` fails instead of fetching look-alike packages from npm. It
changes to the real registry once `@exo/*` is published.


`EXO_LOCAL` is the Exo working tree (the directory containing `packages/`).
`scripts/link-exo.sh` runs `pnpm install` with `scripts/local-exo.pnpmfile.cjs`,
which rewrites every `@exo/*` dependency to a `link:` path under `EXO_LOCAL`,
except `@exo/e2e`, installed as a `file:` copy: a link would resolve its
`@playwright/test` peer from the Exo checkout, a second Playwright with another
browser revision, and no spec would run. The copy resolves the peer to this
project's exact pin. The overlay is dev tooling kept in this repo; it goes
away with the published packages.
No lockfile is read or written, so no machine-specific path is committed.
Rebuild the Exo packages after pulling Exo changes.

Once `@exo/*` 0.1.0 is published, a plain `pnpm install` works and a lockfile
can be committed.

CI's `extensions` job checks out Exo at `EXO_REF` (a full commit SHA in
`.github/workflows/ci.yml`), builds it, links it the same way, then runs
`pnpm check` (`exo check --strict` on every browser in `exo.config.ts`),
`exo check firefox --strict`, `pnpm test`, `pnpm build` and `pnpm zip`
(development mode, every configured browser), and uploads one artifact per
browser: `ctxt-browser-chrome`, and `ctxt-browser-firefox` once `browsers`
lists `firefox`; a declared browser without a zip, or one that did not pass
the strict check, fails the job. It then builds `dpkms`, installs Playwright's
Chromium and runs the e2e suite (see E2E). These artifacts are development builds, a
development aid: never publish them (see Release). Run the same steps from the repo root with
`EXO_LOCAL=/path/to/exo make ci-extensions`; the checkout must be at
`EXO_REF`, and the first target runs `pnpm install` and `pnpm build` in it.
Bump `EXO_REF` when the extension moves to a newer Exo.

## Modes

One codebase, three exo build modes: `development` (default for `exo dev`),
`staging`, `production`. Pick one with `--mode`; `exo.config.ts` is a
`defineConfig(({ mode, env, publicEnv }) => ...)` function, and the bundle
reads `mode` and `env` from `@exo/cli/env` in `src/env/build.ts` only. See
exo's `modes` doc.

| | development | staging | production |
|---|---|---|---|
| Name | `ctxt (dev)` | `ctxt (staging)` | `ctxt` |
| Default server | `EXO_PUBLIC_CTXT_SERVER_URL`, committed in `.env.development` (`http://127.0.0.1:8080`) | `EXO_PUBLIC_CTXT_SERVER_URL` (required) | `EXO_PUBLIC_CTXT_SERVER_URL` (required) |
| Output dir | `.exo/dist-<browser>-mv3-development` | `.exo/dist-<browser>-mv3-staging` | `.exo/dist-<browser>-mv3` |
| Zip | `ctxt-browser-0.1.0-<browser>-development.zip` | `ctxt-browser-0.1.0-<browser>-staging.zip` | `ctxt-browser-0.1.0-<browser>.zip` |

`<browser>` is `chrome` or `firefox`; each build and zip command writes both.
Select one with `exo build firefox` or `exo zip chrome`.

Modes change only the env values (`MODE`, `EXO_PUBLIC_*`), the name, the
badge and the default server; the user can
point any build at another server in options. A missing or invalid
`EXO_PUBLIC_CTXT_SERVER_URL` fails the build and `exo check`. Distinct names
and output dirs let the three builds install side by side; dev and staging
show a badge in the side panel and options page. `exo build` and `exo zip`
always bundle with `NODE_ENV=production`, whatever the mode or the shell's
`NODE_ENV`, so every zip, dev included, has React's production runtime;
only `pnpm dev` runs React's development build.

Setting values. `EXO_PUBLIC_CTXT_SERVER_URL` reaches the bundle (exo only
exposes `EXO_PUBLIC_*`, so it is public by design; the config reads it from
`publicEnv`). exo layers the files, so there is no custom loader. Precedence,
lowest to highest:
`.env`, `.env.local`, `.env.<mode>`, `.env.<mode>.local`, process env. Only
`.env.development` is committed. Put staging and production values in
`.env.staging.local` / `.env.production.local` (gitignored) or in CI env;
never commit them.

```sh
pnpm build:dev
EXO_PUBLIC_CTXT_SERVER_URL=https://ctxt-staging.example.test pnpm build:staging
EXO_PUBLIC_CTXT_SERVER_URL=https://ctxt.example.test pnpm build:prod
pnpm check:dev | check:staging | check:prod   # exo check --strict --mode <mode>
pnpm zip:dev | zip:staging | zip:prod
```

Server URLs, the build default and the saved setting alike, must be https;
plain http is allowed only for loopback hosts (`localhost`, `*.localhost`,
`127.0.0.0/8`, `[::1]`). A URL with a user name or password is rejected. A saved URL that fails this check is ignored and the
build default is used.

### Settings

The settings root lists four pages; each row says what its page holds now
("Home (active) · 1 server", the server named as the header pill names it,
so by its host while it has no name; "Profile research · no default stance · server
pipeline", "Side panel", "Page lookups off · redaction default · domains").
A page has a save bar at its foot: "No unsaved changes" with Save off,
"Unsaved changes" with Cancel and Save, "Fix 1 field to save" while a field
is marked, then "Saved.". Opening a page moves focus to its title; Back
returns to the root with focus on that page's row and drops edits not
saved. A field that fails the check is marked, described by its reason and
focused, as before. A settings write from anywhere (another page, the
panel, the worker) refreshes the root; settings that cannot be read say
why, with Retry.

- **Servers** mirrors one entry of the CLI's `server.urls` (`name`, `url`,
  `token`): it is pre-filled with the mode's default instance, and the URL
  and token can be overridden. Test connection and Forget token are here.
- **Defaults**: the profile (a list of the server's profiles; none means
  the server's default, shown as "No default" when the server marks none),
  the pipeline (a list of the server's pipelines, archived ones left out;
  the list needs a token that may read pipelines, otherwise the field takes
  a typed name and says why; open, a list holds its place under the field,
  so the fields after it move down rather than hide under it), the default
  stance for highlights (`neutral`)
  and for page and element captures (none; picking the chosen stance again
  saves none), and the stance style (how every stance picker draws the
  five stances: Thumbs and faces, Faces, Swatch, Emoji or Icon and label;
  Thumbs and faces by default).
- **Open ctxt in**: Side panel (Firefox: Sidebar) or Window (see Where
  ctxt opens).
- **Privacy**: page lookups, redaction (a preset and your exact text; see
  Privacy below), the domain lists (each entry a chip: type it and press
  Enter or comma; × removes it; Backspace in the empty field takes the last
  one back to edit) and "Review queued captures after a server change".

The capture form applies these to the next capture (the in-page card will
too). The token is not among them.

They are kept in the extension's own database on this device (IndexedDB),
which only the extension's background worker opens; the extension gives web
pages and its content scripts no access to it (`src/worker/settings-store.ts`,
defaults and rules in `src/models/settings.ts`). The stance style is kept
there too, by the shared rating control's preference, given that database
instead of its `storage.sync` default; it is never seeded, and while none
is saved, or the saved one is no longer offered, pickers draw thumbs and faces. This relies on the browser
keeping web content out of the extension's database; on Firefox, the
browser-side checks this relies on, for this database and for the token's
database, have not been independently verified (ADR-092 rule 10).
The domain lists and your redaction patterns stay on this device: no request
carries them. The settings are removed from this device when you uninstall
the extension. If the browser cannot read a setting, the extension says so
and stops what that setting controls (for example, it sends nothing until
the server address is saved again) instead of using a default, and saving
a settings page leaves that setting alone unless you enter it again
("Enter a new value"). A fresh install starts from this build's server and
the defaults above.

Changing the server to another origin (scheme, host or port) clears the
default profile and the default pipeline, the profile picked in the side
panel and the token, unless the same save enters new ones: nothing chosen
for one server goes to another. The Servers page says so as soon as the
typed server is on another origin.

Captures queued for one server are held when the server changes (see
Recent captures). With "Review queued captures after a server change" on
(the default), they wait until you resend or discard them. With it off,
the worker resends each one to the new server as Resend would (same key,
the profile and pipeline stamped again for that server, its daily limit
counted); one the new server refuses stays held and is not tried again
until the server changes once more. Only captures held after it was turned
off are resent: the time it was turned off is stored with the setting,
in the same write, so a worker restart resends none held before (a save
that fails keeps both as they were); those stay held for you to resend or
discard. Turning it on clears that time.

## Where ctxt opens

**Options page.** It opens in a tab of its own on every browser: the
manifest carries `options_ui.open_in_tab: true` (Exo's default;
`src/manifest.build.test.ts` pins it for both targets, and `exo check
--strict` shows no `options-embedded` warning). An embedded page shows
inside `chrome://extensions`, which Brave and other Chromium derivatives do
not render: the Options entry lands on the extension details page. No code
calls `runtime.openOptionsPage()` (a test refuses that call anywhere in
`src/`).

**Settings in the side panel.** The header's gear ("Settings"), and the
"Open settings" button shown under the header while the server is
unreachable or rejects the token, open no tab: the panel shows the
settings root in place of the capture form and the header, in a region
named "Settings": the app header (mark, server pill, gear), nav and
footer are not drawn while they show, so their Back bar tops the panel
(0-51 px) and the cards start 16 px under it. Back is as wide as its
content; the title is centred in the rest of the bar, before a 64 px block
at its right end. No connection alert shows over settings (their server
pages show the connection's state); Back brings it back. The root's Back
returns to the form. The form's draft is kept. Focus moves to the
settings' title, and closing them returns it to the gear; a route
handed to the panel (a gesture, a related object) leaves them. All open them with one function, `openSettings`
(`src/entrypoints/sidepanel/Sidebar.tsx`), which can open a page directly:
the lookups-off banner opens Privacy. The options page and the panel
mount the same view (`Settings`, `src/entrypoints/options/`), whose width
comes from its container.

**Side panel or window.** The setting "Open ctxt in" picks where the
toolbar button, shortcuts, menus and the address bar open the sidebar page:

| Choice | Opens |
| --- | --- |
| Side panel (default) | the side panel (Firefox: sidebar), in every browser, Brave included |
| Window | the sidebar page in a 400 px popup window |

Brave has the side panel API, but `sidePanel.open()` may resolve there
without showing anything, so no fallback can notice. ctxt does not switch
on its own: choose Window there if the side panel stays empty. A stored
choice that fails the check reads as the side panel, at worker start and in
settings.

Every open goes through `PanelOpener` (`src/panel.ts`), which holds the
setting in memory and calls Exo's
`panel.open(target, { prefer })` synchronously inside the gesture: nothing
is read first. A gesture that wakes the worker comes before any storage
read: until then it asks for the side panel. Exo falls back to a popup window, then a tab,
when the native panel is missing or rejects (a lost gesture, a browser
without `sidePanel`); the worker logs that fallback with its cause
(`panel: the side panel did not open; opened a window instead:`), and a
window or tab in place of the asked surface for any other reason.

Toolbar button: with the side panel, Exo's `openOnActionClick` keeps
today's behaviour (Chrome opens the panel itself, Firefox's click listener
toggles the sidebar). With a window, that behaviour is turned off and the
action click handler opens the window; a click that woke the worker opens
it once the setting is read (a window needs no gesture).

**Which window it acts on.** In the side panel, the sidebar acts on the
window it sits in. As a window (or a tab, Exo's last fallback) its own
window holds only itself, so it follows the last focused normal window
(`src/followed-window.ts`): "this page", the capture form's tab, the page
sections, the element picker and the routes a gesture hands over (an
omnibox search, an object link) are all about that window's active tab,
and move when the user focuses another normal window. Popup windows,
ctxt's own included, and private windows are never followed; when the
followed window closes, the last focused normal window is followed. A
route waits in session storage until the sidebar follows the window it
was handed for.

Known limits: every window-mode gesture opens another ctxt window (Exo's
`panel.open` creates one per call); with an older ctxt window still open,
both follow the same normal window and either may take a route handed
for it. On Firefox with Window chosen, a toolbar click that wakes the
background script also toggles the sidebar once.

- Domain lists, one entry per line: `example.com` matches that host only.
  On the allow list `*.example.com` matches its subdomains only; on the deny
  list it matches `example.com` too, so a deny entry fails closed. An empty
  allow list allows every domain; the deny list wins.
- Lookups send the address of each visited page to the server, so they are
  off, and the toggle disabled with the reason shown, while the server is not
  on a loopback host. Turning them on asks the browser for the optional `tabs`
  permission; if it is refused, lookups stay off and the page says so.
  Turning them off gives the permission back, and so does leaving the
  Privacy page (Cancel, Back, closing settings) before lookups turned on
  are saved. Saving other Privacy fields leaves the lookups choice as
  saved, so one kept while the server is not local comes back with a local
  server. Lookups are also off while
  the lookups setting, the server address, the domain lists or the default
  profile cannot be read.
- With lookups on, the toolbar button shows how many objects have the page
  as their source or their source key (empty for none), once a tab finishes
  loading or is activated, 500 ms after its last update, one lookup per tab
  at a time. The worker looks up the canonical URL (fragment and tracking
  keys dropped) with
  `GET /api/v1/search?q=source=="<url>",source_key=="<url>"&limit=5&history=false`
  (`,` is OR), plus the profile captures go into: the profile picked in the
  sidebar for the server in effect, else the options default, if either is
  set. The server does not narrow the count by profile today, so it is the
  same for every profile.
- What a lookup matches: a page capture from this extension posts the tab
  URL as it was and the canonical URL as its source key, so it is counted
  whatever tracking keys or fragment the tab URL had. A selection's source
  key is the canonical URL plus `#sel:<hash>` and never matches; its source
  is the tab URL, so a selection is counted only when it was taken on a tab
  whose URL was already canonical. Objects other clients stored under a
  non-canonical URL with no canonical source key (a URL with tracking keys
  saved from the CLI, say) are not counted: the server does not canonicalize
  sources yet.
- The worker never looks up a page on a denied domain, a non-http(s) page,
  or a URL with a credential-shaped query key (`token`, `key`, `code`,
  `session`, `sig`, `signature`, `password`, `auth`, `X-Amz-*`, `X-Goog-*`),
  and sends nothing
  without the `tabs` permission. It reads the settings again right before a
  URL leaves. Before the first URL goes to a server, it searches once for a
  random nonce; URLs go only to a server that answers `X-Search-History: off`.
  The answer is held in the worker's memory, so the search runs once per
  server each time the browser starts the worker, and again after the server
  changes. A server that does not confirm it, then or on any later lookup,
  gets no URL lookups, and options and the sidebar say why.
- What a lookup keeps, in this browser only: for a page with objects, its
  canonical URL, the server origin and profile it was asked with, the count
  and up to five object ids (IndexedDB `ctxt-lookups`); for a page with
  none, the same in the worker's memory only. An answer is used for ten
  minutes and deleted after that: expired answers go on the next lookup and
  when the worker starts. Every answer is deleted when lookups are turned
  off, when the server changes, when either domain list changes, when the
  `tabs` permission goes, and on worker start while lookups are off or the
  server is not local. Server events for a new or updated object drop the
  cached answer while an extension page is open. Turning lookups off clears
  every badge; a new server, domain list or profile (in options or picked
  in the sidebar) refetches the active tabs' counts. The lookup service is
  served to extension pages only, never to content scripts. The one
  exception is Highlight repaint: the worker pushes a page's painted
  highlights (quote, stance, note, dates) to that tab's content script,
  which needs them to paint and show the hover card.
- Highlight repaint uses the same rules: with lookups on, once a tab
  finishes loading the worker asks for the page's highlight captures with
  `GET /api/v1/captures?source=<url>&kind=selection&history=false` (the
  canonical URL alone; same gates, same probe; an answer without
  `X-Search-History: off` turns lookups off for that server). See Highlight
  repaint below.
- Redaction is a preset, Default unless changed. It is best effort
  (`src/redact/presets.ts`):

  | Preset | Removes |
  | --- | --- |
  | Minimal | keys and tokens: AWS access and secret keys, GitHub tokens, OpenAI-style `sk-` keys, bearer tokens |
  | Default | Minimal, plus US social security numbers, Luhn-checked card numbers and passwords (a `password`, `passphrase`, `secret`, `pwd` or `pass` name, `:` or `=`, then a value of 6 or more characters) |
  | Strict | Default, plus emails, phone numbers and IP addresses, in the captured text and in an element's selector |
  | Off | nothing; your exact text is not applied either |

  Each preset removes every character the one above it does: all rules
  match the original text and their spans are joined. The key, token, SSN
  and card rules are the server's (`internal/ambient/redact`, checked
  against `src/redact/testdata/parity.json`); the Strict rules are the
  server redaction library's, labels verbatim and patterns too but one
  (`src/redact/testdata/pii.json`, checked against the library by
  `internal/ambient/redact/pii_parity_test.go`). The exception is IPv6:
  both replace a compressed address whole (`2001:db8::8a2e:370:7334` is one
  `<IP>`) and leave a bare `::` alone, but the extension keeps its own
  pattern, which leaves a zone id (`%eth0`) after the address. A full
  address with an IPv4 tail (`2001:db8:1:2:3:4:192.0.2.1`) is one `<IP>` in
  both. An element's selector names a place on the page, not
  page text; under Strict the same rules still run on each id and class in
  it, escapes undone, and a match gives way to its label, CSS-escaped.
  Names and postal addresses are not removed by any preset. The AWS
  secret rule masks any run of 40 letters, digits, `/`, `+` or `=`, so a
  git commit hash in a title or note is masked too. Exact-text entries are matched letter for letter, never
  read as patterns, and applied with every preset but Off.
- While the preset cannot be read, captures are sent with Default; while
  the exact text cannot be read, with none.
- The worker enforces both before sending anything about a page, whichever
  page asked (`src/models/outbound.ts`): capture staging, note to inbox and
  the `capture.submit` job check the page host, and an item's link host,
  against the domain lists, then redact title, note, hints, mentions,
  captured text and a list's search text (`list.query`, and the same
  values in `list.url` and `list.pages`). A refused page sends
  nothing: the request rejects with `CaptureOff` and the side panel shows
  "Capture is off for this site in Options."; a queued capture is marked
  rejected with that text. Page URLs are checked, not redacted (the
  AWS secret rule matches common URL paths), but for the search-key
  values of an item's list URL and pages. The custom list itself is never
  sent to the server. Unless the preset is Off, text matching an entry is
  replaced before sending; with Off, captured text goes out as written.
- The worker refuses an invalid change whole (bad server URL, a domain entry
  that is not a host or `*.host`, an instance name or token that is not text),
  before anything is written.

"Test connection" checks the saved server and token: `GET /healthz`, then
`GET /api/v1/profiles`. The worker answers one of five states:
`connected`; `unauthorized` (401, or 403 on the profile list);
`unreachable` (no answer); `no-access` (no answer, and the extension lacks
the host permission for the server, or the browser refused it when asked);
`error` (any other failure: an error status, an old server). The result
shows under the button, and a failure marks the field to fix: the API
token for `unauthorized`, the server URL otherwise, and the server URL when
the typed one is not a valid URL (nothing is tested then). A marked field
carries `aria-invalid` and the message under it as its description, and
takes focus; editing it, or a later test that passes, clears the mark. The
Save result shows under Save, and a field that fails the check on Save is
marked the same way. A success is announced politely (`role="status"`), a
failure as an alert.

The API token stays in the worker. The side panel and the options page never
read it: they call the worker's `settings`, `api`, `capture` and `inbox`
services (`src/services/`), and the settings they get back say only whether a token is
saved (`src/token-isolation.test.ts`). The worker keeps it in its own
IndexedDB database, `ctxt-secrets`, on both browsers, never in a storage area
(`local`, `sync` or `session`). A content script's `indexedDB` is the page's,
so content scripts cannot open it, and no extension page does. The token is
entered once: it stays when the browser stops and restarts the worker, when
the extension is reloaded, updated, or disabled and enabled again, and across
browser restarts; removing the extension removes it
(`src/worker/start.test.ts`).

The trade-off: the token is on disk, unencrypted, in the browser profile,
like a saved password. Anyone who can read the profile directory, or run code
as you, can read it. Forget token in options removes it from the extension,
and so does a server change, but that is not secure erasure: the old value
can stay in the profile's IndexedDB files until the browser compacts them. If
the profile may have been copied or the computer is shared, revoke the key on
the server (`ctxt auth key revoke`), create a new one and save it in options.
If the browser clears the extension's data (on Firefox, for example, with
"Delete cookies and site data when closed"), the token reads as unset and
options ask for it again (ADR-092 rule 10).

The token is bound to the server origin it was saved for. The worker sends it
only when the configured server is on that origin, so a server URL changed
behind its back never receives it; saving a server on another origin clears
it.

The worker answers `settings` and `api` calls from extension pages of this
extension only (`src/worker/serve.ts`): both services are served with Exo's
`allow: 'extension-pages'`, so a call from a content script (an
`about:blank` or `about:srcdoc` frame included) or another extension is
refused with `SenderNotAllowed` before any method runs. Exo decides from the
sender fields the browser reports, never from what the caller claims. That
covers every write too: saving the token and changing the server URL or any
other setting. A content script runs alongside the page, so whatever it
could ask for, the page could too. Content-script flows that need the worker
get their own narrow service (see Content script service below). The
capture, lookup, knowledge, page, sidepanel and navigate services are served
to extension pages only, the same way.

The server's event stream takes the token too, so only the worker may open
it; no page or content script does (test-pinned). Pages are to receive its
events over a port: the worker accepts that port from extension pages of
this extension only, by Exo's sender check, and disconnects any other
opener, a content script included, before posting anything
(`src/worker/ports.ts`). The worker's message bus sets Exo's
`allowPeers: 'extension-pages'`: a content script's bus port gets one
refusal message and is closed, is never sent an event, and what it
publishes is dropped, never relayed to a page. A refused port does not
reconnect. That
covers only the bus's own ports, hence the separate check on the
event-stream port. The worker relays the server's events onto that port
(`src/worker/events.ts`, see Capture status): each event's kind, or a
resync, never a token or a server payload.

## UI and data layers

`src/ui` and `src/data` serve every extension page (side panel, options, a
later full-tab page) and in-page UI. They never import from
`src/entrypoints/`; `pnpm lint` checks it and the test suite runs the check
(`src/lint.test.ts`, which also lints `src/routes`).

- Tokens: `src/ui/tokens.css` holds every color and the radius under shadcn
  names (`--background`, `--primary`, `--border`, `--ring`, `--radius`, ...),
  the states beside them (`--primary-hover`/`-pressed`, `--accent-pressed`,
  `--raised`, `--disabled`/`-foreground`, `--border-strong`/`-stronger`, the
  status fills `--success-bg`, `--warning-bg`, `--info-bg`,
  `--destructive-bg`/`-border`) plus `--stance-*`, light and dark
  (`prefers-color-scheme`), and the ingest preview outline drawn over web
  pages, `--ingest`, one value for both schemes, 3:1 on a white and on a
  black page (the element picker's hover outline is two-toned, ink with a
  white halo, so it shows on either). `--input` is
  the edge of fields, checkboxes, radios and the switch's off track: their
  only boundary, so 3:1 on every surface. Hover (`--accent`), pressed
  (`--accent-pressed`, a 1.1:1 step past hover), `--raised` and
  `--disabled` are four different values in each scheme. `--raised` is the
  design's raised token (white light, #2a323e dark); hover stays a visible
  step from it, so a hovered kind tab never reads as the selected one. `--success-border`
  edges the Captured before banner; `--border-dashed` frames an empty place
  (the pick prompt, empty lists); `--picker-clear-edge` and `--picker-count`
  are the picker bar's Clear edge and count line; `--elevation-pop`, `-card` and `-bar`
  are the shadows of a list over a field, the in-page card and the picker
  bar (`shadow-elevation-*`). Neither the side panel nor the options page
  paints a background of its own: the page body takes the browser's
  colour (`color-scheme: light dark`), and only cards, fields and banners draw a fill. The
  contrast tests measure the tokens on the extension's own grounds; on the
  browser's default panel colours every pair holds (light #ffffff, #f8f9fa,
  #f9f9fb; dark #1f1f1f, #202124, #1c1b22, #2b2a33). A lighter dark panel,
  such as an older dark toolbar grey or a custom theme, can fall short, and
  no colour is painted to cover it: on #35363a and #3c3c3c, error text
  `--destructive` #f0786b reads 4.37 and 3.99:1 (text needs 4.5), and the
  field edge `--input` and the unset stance `--stance-none` (#6b7684) read
  2.61 and 2.39:1 (an edge needs 3). Body, secondary, link, success and
  warning text and the stance colours still hold there. `src/ui/theme.css` maps them onto the
  Tailwind theme (`bg-primary`, `bg-stance-agree`, `rounded-md`) and holds
  the faces and the type scale (`text-caption` 11, `text-label` 12,
  `text-small` 13, `text-body` 14, `text-title` 16, `text-h1` 20). Change a
  value there to restyle everything; components name no colors.
  `src/ui/tokens.test.ts` fails on a token nothing uses, on a `var(--x)` that
  nothing declares, and on a color token the dark theme leaves unset;
  `src/ui/tokens.contrast.test.ts` holds every pair to its floor, both schemes.
  `cn()` (`src/ui/lib/cn.ts`) knows the type-scale names as font sizes, so
  `cn('text-body text-muted-foreground')` keeps both; a new `--text-*` size
  goes in its list too (a test compares the two).
- Type: Inter (`font-sans`) and JetBrains Mono (`font-mono`) ship with the
  extension, Latin and Latin Extended only (`src/ui/fonts.css` declares the
  `@fontsource-variable/*` faces for those two subsets; other scripts use the
  system faces; no font is fetched from the network). Those subsets carry
  no ✓ (U+2713), so a suggested chip draws Inter's own ✓ outline as an
  inline svg sized in em (the check and a space wide, one Inter line
  tall, on the baseline) rather than letting a system face set a taller,
  heavier one. Captured content (page titles, quotes) is set in
  `font-serif` (Georgia); controls stay sans. Text is drawn with greyscale
  antialiasing (`-webkit-font-smoothing: antialiased`,
  `-moz-osx-font-smoothing: grayscale` on `:root` and `:host` in
  `theme.css`), as the design draws it; subpixel smoothing makes light text
  on dark look heavier. Shadow roots cannot declare a face, so in-page UI
  falls back to the system faces. Chrome gives extension
  pages an unlayered `body` font of its own; `styles.css` (extension pages
  only) answers it with one unlayered `:root body` rule.
- States: one keyboard focus ring everywhere, the `focus-ring` utility
  (2px solid `--ring`, 2px gap) on `:focus-visible`. Buttons: primary in the
  accent with hover and pressed fills; outline/secondary on `--secondary` with
  a line; red only for destroy, drawn as an outline; disabled in the
  disabled pair, never faded. `src/ui/primitives/states.test.tsx` pins them,
  and fails on a shared piece that keeps a ring-shadow focus or fades a
  disabled state. The selected kind tab is the `--raised` fill alone, no
  bar under it (in forced colours, which drop fills, a 2px `Highlight` edge under it); a checked checkbox has a
  `--primary-strong` edge, a checked radio its edge and dot. `Switch`
  (`src/ui/primitives/switch.tsx`) is a Radix switch: off, the strong-line
  track and the thumb each inside a 1px `--input` edge; on, the ink track.
- Motion: under `prefers-reduced-motion: reduce`, `theme.css` turns every
  transition off and ends animations at once (one iteration), in the
  extension pages and the in-page UI alike (`e2e/theme.spec.ts` compares a
  computed transition with and without the preference).
- Primitives: shadcn components in `src/ui/primitives`, generated with the
  shadcn CLI and kept close to upstream. Floating layers portal into the
  container from `PortalContainerProvider` (document body when unset).
- Composites: `src/ui/composites` take data and callbacks as props and size
  to their container (container queries, no viewport breakpoints).
  `StancePicker` is the shared rating control (`@exo/rating`, through its
  React wrapper `@exo/adapter-react/rating`, which mounts with `mountRating`
  and defines no custom element, so it runs in content scripts too): a
  radiogroup of five radios, one tab stop, keys 1–5 and arrows pick, picking
  the picked stance again (or Delete/Backspace) clears it. Each radio is
  named by position and label ("2 of 5, Lean agree"). Three sizes, each an
  appearance of the control: `full` (in-page card, options defaults: icon
  and label; 34px tiles), `compact` (side panel: 36px tiles, 8px apart,
  "keys 1 to 5" beside them), `toolbar` (capture mode: large). Items sit
  at least 6px apart at every size, room for the focus ring. The size sets the scale only; what each stance draws is the
  stance style from options (thumbs and faces, faces, swatch, emoji, or
  icon and label), the same at every size, read from `StanceStyleProvider`
  (thumbs and faces when none is provided, or for a style not offered).
  Thumbs and faces is thumbs up at agree, a smile, a level mouth, a frown
  and thumbs down at disagree, line icons in the stance colour (18px on the
  panel's 36px tiles, 17px on the card's 34px ones); `src/ui/stance-thumbs.ts`
  registers it with the control as its own appearance, under every rule the
  five-face set has. A tile's hover tooltip names the stance and its key
  ("Agree · key 1", `src/ui/theme.css`); the radio's name stays the stance. Extension pages provide the saved
  style (`LiveStanceStyle`, `src/data/stance-style.tsx`: read on open and
  again after every settings write, so a style saved in options redraws
  an open side panel); the in-page card and the capture-mode bar provide
  the one the worker answered (`defaults`, see Content script service).
  The Defaults page's own pickers draw the style picked there before Save.
  `StanceBadge` takes an optional `note` shown beside it; `StanceBadge`,
  `StanceBar` and the stance filter keep the extension's own stance helpers
  (`src/ui/stance.ts`).
- `IconButton` (`src/ui/composites/IconButton.tsx`) is every icon-only
  action: a 28px face (radius 8, 1px line, 15px icon) in a 32px hit area, so
  faces stay 4px apart with no gap between buttons. `quiet` (the in-page
  card's Close) draws no face at rest and a 14px icon in the secondary ink.
  Where a design sets the face on a row's padding (a staged element's
  remove), the wrapper takes the hit area's 2px back each side. Its `label` is required
  (an empty one throws; `aria-label` is not accepted) and is both its name
  and its tooltip, shown on hover and on keyboard focus (`Tooltip`, which
  stays hoverable; Esc hides it). `destructive` draws the line and the icon
  in red. `disabled` sets `aria-disabled`, not the native attribute, so the
  button keeps its tab stop and its tooltip while none of its `on*`
  handlers run (a submit button does not submit). Under reduced motion
  neither the face's colour change nor the tooltip is animated. The
  focus ring sits on the hit area, 2px clear of the face. The tooltip's
  trigger is a wrapper around the button, so the button is not also
  described by the tooltip (the browser would read the name twice);
  `className` places that wrapper. `SearchBox`'s submit and
  `SidebarTrigger` are icon buttons too. Primary actions and destructive
  confirms stay text `Button`s.
- `ProfileAvatar` (`src/ui/composites/ProfileAvatar.tsx`) is a profile's
  initial (of its name after any `namespace:`) on a 20px neutral tile, the
  same for every profile (`--muted` fill, `--foreground` ink, `--input`
  edge; never the action colour), set beside the profile's name; hidden
  from assistive tech, since the name says it. The in-page card's header uses it.
- The control's stylesheet: the picker adopts it into the document or the
  shadow root it renders in, once per root (a `<style>` where sheets cannot
  be constructed). Its rules sit in `@layer exo-rating`; `styles.css` and
  the in-page `card.css` declare `@layer theme, base, exo-rating, components,
  utilities` first, so the control's paint beats Tailwind's preflight and
  utility classes on its parts beat the control (`src/ui/theme.test.tsx`,
  "cascade layers"). Its colours come from `tokens.css`: `--exo-rating-1`..`5`
  are the stance tokens, `--exo-rating-none` and `--exo-rating-on-color` the
  unset gray and the icon on a swatch, the picked item's ring and bar are
  `--foreground` (in the thumbs and face styles a ring only, no bar under
  the glyph: its own stance colour on the tile's own edge, over a
  `--stance-tint` wash; at the compact size, the side panel and the options
  Defaults, in dark that wash is the stance colour blended in sRGB into the
  ground, `--background`, as the design lays it over the ground rather than
  the tile), and `--exo-rating-dim: 1` turns off the control's fade of the
  stances beside a pick. Keyboard focus on a face is the shared
  `focus-ring`, outside the tile: the picked ring and the focus ring show
  together, apart (`e2e/stance.spec.ts`).
- `src/ui/stance.contrast.test.tsx` holds every stance mark to 3:1 against
  what it sits on at rest, light and dark, as the control draws it (its own
  stylesheet with the token mapping, cascade layers included): a swatch's
  fill against the page (`--background`), card (`--card`) and popover
  (`--popover`), or, in the icon and label style, the icon's stroke beside
  its label (the items paint no tint, so the icon sits on the surface). It
  measures the swatch and the icon and label styles at every size, unset, picked, and the unpicked stances beside a pick, and the
  picked item's bar in `--foreground` (`aria-checked` for assistive tech);
  `src/ui/tokens.contrast.test.ts` holds each face, and the picked face's
  tint, to 3:1 on the page and the card;
  test titles and output carry the ratios. Hover grounds are transient and
  are not measured.
- Destructive text draws `--destructive`, the same red as its fills and
  marks (a fill carries `--destructive-foreground`). The `Alert` (default,
  destructive, success, warning, info), the hints field's warning and a
  destructive menu item are held to 4.5:1, light and dark, on what they sit
  on (`--card`, `--popover`, the status fills, and a focused menu item's
  `--destructive-bg`), by
  `src/ui/alert.contrast.test.tsx`, `src/ui/dropdown-menu.contrast.test.tsx`
  and the hints field's contrast test; titles carry the ratios.
- Pages: the options page and the side panel load `src/ui/styles.css` only
  and are built from the primitives and composites.
- Headings: a view's title (`ViewTitle`) is an `h2` with the card title's
  look (`CardTitle asChild`). Loading shows `Skeleton` (`role="status"`,
  named "Loading"), never loading text.
- In-page UI: `mountInShadow(host, { css })` mounts React in a closed shadow
  root with the stylesheet and the portal container inside it. Pass the
  built stylesheet as a string (`import css from '../ui/styles.css?inline'`).
- Data: wrap a page in `<DataProvider source={...} events={...}>` and read
  with `useSearch`, `useObject`, `useEntity`, `useProfiles`, `useCaptures`,
  `useRecent`, `useJobs`, `useSession`, `useActiveProfile`, `useList`, `useThisPage`, and for the capture
  form `useConnection` (the connection test per saved server, one answer
  for 30 s however many views ask; a settings change or
  `useRetestConnection` tests again at once),
  `useIsOwner` (false until known or when the check fails). Suggested chips
  and `#`/`@` completion are not data hooks: the form calls the worker's
  suggest service (see Suggestions). A page builds its source with `createWorkerSource(watched)`
  (`src/data/rpc-source.ts`): knowledge reads over the worker's knowledge
  service, recent captures over the capture service, the connection test
  over the settings service, the owner check over the api
  service, the active profile over the session service and "make default"
  over the settings service, the page sections over the page service
  (`createWorkerSource(settingsChanged, { windowId, tabChanged })`). The
  worker's `settings:changed` (any settings write) re-reads the session;
  `tabChanged` re-reads the page sections. Cache keys carry the active
  profile, so a switch reads afresh; the worker reads the profile itself for
  search, the page sections, suggested chips, completions and related, never
  the one a page passes. A source
  method that throws `NotSupported` makes the hook report `supported: false`:
  hide the feature. Multi-row reads come in pages (`{ items, cursor? }`):
  `useSearch` and `useEntity(...).backlinks` expose `hasMore` and
  `fetchMore()`.
- Knowledge contract (`src/services/knowledge.ts`): every multi-row read
  takes `{ cursor? }` and returns a page (search, backlinks, object history,
  list items, jobs). An object's `version` is a number, the one the server
  sends on reads and takes back as If-Match; pass it from `objects.get()` or
  a history revision straight to `objects.patch(id, patch, { ifMatch })`
  once a page edits objects; the worker does not serve `objects.patch` yet.
  Object history and lists are provisional (no server side yet).
- Live events: `createPortFeed({ connect })` (`src/data/events.ts`) is a
  page's view of the server's events, over the worker's event-stream port;
  one feed can serve several providers on a page. Pages get each event's
  kind (`job.completed`, `job.failed`, `object.ingested`,
  `object.updated`) and nothing else; `DataProvider` refreshes what it
  makes stale. See Capture status.

## Side panel: this page, related, search

The page view (`#/page`) shows the page in the window's active tab, with a
search box above it; the capture form's Page tab shows the same page in its
Captured before banner (see Capture form). The Capture view has no search
box: search is on Recent and the page view.

- This page: the object first captured from the page, with its type,
  title, status, profile (or "Global"), tags and mentions. A mention opens
  its entity in the sidebar with the objects linking to it (backlinks); a
  title opens the object. On `/page` a "Capture this page" button goes back
  to the capture form.
- Related: objects sharing the object's first three mentions
  (`related=="<mention>"`, OR-chained with RSQL `,`), the object itself left
  out. The query is built from the object's mentions, so it says which
  captured page you are on: it goes under the same rules as the URL lookup
  and with `history=false` (see below). A page not captured yet shows its
  title and "Not captured yet."; its Related section has no rows and says
  "Nothing related until this page is captured: its title is not sent to
  find others." Its title is not sent before a capture; there is no
  similar-by-title fallback. Draft text in the capture form is never sent.
- Captures from this page ([US-0423](../../docs/stories/capture/US-0423-stance-highlights.md)): every highlight captured from the
  page, from the same page-captures read revisit paints from (same rules,
  same 10-minute memory cache; the sidebar's read sends nothing to the
  tab). Each shows its quote, a stance bar, and the stance with the note
  beside it. Someone else's capture (the server answers it without a
  stance) shows a gray bar and no stance or note, and counts toward no
  value. A filter row above: "All" and each stance with its count over
  your own captures; a stance no capture holds is dimmed and cannot be
  picked; keys 1–5 pick, as in the stance picker.
  - "Not on page anymore": captures whose anchor did not resolve when the
    tab last painted this page, listed apart. Until repaint is wired to
    tabs (no tab paints yet) this list stays empty.
  - Captures past the paint limit (500 per page, 1 MiB per message) are not
    listed; "N more captures are not shown: over the limit for one page."
    says how many. When the server's answer says more follow (`next_cursor`
    not null): "The server holds more captures from this page than it
    sent."
- Stance spread (`GET /entities/{slug}/stance`): for the first three mentions of the
  page's object, "15 captures · 8 for, 3 against" with a stance bar
  (for: agree, lean agree; against: lean disagree, disagree). Each count
  opens its search in the sidebar: `mention=="ctxt://entity/<slug>"`, with
  `;stance=in=(agree,lean-agree)` or `;stance=in=(lean-disagree,disagree)`.
  The spread is read without a profile, so its counts are those searches'
  totals and span all your profiles, even while the panel shows one. A
  token that is not the owner's gets 403 `OWNER_ONLY_FIELD` and the spread
  is hidden.
- Each section has its own loading, empty and error state; a result opens
  in the sidebar.
- Every request a page visit can send, all to the configured server, all
  under the lookup rules: lookups on, a server on this computer, the `tabs`
  permission, not a private window, a web page with no credential-shaped
  key, the domain lists, and the server's `X-Search-History: off` answer.
  1. History check: once per server per worker lifetime, before the first
     lookup, a search for a random value with `history=false`; nothing about
     the page.
  2. URL lookup: `GET /api/v1/search?q=source=="<url>",source_key=="<url>"`
     with `history=false`, the page's canonical URL (cached 10 minutes;
     an answer missing a page of results or the by-key lookup is shown,
     not cached, and the next look asks again).
  3. Object read: `GET /api/v1/objects/<id>` for the first object the lookup
     found.
  4. Related: the object read again, then
     `GET /api/v1/search?q=related=="<mention>",…` with `history=false`. It
     goes only for an object the lookup found for the tab's page, after the
     rules are checked again right before it is sent. An answer without
     `X-Search-History: off` shows no rows and turns lookups off for that
     server.
  5. Captures: `GET /api/v1/captures?source=<url>&kind=selection&history=false`,
     the canonical URL, shared with revisit's cache. An answer without
     `X-Search-History: off` shows nothing and turns lookups off.
  6. Stance spread: `GET /api/v1/entities/<slug>/stance?history=false`, for
     up to three mentions, under the related search's rules: only for the
     object the URL lookup found for the tab's page and a mention that
     object carries, after the history probe (asked again when the worker
     restarted with the lookup still cached), to the same server and
     profile, with the rules checked again right before it is sent. The
     slug goes, not the URL, but it tells the server which page is open.
     An answer without `X-Search-History: off` shows nothing and turns
     lookups off for that server.
  7. "Open in dpkms UI": `GET <server>/ui/`, once per sidebar session, only
     while lookups are on; no page data, no cookies, no token, redirects not
     followed. The link shows only when it answers 200. With lookups off
     there is no link and no request.

  The worker reads the window's active tab itself (the sidebar passes only
  its window id). When a rule stops a request, the section says why and
  nothing more is sent: no page in this window; private window; lookups
  are off; the server is not on this computer; the browser did not allow
  reading tab addresses; not a web page or a secret-looking address; the
  domain lists leave the site out; the server does not confirm it skips
  search history; a setting or the page changed while it was being looked
  up (try again); that capture is not from the page in this tab. If a setting
  changes while a request is in flight, the reason shown is the new one.
- Private windows: a tab in a private window is never looked up, even when
  the extension is allowed there, and the sidebar says "This page is not
  looked up: it is in a private window."
- Search: what you type in the search box goes to the configured server
  (`GET /api/v1/search`), whatever the lookup settings, with the profile the
  worker reads (the sidebar's pick on that server, else the options
  default; with no pick and a default that cannot be read, nothing is
  searched). It is recorded in the server's search history like any search.
  Results open in the sidebar (`/browse?q=`).
- The worker broadcasts `activeTab.changed` (window and tab ids only, no
  URL or title; nothing for a tab in a private window) on its bus when a tab
  is activated or an active tab finishes loading; the sidebar takes it for
  its own window from extension pages only and reads the page again through
  the worker. A new profile pick or a server event for an object reads it
  again too.
- Omnibox: `sidepanelService.showSearch(q, at?)` opens the sidebar on the
  results through `navigate()` (see below).

### Toolbar badge

The toolbar button shows one state at a time, highest first:

| State | Badge | Tooltip |
|---|---|---|
| A capture failed, was refused, or its token was rejected | red `!` | `ctxt` |
| Captures waiting to send (queued, held for another server, or parked on a rejected token), across all servers | amber count | "2 captures queued" |
| The active tab's page is on the server | green count | "Captured 1 time" |
| Page lookups are off (or the `tabs` grant is not held) | grey `–` | `ctxt` |
| Otherwise | none | `ctxt` |

The green count is the known-page count: how many objects the server holds
for the tab's URL (the `total` of the URL lookup, the same read This page
makes), under the URL lookup's rules. When a capture's server job settles
(done or failed) the worker drops that page's kept lookup and looks up the
tabs showing it again, so the count moves without a reload; a lookup
already in flight for that page is neither joined nor kept. A tab loading
another page loses its count at once. Counts above 999 show `999+` (the
tooltip keeps the number). Any capture change repaints the badge on every
tab, a burst of changes at most twice, and a badge already showing its
state is not painted again. A worker start repaints the error, queued and
dash states without looking pages up again; until a tab is covered by one
of those or looked up, it keeps the count the browser still shows. The colours are
constants beside the tokens (`src/ui/badge-colors.ts`): the worker paints
the badge and reads no CSS. Red `#b42318`, green `#1b7c4a` and grey
`#566070` carry white text (6.57, 5.21 and 6.36:1); the queued amber is
`#e6a100` with dark text `#2b1b00` (7.51:1), the one badge whose text is not
white.

### When a view fails

A render error anywhere in the sidebar shows "The panel could not show this
view." with the error's name and message and a Reload button, never a blank
panel. In the message, a URL keeps only its scheme, host and path (no
credentials, query or fragment), and known secrets are redacted as for
captures; it is cut to 300 characters. The same text and the component stack
are logged to the console as `panel: render:`.

A stored object's mentions arrive from the server as URI records, not
strings; the API client reads each as its canonical string
(`ctxt://entity/<id>`) and drops anything else, so This page, Related and the
stance spread see the mentions as text.

## Omnibox

Type `ctxt`, a space, then a query in the address bar.

- What is recorded, and when:
  - While you type, nothing is recorded. Suggestions are asked for only
    through the lookup gate: lookups on, the server on this computer, and
    the server's answer to the history probe confirming
    (`X-Search-History: off`) that it records nothing for a `history=false`
    search; the gate is
    checked again after the probe, and the text goes with `history=false`.
    When any of that fails there are no suggestions and the text is not
    sent. An answer without the header is dropped and turns lookups off
    for that server.
  - Enter is an explicit search: the sidebar opens on the results
    (`/browse?q=`), and the server records that query in its search
    history, as it does when you submit the sidebar's search box. A picked
    suggestion opens its object instead; no search is sent for it.
- Private windows are never searched. When the focused window is private,
  or the extension cannot tell (no focused tab, or the read failed or has
  not come back yet), nothing goes to the server: no suggestions (the list
  stays empty) and Enter opens nothing.
- Suggestions: up to five rows, asked for 250 ms after the last keystroke.
  A reply to an older query, or one that arrives after Enter or Escape, is
  dropped. Blank or over-long input sends nothing. A row shows the title the
  sidebar shows; `<` and `&` appear as look-alikes (`‹`, `＆`) because Chrome
  reads the text as markup.
- Titles of your saved objects appear in the browser's address bar list,
  where anyone who can see your screen (a screen share, say) can read them.
- Enter opens the panel on the focused window. Firefox counts Enter in the
  address bar as a user action only from 143
  ([bug 1542358](https://bugzilla.mozilla.org/show_bug.cgi?id=1542358), fixed
  in 143; MDN's User actions page says 142). On 140 to 142 the sidebar does
  not open, but an open one moves to the results.
- The `omnibox` manifest key is not a permission. Chrome shows install
  warnings for permissions
  ([permission warnings](https://developer.chrome.com/docs/extensions/develop/concepts/permission-warnings)),
  and `src/manifest.build.test.ts` checks the keyword and the exact install
  sets, which this key leaves unchanged.

## Routes and navigation

One navigation model for every surface:

- Targets and paths (`src/routes/targets.ts`): home `/` (the surface's
  start view; the sidebar's capture form), `/objects/:id`,
  `/entities/:slug`, `/browse?q=`, `/lists/:id`, `/page` (this page),
  `/recent` (recent captures). An id or
  slug is one encoded segment: `../settings` stays an object id. An id, slug
  or browse query is a string of at most 512 chars; anything else is refused
  with `InvalidRoute` (`kind: 'invalid-route'`), never coerced.
- History (`src/routes/history.ts`): the sidebar runs the routes in memory;
  a full-tab page runs the same ones in the location hash
  (`createHashHistory(window)`). No router dependency: Exo and the installed
  packages have none, and the grammar is six routes.
- Route components (`src/routes/views/`, mounted by
  `<RouteRoot history home>`): built on `src/ui` composites, read data only
  through `src/data` hooks (lint refuses services, the API client, worker
  modules and `fetch` under `src/routes`), take their width from the
  container. `RouteRoot` brings `src/ui/styles.css`. An object's source is
  server data: it shows as a link only for an http(s) URL, as text otherwise.
- Dashboard readiness: `tests/dashboard-ready.test.tsx` mounts
  the route components the way a full-tab page will: a full-width container,
  hash history, one `DataProvider` over the RPC source with the worker's
  knowledge and page contracts faked. It asserts they render, navigate through
  the hash, go back, open a deep link, hide a contract method the server lacks
  and carry no fixed width.
- `navigate(target, at?)`: the worker's one way to open a view (menus,
  commands, the omnibox, later "open" links; pages call it over
  `navigateService`, extension pages only). It opens the sidebar today: the
  panel opens first, synchronously inside the gesture, through the Exo panel
  primitive (Chrome side panel, Firefox sidebar, or a popup window per "Open
  ctxt in", see Where ctxt opens), then the route is left in
  `storage.session` (memory only, not readable by content scripts) for that
  window's sidebar, which takes and clears it. A route opens only in the
  sidebar whose window id equals its own (both unknown included); a route
  with no window that reaches a sidebar knowing its window is cleared
  unopened. A later surface (the dashboard) calls
  `navigator.register(surface, matcher)` in the worker to claim targets. A
  call over RPC carries no gesture: with `at.windowId` it moves that
  window's open sidebar but cannot open a closed one. `at.tabId` and
  `at.windowId` must be positive integers, else `InvalidRoute`.
- Gestures: a menu click or command from a context with no tab or window
  carries id -1 (`tabs.TAB_ID_NONE`, `windows.WINDOW_ID_NONE`); the worker
  treats it as absent before calling `navigate()`, which refuses -1, and a
  clip then takes the focused window's active tab (`gestureTab` in
  `src/gestures.ts`).

## Develop

```sh
pnpm dev                 # exo dev (development mode)
pnpm test                # unit tests, plus builds that check manifests, zips and content scripts
pnpm typecheck
pnpm check               # exo check --strict (development; Chrome only, see Browsers)
pnpm lint                # import boundary of src/ui and src/data
pnpm build               # development -> .exo/dist-{chrome,firefox}-mv3-development/
pnpm zip                 # both zips in .exo/
pnpm e2e                 # Playwright e2e in Chromium, see E2E
```

## E2E

`pnpm e2e` (`exo test:e2e`) builds the extension, then runs `e2e/*.spec.ts`
in Playwright's Chromium, headless. `e2e/*.shots.ts` is not part of it (see
Screenshots). From the repo root:

```sh
make install-browser-ext-chromium   # once: Playwright's Chromium, with OS packages
make e2e-browser-ext                # builds bin/dpkms, runs pnpm e2e against it
```

The make target runs `exo test:e2e --mode production`; extra Playwright
arguments go in `BROWSER_EXT_E2E_ARGS` (`make e2e-browser-ext
BROWSER_EXT_E2E_ARGS='--grep badge'`). Running `pnpm e2e` here directly
needs `EXO_PUBLIC_CTXT_SERVER_URL` (a production build needs a default
server; the make target passes a reserved `.test` name nothing answers)
and, optionally, `DPKMS_BIN`: without it the harness runs
`go build -tags fts5 ./cmd/dpkms` once per worker. Playwright arguments
follow the command as they are (`pnpm e2e --grep badge`); a flag exo owns
(`--mode`, `--debug`, `--json`, `--quiet`) goes to Playwright only after
`--`.

`e2e/dpkms.ts` is the server harness: a real `dpkms serve` with a throwaway
config, sqlite store and `HOME`, and profile `work` as the default (the
screenshots declare their own profiles). Nothing of
yours reaches it: its environment is an allowlist (`PATH`, `TMPDIR`, locale,
`TZ`, user name), so no `*_API_KEY`, `CTXT_*` or `DPKMS_*` variable gets
through, and every provider role is pinned to the stub, so nothing calls a
hosted model. Access is protected, with two API keys declared by their
hashes: the extension's (roles reader and writer) and an admin key the tests
use only to set the server up (a pipeline to pick, say). The keys and the
event bus token are random per run and only the hashes are written to disk.

`server.bind: loopback` keeps dpkms's HTTP and gRPC listeners on
`127.0.0.1` (the cookie bridge is on loopback anyway), so nothing on your
network reaches it; protected access still checks the key on every call.
The counting proxy and the test site bind `127.0.0.1` too.

The harness waits for `/health` and stops the whole process group at
teardown. A detached watchdog (`e2e/watchdog.ts`) ends the group if its
worker dies without stopping it (SIGKILL included) or after 30 minutes, so
no dpkms outlives a run. In front of dpkms, a reverse proxy counts every
request dpkms answers, per method and path, with its status; while dpkms is
stopped the proxy drops the connection and counts nothing. Specs give the
extension the proxy's URL and assert on the counts. A spec can also have
the proxy answer a request itself (a status and a JSON body) or drop it,
neither reaching dpkms nor counted, and rewrite JSON answers per path.
Intercepted requests are still kept as attempts (`attempts(method, path)`,
each flagged answered or dropped), so a spec can assert nothing was tried.
`e2e/fixtures.ts` adds the `server` and `site` (a local page to capture)
fixtures and the options, side panel and badge helpers.

| Spec | Checks | State |
| --- | --- | --- |
| `surface` | side panel and the settings root render; no popup; Open ctxt in offers Side panel (chosen) and Window, no Brave hint; with default settings the worker leaves the toolbar click to the browser's side panel; a stored choice that fails the check reads as side panel; the sidebar's "Open settings" shows settings in the panel in place of the capture form, no tab, focus on their title, Back from a page to its row and from the root to the form | runs |
| `settings` | the root, light and dark: four rows with summaries, cards in the scheme's tokens; Tab and Enter open a page, Back returns focus to its row; a page's header: Back as wide as its content, the title centred before the 64 px end; save bar clean, dirty, Cancel; Open ctxt in tiles, arrows, saved; Privacy: switches, domain chips, presets, review on, kept after a reload; Defaults against dpkms: profile and pipeline lists, the picker open (its trigger 40 px closed, 41 px open), saved; Strict: an email in a note reaches dpkms as `<EMAIL>` | runs |
| `options` | Test connection on the Servers page, in the side panel with a server URL that is not valid and on the options page with a token dpkms rejects (401): the result beside the button, the field marked invalid with its message, and focused; settings in the panel draw no app header (Back bar 0-51, cards from 67, a one-line Defaults card 66 tall); on Defaults the open Pipeline list pushes the stance defaults down, 18 px under it | runs |
| `harness` | dpkms through the proxy, no extension: `/health`, API key accepted, wrong key 401, stop and restart, counts; per-run secrets, no `*_API_KEY` and stub providers; HTTP and gRPC on `127.0.0.1`, no answer on a non-loopback address of the machine (skipped if it has none); watchdog on a SIGKILLed worker and at max lifetime | runs |
| `grants` | a granted launch keeps the id the manifest `key` pins (`mibindpgfialdklihhfhnmhgagckgeeg`), the worker's origin is that id, `tabs` and the server origin are granted and no other origin, and the worker reads the server across origins | runs |
| `element-tab` | the Element tab per drawn state (a picture of each in the output directory): empty (Pick an element, Capture 0 elements off); picking (the panel's card with Done picking focused, Finish picking first off; in the page the bar, 500 px, centred near the bottom, "n staged" counting, numbered outlines; a click on a staged element removes it; Done picking takes the bar off); the bar's Clear empties the list and picking goes on, Done (Esc) and Esc end it, the list kept, no alert; one staged (row with Remove, its face 10 px inside the row edge, no Clear all; Capture element sends one POST with hint and note, once); three staged (numbered rows, Clear all, "Hints · applied to all 3"; Capture 3 elements sends one POST, elements in order, each selector of tag names and positions only, no id, class or attribute value of the page, each naming its element alone); Remove keeps focus in the list, Clear all puts it on Pick an element; nothing sent before Capture; on a page of custom (`my-widget`), unknown (`jane123`) and SVG elements, the custom and unknown ones go as `*:nth-child(n)` steps and their names never in a selector, an SVG tag by its name | runs |
| `capture` | Capture page: captured, one object for the URL, profile `work`; the registered content script covers the site, the server origin excluded; ctxt in a popup window follows the last focused normal window and takes a route handed for it; Capture page with a mention, in a tab and in a popup window: the panel keeps "Captured.", the Recent tab and the mention in Captured before's Details, no alert | runs |
| `badge` | badge `1` within 1.5 s of revisiting a captured page, green with "Captured 1 time"; lookups off: grey dash; a page captured here counted once its job settles, no reload; captured while dpkms is down: amber "1 capture queued" over the count; wrong token: red `!` | runs |
| `menus` | the five context menu items exist and the quick note is gone (titles are pinned in unit tests: no browser API reads them); the keyboard commands say "Capture the current page" / "Capture the selected text" | runs |
| `sidepanel` | The Page tab shows a page put in over the API as captured before, Capture page (not Update: no source key), and the object (named by its source URL) in Details; no Related section under the form | runs |
| `captured-before` | A page captured from the panel shows as captured before when the panel opens again, with Update; Details lists the capture and its mention, its white panel measured (padding 10, 8 between parts); Update keeps one object; lookups off: the banner, Why? naming the capture Recent holds, Open in settings; Selection tab: nothing selected (button off), a quote, a long selection trimmed with its length, the whole text sent; pictures of each state, light and dark where drawn | runs |
| `offline` | a clip made while dpkms is down is delivered once it is back | runs |
| `auth` | wrong token: unauthorized state, one POST answered 401, no retry | runs |
| `recent` | Recent captures: Sent with Open in ctxt, Failed (the proxy refuses the send with a 422) with Retry and Discard, Queued (the proxy drops the send) with Retry and Discard, Retry sending it once the server answers again, a server job dated ten months back under Earlier, one status width on every row, a row action's tooltip on keyboard focus, Discard drops a row; no captures: "No captures yet" and no search field; a search with no match offers the server search, then Clear search by keyboard returns focus to the field; after a server change, two captures held for the first server in their own group with the note, Discard and Send, the new server's capture under "Active server", and nothing sent to either server (no attempt on the first server after the change, dropped ones included). With `SHOTS_DIR` set it writes each state as PNGs, light and dark | runs |
| `stance` | side panel picker: picked by click, key and arrow, painted from the stance tokens, sent with the capture; settings Defaults: two pickers on one copy of the control stylesheet, faces by default; picker bar (closed shadow root): picked by click, key and arrow; options Stance style saved: the open side panel's picker redraws in it; the bar opened again after Done draws the style saved meanwhile, as does the card; the card's Done (added state) is closed with Esc before the bar is used | runs |
| `shell` | the panel at 380 px, light and dark: mark, server pill and gear; Capture / Recent nav (selected tab semibold, its underline on the bar's line; arrow keys walk it, focus staying on the tab); on Capture the footer at the panel's bottom with "Saving to {server} › {profile}" (40 px) and the form's submit, which submits it; Recent and settings without footer; Tab from the nav reaches a control in the view (main landmark, its tab panel no tab stop), the scroll padding is the footer's drawn height and the view's last control scrolls clear of the footer; the profile list opens from the footer, Esc back to it; the pill per state: online, connecting… (a server that never answers), token rejected, unreachable, and no connection alert while settings show; a named server in the pill and in "Saving to", its host again once the name is cleared, also in the settings root's Servers row; the token-rejected alert's "Open settings" painted in the red (edge and text) over the alert's fill; long server and profile names cut with an ellipsis, the whole name on hover, nothing wider than the panel | runs |
| `strict-redaction` | Strict: emails, both phone forms and IPv4, full and compressed IPv6 in page text reach dpkms as `<EMAIL>`, `<PHONE>`, `<IP>`, Default's secrets too; Default: secrets replaced, personal data as written; Off: everything as written; a postal address under Strict is a known gap: no rule exists for it, so that test is red by design, never skipped | runs; the postal-address test fails |
| `in-page-card` | the card on a selection, light and dark: profile in the title, "Captured before, just now." for a page seeded in dpkms, owner's note label, Close, "Stance · keys 1 to 5", the URL line, picked face ringed, no face faded; keyboard focus on Capture: the keys line, a 2px solid ring, Tab wraps to Close, Esc closes; Capture: "Added to your capture", Done focused, nothing on the server, Enter closes, capture mode on; lookups off: no captured-before line; a script-made release opens no card, and the card sits in a closed root the page cannot read (empty host) or reach into with keys and clicks dispatched at the host (the trust check on events inside the card is unit-tested) | runs |

`pnpm typecheck` also checks `e2e/` (`e2e/tsconfig.json`).

**Grants.** Settings are saved only through the options page, as a user
does: Save asks for the server's host grant, and turning lookups on asks
for `tabs`, with `chrome.permissions.request`. Headless Chromium has no
prompt to answer, so a fresh request never settles. The scenarios set
`exoGrants` (`@exo/e2e`) with `test.use({ exoGrants: grants(...) })` from
`e2e/fixtures.ts`: the server's host grant, narrowed to the proxy's origin
(`http://127.0.0.1:<port>/*`, not the declared `<all_urls>`), plus the
optional permissions the scenario names (`tabs` for `auth` and
`sidepanel`). `badge`, `capture` and `offline` use `captureGrants('tabs', 'scripting')`,
which adds the test site's origin (`http://127.0.0.1:<site port>/*`): the
grants the first clip of a site asks for. Exo grants
them in a first launch over a staged copy of the build and relaunches the
real build on that profile, so the page's own requests resolve `true` with
no prompt. A grant the manifest does not declare optional fails the launch
before anything runs. A granted test launches the browser twice, so these
specs have a 90 s timeout.

The id stays `mibindpgfialdklihhfhnmhgagckgeeg` in the staged copy because
the Chrome manifest pins `key`. dpkms answers CORS for any extension origin
when it is reached on loopback (`internal/server/http/middleware_cors.go`),
so on the harness the host grant is not what lets the request through; for
a remote server it is.

The harness opens the side panel as a tab by URL: no toolbar click, so no
`activeTab`. The panel reads the shown tab's URL with `tabs` only, so `auth`
saves with lookups on (saving lookups off gives `tabs` back), and its note
can name its source. With stub providers an object has no summary, so the
panel names it by its source URL, and has no mentions, so the page's Related
section says "Nothing related yet." after reading the object.

## Licence and notices

The extension is AGPL-3.0 (`LICENSE`). `pnpm build*`, `pnpm zip*` and
`pnpm dev` first run `scripts/third-party-notices.mjs` (`pnpm notices`), which
writes `public/LICENSE` and `public/THIRD_PARTY_NOTICES.txt` (gitignored):
every package in the declared runtime dependency tree plus the substrate
runtime `@exo/cli` bundles (the `@exo/*` packages included) with its version,
licence and licence text, followed by any `NOTICE` or
`THIRD_PARTY_NOTICES` file the package ships (`@exo/rating` ships one for
the icon paths it vendors from Lucide and Feather). The list is not measured from the bundle, so it can
name a package the bundle leaves out (see the limit below). exo copies `public/` into each target, so both files
sit at the root of every browser zip. A bundled package with no licence text
fails the build, except MIT: the MIT text with the `package.json` author as
copyright holder, its entry marked "licence text reconstructed from
package.json (no LICENSE file shipped)" on lines that name the package
(`grep 'licence text reconstructed'` lists them). `src/zip.build.test.ts`
unzips each artifact and checks both files; in CI,
`make check-browser-ext-zips` fails a browser zip missing either. Each zip
has exactly one `LICENSE` and one notices file, `THIRD_PARTY_NOTICES.txt`.

exo can write notices of its own (`THIRD_PARTY_NOTICES` in each zip,
`modules.json` in each dist); `exo.config.ts` sets `notices: false`, so it
writes neither and adds no `LICENSE` copy. exo's list covers only the
third-party packages that reached the bundle: it leaves out the linked
`@exo/*` packages, which it counts as workspace packages (resolved outside
the project and outside `node_modules`: `@exo/cli`
`src/toolchain/notices/packages.ts:68-75`, dropped from the notices at
`src/toolchain/notices/render.ts:45`, Exo `e0f8bdd`), and every declared
dependency the bundle does not reach yet, and gives no licence text for
`wxt` and `@wxt-dev/browser`, which ship none. `src/zip.build.test.ts`
builds a copy with exo's notices back on and checks that
`THIRD_PARTY_NOTICES.txt` names every package exo measured, with its licence
text. The Firefox sources archive holds what exo archives for a reviewer to
rebuild from (`package.json`, `src/` without tests, `public/`,
`exo.config.ts`, `pnpm-workspace.yaml`, `tsconfig.json`, `README.md`) and
the project `LICENSE`, which exo archives whatever the notices
setting; with `notices: false` it adds no notices file there
(`notices.includeSources` is part of the same setting), and nothing else
from `.exo/` (the `make` reports `zip.json` and `check.json` stay out). It
is not published in v1.

`THIRD_PARTY_NOTICES.txt` is read from the declared tree, not measured from
the bundle; exo's list is its measured floor. The substrate
packages are a hand-kept mirror of `SUBSTRATE_RUNTIME_SPECIFIERS` in
`@exo/cli` `src/toolchain/aliases.ts` (cited with the Exo commit in the
script). On every Exo or wxt bump, diff that constant and the `wxt/browser`
and `wxt/utils/*` imports against `EXO_SUBSTRATE_RUNTIME_DEPS` in
`scripts/third-party-notices.mjs`, and update the citation.

Tailwind is a dev dependency, but `src/ui/styles.css` inlines its CSS into
every page that loads it, so the script also lists the packages in
`INLINED_STYLESHEETS` when `package.json` declares them in
`devDependencies` (Tailwind, and the two bundled faces, Inter and JetBrains
Mono, both SIL Open Font Licence 1.1). A new CSS package imported by a page stylesheet goes there;
`src/third-party-notices.test.ts` fails for any `@import` or `@plugin` package
in `src/ui/styles.css` missing from that list. The stylesheet's class scan
skips `*.test.*` files (`@source not`), so test strings never reach shipped CSS.

## Sideload

`pnpm build:dev` (or `build:staging` / `build:prod`), or `pnpm zip:<mode>`.
Both browsers are built.

Chrome: `chrome://extensions`, enable Developer mode, then either Load
unpacked and select `.exo/dist-chrome-mv3-<mode>/` (`dist-chrome-mv3` for
production), or drag the chrome zip from `.exo/` onto the page.

Firefox: `about:debugging` → This Firefox → Load Temporary Add-on, then pick
`manifest.json` in `.exo/dist-firefox-mv3-<mode>/` (`dist-firefox-mv3` for
production) or the firefox zip. A temporary add-on is removed when Firefox
quits. Open the panel from View → Sidebar → ctxt. The build is unsigned;
no signing or add-on store listing happens in v1.

## Release

Published zips are production builds (ADR-092 rule 24). CI does not make
them; the owner runs this step by hand, with no automated building or
publishing of release zips in v1.
`NODE_ENV` in the shell does not change the zips: exo builds them with
`NODE_ENV=production` in every mode. `src/zip.build.test.ts` pins it: it
runs `zip:prod` with `NODE_ENV=development` set and fails on any
`jsxDEV` or `jsx-dev-runtime` in a zipped script.

```sh
cd extensions/browser
unset NODE_ENV
export EXO_PUBLIC_CTXT_SERVER_URL=https://ctxt.example.test   # the release server
pnpm test
pnpm typecheck
pnpm check:prod                                      # exo check --strict, both browsers
pnpm exec exo check firefox --strict --mode production
pnpm run zip:prod
```

The zips land in `.exo/`: `ctxt-browser-<version>-chrome.zip` and
`ctxt-browser-<version>-firefox.zip` (plus `ctxt-browser-<version>-sources.zip`,
the Firefox sources archive, which is not published in v1). Then check that
neither zip bundles React's development JSX runtime; each line must end in `0`
(`grep -c` exits 1 on a zero count, so the count is captured first):

```sh
for z in .exo/ctxt-browser-*-chrome.zip .exo/ctxt-browser-*-firefox.zip; do
  n=$(unzip -p "$z" '*.js' | grep -cE 'jsxDEV|jsx-dev-runtime')
  echo "$z $n"
done
```

Unpack both zips for the remaining checks:

```sh
rm -rf .exo/release-check
for t in chrome firefox; do
  mkdir -p .exo/release-check/$t
  unzip -q .exo/ctxt-browser-*-$t.zip -d .exo/release-check/$t
done
```

Each zip carries `LICENSE` and `THIRD_PARTY_NOTICES.txt` at its root; every
line must start with `ok`:

```sh
for t in chrome firefox; do
  for f in LICENSE THIRD_PARTY_NOTICES.txt; do
    test -s ".exo/release-check/$t/$f" && echo "ok $t/$f" || echo "MISSING $t/$f"
  done
done
```

Neither zip is a development build: the dev default server
(`127.0.0.1`) appears in no file, and no manifest is named `ctxt (dev)`.
Both counts must be `0`. `localhost` and `(dev)` elsewhere in the bundle are
expected: the server URL check and the options page mention localhost, and
the mode table names every mode.

```sh
grep -rlF '127.0.0.1' .exo/release-check | wc -l
grep -lF '(dev)' .exo/release-check/*/manifest.json | wc -l
```

Scan the unpacked zips for secrets. The Chrome manifest `key` is the public
key that fixes the extension id (ADR-092) and gitleaks reports it as
`generic-api-key`; any other finding must be `0`:

```sh
gitleaks dir .exo/release-check --no-banner --log-level error --exit-code 0 \
  --report-format json --report-path .exo/gitleaks.json
jq --slurpfile m .exo/release-check/chrome/manifest.json \
  '[.[] | select(.Secret != $m[0].key)] | length' .exo/gitleaks.json
```

Record both checksums in the release notes, so mirrored and sideloaded
copies can be checked against them:

```sh
shasum -a 256 .exo/ctxt-browser-*-chrome.zip .exo/ctxt-browser-*-firefox.zip
```

## Configure

Open the extension options:

- Instance name: label only.
- Server URL: the mode default (see Modes). https, or plain http on
  localhost. Save asks the browser for access to that origin.
- API token: sent as `Authorization: Bearer <token>`, only to the server
  origin it was saved for. Saved on this computer in the browser profile,
  unencrypted, and kept across browser restarts. The field is never filled
  in: leave it blank to keep the saved token, or use Forget token. Forget
  token is not secure erasure: if the profile may have been copied, revoke
  the key on the server (`ctxt auth key revoke`) and save a new one. Saving a
  server URL with a different origin removes the saved token; enter the token
  for the new server.
- Default profile: optional; sent as `profile`.

## Hints

The syntax below is the field's tooltip and its accessible description;
no help line is shown under the field.

Separate with commas or spaces. `#x` is hint `x`; `@a.b` is a mention
(`^@[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`); anything else is a plain hint.
A malformed `@token` (e.g. `@Foo`) is sent as a plain hint with a warning.
Text with an inner `@` (`jo@acme.com`) is a plain hint, no warning.
To send a literal `@` hint, escape it: `\@foo` is the hint `@foo`, never a
mention, no warning (autocomplete does not trigger after `\@`). The server
stores hints verbatim and takes mentions only from the `mentions` field, so no
encoding is needed.
Type `@` or `#` for suggestions (arrow keys, Enter or Tab to pick, Esc to
dismiss); the note field completes the same way, writing the pick into the
note text only: it is not sent as a hint or mention. See Suggestions for
what is asked and when.

## Content script

The content script answers six requests from the worker:
`content.extract` with a kind, `content.openCard` (see the in-page card),
`content.preview` (see the ingest preview), `content.unmark` (see
Pending captures), `content.items` (counts only: see List items) and
`content.pick.stop` (ends the Element tab's picking: see the side panel). It accepts them from the extension's own contexts only
(the worker, or an extension page outside a tab such as the side panel:
the transport cannot tell those apart) and refuses them from a content
script, an extension page in a tab or a page's own script. It never calls
the server and never sees the token.

It is not declared in the manifest. The worker registers it at runtime
(`src/permissions/register.ts`, on Exo's registrar) for the http and https
sites the user granted, and never on the configured server's origin:

- The registration matches `*://*/*`, cut by the browser to the granted
  hosts. Its `excludeMatches` is the server's host pattern, read from the
  settings on every round: with its port on Chrome, without one on Firefox
  (like the server grant, so every port on the server's host is left out
  there). With no server, or one the settings cannot read, the exclusion
  covers every page and the registration is removed.
- It starts once `scripting` is granted (the grant event starts it), runs
  again when a host grant is added or removed, and when the server is
  saved. On a new registration the script is also injected into the open
  tabs it now covers, never into a tab on the server.
- Chrome (and Firefox MV3) register through `scripting`; Exo's Firefox
  MV2 backend (`contentScripts`) takes the same exclusion. Both are
  tested.

**First clip on a site.** The side panel asks, in one prompt, for host
access to the tab's site and `scripting` (ADR-092 rule 12): first thing in the
Clip click handler, before anything is awaited and before the clip
reaches the worker (Firefox drops the user action once a handler has
waited on anything). A site already granted resolves at once, with no
prompt; a note asks for nothing. The worker never prompts: it reads the
tab's facts from the browser and refuses a private window at once; a
URL the browser already reports is checked (not http(s), the server's
origin, the domain lists) before the grant is checked. Without host
access to the site and `scripting` (the prompt refused, not shown, or a
clip from a shortcut or menu item on a site not yet granted) it keeps a
rejected capture with the site only, with the fixed reason "Access to
this site was not granted, so nothing was captured. Allow access and
clip again." Once access is held the tab is read again, and the same
checks run before the page is read, with the tab still on the origin it
was on. A tab whose URL the browser withholds (no `activeTab`, no host
access, no `tabs`) is refused: there is no site to check. The in-page
card never prompts: it runs only where the content script is already
registered.

- `page`: markdown of the page's content region. The region is the first
  of `article`, `main`, `[role=main]`, `.post-content` that has text; else
  Mozilla Readability on a copy of the document; else the densest text
  block; else `body`.
- `selection`: the selected text, the nearest heading before it, and a
  quote anchor (`exact`, `prefix`, `suffix`, 32 characters of context each
  side, whitespace collapsed) for repainting the highlight later.
- `element` with a `selector` (already picked: capture mode's Pick
  element, or the Element tab's staged list on send): the one element the
  selector names, as markdown, with no picker; a selector that names none,
  several, or is not one is refused (`ElementNotFound`), and one that is
  not text or past 4 KiB is refused.
- `element`: an outline follows the pointer; click picks, Esc cancels.
  Returns a CSS selector that matches only the picked element, a short
  label for showing it (`tag.firstclass`, at most 40 characters), and the
  element as markdown. Only real user input counts: events a page script
  dispatches (`isTrusted` false) cannot pick, move the outline or cancel.
- `element` with `staged` (the Element tab picking): the same pick, with
  the selectors already staged drawn outlined and numbered and the picker
  bar shown (see the Element tab under the side panel). At most 50
  selectors of at most 4 KiB each, never with `selector`. The answer also
  names the place in that list of the element clicked, when it is one the
  staged selectors name now (a number, nothing of the page), so a click
  removes the element drawn with that number even when the page moved
  things round since it was staged. Done or Clear on the bar while it
  stays up between rounds ends the next round at once.
- A selector is made of positions only: a `>` path of standard HTML tag
  names (`p`, `table:nth-of-type(2)`) and `*:nth-child(n)` for a custom or
  unknown element, climbed toward the root until it names one element. No
  id, class, attribute or custom element name goes in, so no page value
  can reach the server through a selector, and selectors are not run
  through the redactor. The label is shown in the panel only and never
  sent.

Page and element markdown is capped at 512 KiB, ending with
`[truncated by ctxt-browser]` when cut. Tables come out as pipe tables.

### In-page capture card

When a selection is released (mouse up, or Shift up after a keyboard
selection), the content script opens a card under it
(`src/content/card/`). Only a release the browser marks as the user's
counts: a page script can select text and dispatch a release
(`isTrusted` false), and that opens no card. The keyboard command and the
"Clip selection to ctxt" menu item open it too (see below). The card goes
below the selection, or above when it does not fit below, and never
covers it.

The card sits in a closed shadow root with its own stylesheet inlined
(`src/content/card/card.css`). Page styles do not reach it, and page
scripts cannot query its DOM. That does not hide what the user types:
page listeners in the capture phase on `window` or `document` run before
the card and see the key and input events from the card, the note's
keystrokes included. Stopping events at the card's host only keeps them
from the page's bubbling handlers.

A card opened by a selection release takes no focus, and Enter captures
only once the user has reached into the card (pressed inside it, or moved
focus into it, by click or Tab). So a page cannot open a card while the
user types in the page and catch the user's next Enter. A card opened by
the keyboard command or the menu item takes focus on the picked stance,
and Enter captures at once: the gesture was the user's. When the user
closes it (Close, Cancel, Done, Esc) while focus is still in it, focus goes
back to where it was, without scrolling the page; a card replaced by a new
one, or closed by capture mode's next selection, moves no focus. The dialog keeps the short name "Capture
selection"; its visible title (with the profile) and the captured-before
line describe it, and Capture is described by the URL line, which stays
for assistive tech, as its own text, while the footer shows the keys line. While staging,
Capture is `aria-disabled` and keeps focus.

A card opened by a selection release appears under the pointer, so for
its first 500 ms Capture does nothing, by click or by Enter
(`CARD_ARM_MS` in `src/content/card/mount.ts`): the second click of a
double-click, or a click a page lures right after a selection, cannot
land on it. A card opened by the command or the menu item is armed at
once.

What a page can still learn and do (accepted, see ADR-092 rule 15): the
card's host element is added to the document, so a page that watches its
DOM learns that the extension is installed and that the worker admitted
the page (not private, not the server, allowed by the domain lists): the
host appears only after the worker answers. The host sits at the largest
z-index, but a page can stack its own element above it, or over it with
`pointer-events: none`, and steer a click onto Capture after the arming
time. Such a click stages a pending capture only: nothing is sent until
"Capture N" in the side panel, where the user sees it.

**A stance is an opinion.** The stance picked on the card, or in the side
panel, is sent to the configured server with the capture and kept there as
the server owner's data (ADR-092 rule 17). On some pages it can reveal a
political, religious or other opinion, which privacy laws such as Quebec's
Law 25 and the GDPR may treat as sensitive personal information. A capture
needs no stance ("none" is a choice). Whoever runs a ctxt server for other
people should list the stance field, and the page-to-server path it takes,
in their privacy assessment.

- Header: "Capture selection into {profile}" with the profile's initial
  on a tile, and Close. The profile is the one a staged selection goes
  into, as a clip does (the session pick on the server in effect, else
  the options default); with none (the server's default) the title reads
  "Capture selection" and no tile shows.
- Captured before: "Captured before, {9 months ago}." (one unit) when the
  page was captured before, from the earliest `created_at` among the
  objects the page lookup finds (it asks for 5); the lookup cache keeps
  that date with the answer, so no object is read for it. Only while
  lookups are on: the worker asks through the lookup gate and cache, about
  the tab's URL as the browser reports it, and passes on a date only; with
  lookups off, nothing found in time, or a date before 2000-01-01 or more
  than 5 minutes ahead of this computer's clock, no line shows.
- Stance: the full picker, "Stance · keys 1 to 5", drawn in the stance
  style from options (faces by default), opening on the highlight default
  from options (`defaultHighlightStance`), which the user can change
  before capturing. Keys 1-5 pick while the picker has focus. The picked
  face is ringed in its colour; none fades. The selection is previewed in
  one colour, `--card-preview`, whatever the stance, one band over each
  whole line. The band lies over the page text (the card's layer cannot
  blend into the page), so it is the least opaque colour that lands on
  the drawn #a9bce6 over white: 34% of rgb(0 56 181); page text #222
  under it keeps 7.4:1 on the band. While the preview shows, the page's own selection paints
  nothing.
- Note: a plain text field (`#`/`@` autocomplete comes later). For the
  server owner it is labelled "Note (optional, private)". Anyone else
  sees "Note (optional)" and under it "the server owner can read your
  notes; people they share with cannot. you won't see it again", including
  while it is unknown whether the caller is the owner or the check failed
  (`src/ui/note-notice.ts`).
- Footer: "Page URL is sent with the text"; once Tab moves through the
  card, "Esc closes · Tab moves between controls" instead, until the next
  press in the card. Then Cancel and Capture.
- Capture stages the selection; the card stays and says so: "Added to your
  capture", "Selection added. Nothing is sent until you capture from the
  side panel.", and Done, which takes focus. Done, Close or Esc closes it;
  capture mode starts, and its next selection closes the card. While
  capture mode is on, a selection closes only a card that says it was
  added: a card still being filled in (opened by the command or the menu
  item) stays, its note kept. Cancel,
  Close or Esc on the form closes it and removes the preview. Enter
  captures (see above), Shift+Enter is a new line in the note. Tab stays
  inside the card, from Close to the last button and round. Keys and
  clicks inside the card do not reach the page's bubbling handlers, and
  only events the browser marks as the user's act in it: a keydown, click
  or pointerdown a script makes is stopped before any control sees it.
  Focus and text input are not filtered (a script's `focus()` is trusted
  anyway); neither stages nor closes anything.
- The card sends the selected text, the page title (cut to 1024
  characters), the stance, the note, and the quote anchor when its quote
  fits the worker's limit (16 KiB); a longer quote is staged without an
  anchor. It sends no hints.
- A selection inside a text field or an editable region opens no card.
- A refusal from the worker when capturing shows in the card, which keeps
  the form.

The content script reads no extension storage. Each time the card opens
it asks the worker for its defaults (`defaults`, below), so a change in
options applies to the next card. A page the worker refuses gets the
refusal instead of the defaults, and no card opens on it.

The keyboard command for a selection and the "Clip selection to ctxt"
menu item open the panel inside the gesture, as every gesture does, then
ask the tab's top frame to open the card (`content.openCard` in
`src/content/protocol.ts`). The request carries no page data, only a
fresh gesture id: the content script reads its own selection. Only the
worker may send it. The card claims the gesture when it asks for its
defaults, and opens only if the worker still waits for it
(`src/worker/card-gestures.ts`). When no card has claimed it within 2 s
(nothing selected, no content script in the tab, a refused page, no
answer), the worker gives the gesture up and captures the selection
directly, as before; a card that asks after that is refused
(`CardTooLate`) and does not open. A card that claimed in time stops the
direct capture even if its answer arrives later. So a gesture stages its
selection once, by the card or by the worker, never both. Page, element
and note gestures do not involve the card.

The card's stylesheet builds on the same tokens and theme as the
extension pages (`src/ui/tokens.css`, `src/ui/theme.css`), but scans for
classes only in the card, the capture-mode toolbar, the repaint layer and
the `src/ui` files they render, not in every page. The toolbar's and the
hover card's shadow roots inline the same sheet. A `src/ui` file one of
them starts to use is listed in `card.css`;
`card-css.test.ts` fails until it is.

### Capture mode

From the first capture on a page (the card's Capture), the content script
stays in capture mode until Done or Esc (`src/content/mode/`). A toolbar
floats at the bottom centre of the viewport, in a closed shadow root like
the card: Highlight (on by default), Pick element, Pick items, Note, Whole
page, the active stance (the toolbar picker, starting from the stance the
first capture used, drawn in the stance style the card opened with), and
Done. Opened again after Done (through the card), the bar takes the style
the card got then, so a style saved in options meanwhile applies.

- While Highlight is on, each selection release the browser marks as the
  user's stages a pending capture at once, with the toolbar's stance,
  through `stageSelection`; no card opens. With Highlight off a release
  does nothing. Nothing is sent: the captures wait for "Capture N" in the
  panel.
- Pick element arms the element picker (an outline follows the pointer,
  the toolbar itself is left alone). Each click on an element stages it
  with the toolbar's stance through `stageElement`, sending only its
  selector, and the picker stays armed for the next one. Esc disarms it
  and keeps capture mode on; a second Esc leaves.
- Pick items arms the item picker (`src/content/items/`); Pick
  element and Pick items are one at a time. See List items below.
- Whole page stages the page through `stagePage`; nothing of the page is
  sent with it.
- Note opens a field, with the notice that the text is saved
  as the inbox item and shared as it is; "Add note" stages the typed text
  through `stageNote` and clears the field. An empty note stages nothing.
- Each staged passage or picked element is marked on the page with the CSS Custom Highlight
  API under one neutral name (`ctxt-pending`), in the system `Mark`
  colours, from a stylesheet the content script injects. Neither the name
  nor the style says anything of the stance or note; a page script can
  still enumerate the marked ranges.
- Done, or Esc (anywhere on the page or inside the toolbar), leaves capture
  mode: the toolbar goes, releases open the card again, and the pending
  captures and their marks stay.
- A refusal from the worker shows on the toolbar, which stays.
- Only the user's own input acts: an untrusted release, Esc or click on
  the toolbar does nothing.

Capture mode uses no worker service beyond `capture.page`.

### List items

Pick items ([US-0425](../../docs/stories/capture/US-0425-list-item-capture.md)) captures the items of a list or grid (search results,
cards, papers in a listing), each as its own object linked into one list
object on the server (`POST /capture/item`).

- The first click inside a list finds its items
  (`src/content/items/pattern.ts`): from the clicked element up to the
  nearest ancestor whose parent holds at least 3 siblings like it (the
  same tag, class sets at least half shared, subtree shapes at least half
  shared, three levels deep). Layout is never read, so a CSS grid is found
  as a list is; an item with an extra class or a missing field still
  counts, an ad between items does not. A click inside an item's own
  nested list (its tags) finds that nested list: the nearest repeat wins.
  No repeat around the click: "No list here. Click an item in a list or
  grid."
- The field map comes from that first item (`src/content/items/fields.ts`):
  title = the highest-level heading, else the longest link; link = the
  title's link, else the first link (http(s) only, resolved against the
  page); authors = an element whose class, `itemprop` or `rel` says
  author, byline, creator or contributor; date = a `time` (its `datetime`),
  else a date-like class; summary = a summary, abstract, snippet,
  description, excerpt, teaser or blurb class, else the longest
  paragraph. Each field is kept as a path from the item down and reused
  for every other item; an item without that element lacks the field.
- Every item of the list gets a dashed outline, solid and tinted once
  selected, drawn in capture mode's closed shadow root (viewport-fixed,
  never taking the pointer). A click on an item toggles it. While armed,
  page clicks are swallowed (a pick never follows a link); Esc disarms the
  picker and keeps capture mode on.
- After the first pick, a bar above the toolbar shows "N selected", "All M
  on this page", "All across pages" (shown, not available: it comes with
  the across-pages walk) and a toggle per mapped field. Turning a field
  off or on stages the selected items again with the fields kept.
- Each selected item is a pending capture of kind `item` in the page
  visit's sitting, staged through `stageItems` with the toolbar's stance;
  a toggle off drops it through `unstageItems`. "All M on this page"
  stages the rest as one batch. Nothing is counted or sent until "Capture
  N", where each item is one `POST /capture/item` counted against the
  daily limit, with the retry and failure rules of every capture (an item
  already stored answers 200 with its object, and is done).
- The item's text (cut to 16 KiB) is its `content`; the fields are cut to
  their limits (title, authors, date 1024 characters, summary 4 KiB) so
  one long item never costs the batch. The worker checks every field
  again, and refuses a draft past a limit whole.
- `source` is the item's link, normalized as page URLs are (no
  credentials, fragment or tracking keys); `fields.link` is the same
  normalized link. Without an http(s) link, or past 512 bytes normalized,
  the item has no `source` and the server keys it on the list and its
  content. A link past 512 bytes keeps only its host on this device
  (never sent), so the domain lists can check it again at "Capture N".
- The domain lists apply to each item's link as to the page: an item
  whose http(s) link is to a host the lists refuse (a deny match, `*.host`
  on the bare host too, or a host off a non-empty allow list) is not
  staged. Its id in the `stageItems` answer is null and it is counted in
  `refused.domain`; the bar says how many were not staged. "Capture N"
  checks the link again (its host, for a link past 512 bytes), so a list
  changed after staging rejects the item as capture off, unsent. A link that is not http(s) names no host and is
  never sent.
- `list.url` is the page's normalized URL, taken from the sender, never
  from the draft; `list.pages` is that one page. Before sending, the value
  of each of the query keys below in `list.url` and every `list.pages`
  entry is redacted as `list.query` is (`redactQueryValues` in
  `src/url/list-query.ts`); every other query pair goes as it is, and a URL
  with nothing to redact goes byte for byte. This device keeps the list as
  picked.
- `list.query`, the detected query, is the value of the first of these
  query keys in the list URL, trimmed, compared without case: `q`,
  `query`, `search`, `search_query`, `keywords`, `keyword`, `term`
  (`src/url/list-query.ts`). `s`, `k` and `text` are left out: they often
  hold a session id, a key or token, or a share body. An empty value moves
  on to the next key; a value past 512 characters, or none of the keys,
  sends no query. Nothing but the URL is read: not the page's search box,
  heading or title. The query is redacted like other text before it is
  sent (`list.query` in the outbound redaction), and so is the same value
  in `list.url` and `list.pages`: with redaction on, a secret-shaped or
  custom-listed search term goes out in none of the three. Redaction is
  secret-shape masking, so other search terms reach the server as typed,
  in all three.
- The server keys the list object on the sent `list.url` and `list.query`
  (and the profile): the same page under the same redaction settings
  sends the same values, so it stays one list. Changing the redaction
  settings can change what is sent, and so start a new list; two searches
  that differ only in redacted text are one list.
- Re-collecting a list stages every picked item again: there is no
  "already collected" check on this device, no lookup of the list's
  items and no stored list id or history for it. The server's source
  match keeps duplicates out: an item with a `source` is matched by that
  source and no second object is stored (the stored one is linked into
  the list). An item without a source (no http(s) link, or one past 512
  bytes) is matched by its list and a hash of its content, so changed
  text ("3 hours ago", a rotating excerpt) or another list URL makes a
  new object. Each re-collected item counts against the daily capture
  limit at "Capture N".
- Items can carry third parties' names (authors, bylines); redaction is
  not PII removal.
- The sidebar's pending list names each item by its title (else the
  start of its text) and, while items are pending, shows the Scope block:
  "N selected · All M on this page" and "All across pages" (not
  available). N is the pending items of the visit; M comes from the page's
  picker through the worker (`content.items`, counts only). "All M on this
  page" there asks the page's picker to stage the rest, as the bar does.
  × on an item there deselects it on the page.
- More than 50 items at once ask first (spend bound, ADR-092 rule 27): "All M on
  this page" with M over 50 and a field toggle that would stage more than
  50 again, on the bar; "Capture N" with more than 50 items and "All M on
  this page" with M over 50, in the sidebar. The question names the count
  and the server's embedder kind ("Select 51 items? Each is its own ingest
  run on the server (embedder: local)."); Cancel stages, drops and sends
  nothing. The kind is what the worker last learnt from the server's
  suggest and related answers; "not known" until one has said. A yes in
  the sidebar is passed on, so the page does not ask again.
- The worker holds the bound too: `stageItems` with more than 50 items, or
  "Capture N" with more than 50 of them items, without `confirmed` is
  refused whole (`NeedsConfirmation`) before anything is staged or
  counted. Single clicks stage one item each and never ask. The
  `stageItems` answer carries the embedder kind and the refused count with
  the capture ids; the content-script service keeps its seven methods.

### Highlight repaint

When a tab finishes loading and lookups are on (all the rules above: local
server, `tabs` permission, domain allowed, not credential-shaped, history
probe confirmed), the worker asks for the page's highlight captures
(`src/worker/revisit.ts`) and sends them to the tab's top frame with
`content.paint`. The request passes the one lookup gate the sidebar's page
sections use (`LookupWorker.target` and `send`): the settings are read
again after the probe and the URL goes only to the same server and
profile; a server found to record history gets nothing more, and a page
still cached for it is not painted either. With lookups off, a remote server, a denied domain, no
`tabs` permission, an incognito tab or no content script in the tab,
nothing is sent and nothing painted. Nothing from the page goes to the
server: the request carries the canonical URL only, and the tab answers
with object ids only.

- What the lookup matches: the worker asks with the canonical URL, and
  the server lists objects whose `source` or `source_key` is that URL, or
  whose `source_key` is a selection key for it (`<canonical>#sel:<hash>`).
  A selection taken on a tab URL with tracking keys or a fragment is found
  through its key.
- What is kept: the answer, per server and canonical URL, in the worker's
  memory for ten minutes (not IndexedDB: the rows carry the owner's notes
  and stances, which stay off disk; an evicted worker asks again on the
  next load). Server events for a new or updated object drop the pages
  that list it. Turning lookups off, changing a domain list, losing the
  `tabs` permission, changing the server or the token deletes it all, and
  the painted tabs are cleared (`content.unpaint`).
- What the tab gets (`src/content/repaint/request.ts`): per highlight the
  object id, the anchor, the stance (none for a viewer's row), the note
  (empty for a viewer's row; cut to 1000 characters), the capture time and
  the previous stance with the day it was set. At most 500 highlights and
  1 MiB per message, quote at most 16 KiB, context at most 32 characters
  each side. Highlights past either limit are not dropped silently: the
  worker keeps their ids per tab as "not shown (limit)", beside the
  anchors that did not resolve, and whether the server holds more than its
  first page (its answer's `next_cursor` was not null; `notShown(tab)` in
  `src/worker/revisit.ts`; the side panel reads the unresolved ids for the
  page the tab last painted with `missingOn(tab, url)`, and the over-limit
  count from its own read). The worker reads the first page only and never
  sends the cursor back. The content script checks the same limits and refuses the
  whole request otherwise, and refuses one meant for another page (the
  tab moved on).
- Anchors (`src/content/repaint/anchor.ts`): the page text is read as the
  capture read it (whitespace collapsed). A quote found once is painted
  there, even if the text moved or its surroundings changed; a quote
  found more than once is painted where its prefix and suffix match best,
  if one copy matches better than all others. A quote that is gone or
  edited, or copies that cannot be told apart, are not painted; the worker
  keeps their ids per tab for the side panel's "not on page anymore"
  list. Text in scripts, styles and form fields is never matched.
- Painting (`src/content/repaint/paint.ts`, `Highlights.tsx`): one
  translucent box per line of a highlight, in its stance colour (the
  `bg-stance-*` theme tokens at 40%, light and dark), drawn in a closed
  shadow root over the page; the boxes take no pointer. Nothing is added
  to the page's document that differs by stance: no stylesheet, class,
  attribute or Custom Highlight name, and the page's own DOM is not
  changed. The page can tell that a layer exists, and may infer from layout
  or timing that some passages are marked; it cannot read stance or note
  from the document. The content script itself holds them in plain text
  (ADR-092 rule 15). The
  boxes follow the text on scroll (in any scroller), resize and page
  changes, at most once per frame.
- Hover card (`src/content/repaint/HoverCard.tsx`): pointing at a painted
  passage shows the stance with the note beside it, "Captured <day>" and
  "Was <stance> on <day>" when the stance changed, in the same closed
  shadow root, taking no pointer or focus. Only pointer moves from the user count.
  It goes when the pointer leaves, on Escape, or on unpaint. It is read
  only: changing the stance from it is not built yet.

### Content script service

Content scripts reach exactly one worker service: `capture.page`
(`src/services/page-capture.ts`), served with Exo's
`allow: 'content-scripts'` (`src/worker/serve.ts`). It has eight methods:

- `defaults` answers what the card opens with: `{ stance, owner,
  stanceStyle, profile, capturedAt? }`, the highlight stance from options,
  whether the caller is the server owner, the stance style from options,
  the profile captures go into (empty for the server's default; a name
  past the settings' bounds or with a control character is left out) and,
  only when the page lookup finds the tab's page, the date it was first
  captured (asked within the same 1 s as the owner; text a `Date` reads,
  at most 40 characters, from 2000-01-01 to 5 minutes ahead of the
  worker's clock, else left out), and nothing else. The content
  script checks both again before showing them.
  `owner` comes from the worker's api service
  (`whoami` on the configured server), the source the sidebar's note hint
  uses: true only when the server says the stored token is the owner's
  within 1 s; an error, another principal or no answer is false. So each
  card opening makes one request to the configured server. With a
  gesture id (`defaults({ gesture })`) the card claims the worker's open
  request; a gesture the worker gave up on, already claimed, or issued to
  another tab is refused with `CardTooLate`.
- `stageSelection` stages a selection as a pending capture, in the
  sitting of the sender's page visit (see Pending captures). Nothing is
  sent until "Capture N" in the panel. The card's capture and every
  capture-mode highlight use it.
- `stageElement({ selector, stance, note? })` (Pick element) and
  `stagePage({ stance, note? })` (Whole page): the worker reads the
  element or the page itself, from the sender tab's top frame, through
  `content.extract`, so page text never arrives as a field of the request.
  An answer of another kind, for another element or from another origin
  is refused. A repository page stages no content, as on every path.
- `stageNote({ text, stance })` (Note): the typed text, trimmed, staged as
  a pending note (to the inbox at "Capture N", the tab URL as its source);
  its title is the tab's, as the browser reports it.
- `include({ selector })` (the ingest preview's include anyway): adds the
  dropped block the selector names to the pending page capture that holds
  the sender tab's preview. The worker reads the block itself, as for
  Pick element (see Ingest preview).
- `stageItems({ items, stance })` (Pick items): 1 to 500 items, each its
  text and its fields (`title`, `link`, `authors`, `date`, `summary`),
  every one checked and bounded by the worker; unknown fields are
  dropped. The list is the sender's page. All or none: a batch that would
  pass the 500 pending cap is refused whole (`StagingFull`).
- `unstageItems({ captureIds })` (an item toggled off): drops only the
  named captures that are pending items of the sender tab's open visit of
  the sender's page; any other id is skipped. Nothing else can be removed
  from a page.

Every method:

- Identity comes from the sender the browser stamps: its tab id and its
  document URL. A tab id or URL inside the message is never read. A
  sender outside a tab's top frame is refused.
- The worker refuses the same pages as the extension-page path, before
  storing anything (`CaptureWorker` in `src/worker/capture.ts`):
  incognito tabs, pages on the configured server, pages that are not
  http(s) or whose URL the browser withholds, a sender document on another
  origin than its tab, and pages the domain lists refuse. To decide, it
  reads settings: the configured server URL and the domain lists. The
  highlight stance is read, and the owner asked, only once the page is
  admitted.
- Each draft is checked, bounded and copied before any
  setting is read: the selected text, title, stance (one of the five
  values, or null for none), note and the quote anchor (at most 32
  characters of context each side). Anything else in it, hints included,
  is dropped: a page cannot add fields the user never typed. A field past
  its limit (`src/models/selection-draft.ts`) is refused with
  `DraftTooLarge` and nothing is stored: the selection at 512 KiB of
  UTF-8 (the page markdown cap), the note at 2 MiB (the server's note
  limit), the anchor quote at 16 KiB (the server's anchor limit), the
  title at 1024 characters, an element's selector at 4 KiB, a note's text
  at 512 KiB (the inbox note limit). A content, title, URL or tab put in
  an element, page or note draft is dropped.
- Stages for one profile and server run one at a time, so parallel calls
  from a page cannot pass the 500 pending captures (below) or stage one
  passage twice.
- The capture is bound to the server configured in options and counted
  against that server's daily limit when it is submitted. The anchor is
  staged with it and not sent (`SEND_ANCHORS`).
- No list, no retry, no submit, no settings, no token: the capture,
  lookup, knowledge, navigate, settings and api services refuse content
  scripts with `SenderNotAllowed` (test-pinned).

Firefox lets content scripts read `storage.local` (ADR-092 rule 10), so
"reads no storage" is a property of this extension's content script code,
pinned by a test that walks every module the content script entrypoint
imports (`src/content/entrypoint.test.ts`): none uses `storage.local`,
`storage.session`, `storage.sync` or an `@exo/storage` adapter. The walk
covers this extension's sources; the packages they import (`@exo/messaging`,
`@exo/splice`, React, Radix) are not walked. Firefox does not enforce it.

What a page can still learn: it can watch for the card's host element
being added to its DOM, which tells it the extension is installed and
that the page passes the user's domain lists (a refused page gets no
card). A script in the content-script world also gets the refusal by name
(`CaptureRefused`, `CaptureOff`) from `defaults`. Both are accepted for a
visible in-page card.

### Ingest preview

Before submit, the preview shows what a page capture would send. It is
drawn in a closed shadow root over the page, under the same rules as the
card: page styles do not reach it and the page cannot read it.

- **Kept region.** A dashed outline in the ingest colour marks the region
  the extraction kept, with the label "Will be ingested · <pipeline> ·
  <strategy> · ~N words". The kept root and the posted markdown come from
  one call to the readable-page model, so the outline is what is sent.
  `<pipeline>` is the one the capture names. When it names none, the label
  says "default pipeline": the server picks a pipeline from the content,
  and the extension cannot know which. `<strategy>` is the tier that found
  the region, in plain words (below). N counts the words of the posted
  markdown.
- **Dropped blocks.** Each block the markdown leaves out is dimmed with
  "Skipped: <reason>". The reasons are navigation, aside, related, ad and
  signup. Outside the kept region every such block counts. Inside it, only
  what the markdown conversion drops counts (a `nav`, `aside` or `form`):
  a "related" div inside the article is posted, so it is not dimmed. Only
  the outermost block is reported.
- **Readability.** When Readability rebuilt the region, there is no page
  element to outline. The label shows alone, pinned to the top right, and
  nothing is dimmed. This holds until the Readability result is mapped
  back to a page region (planned).
- **Include anyway.** While a pending page capture holds the page, each
  dimmed block offers "include anyway". With only the sidebar form holding
  the page there is no capture to add to, so blocks offer nothing. Only a
  click the browser saw from the user counts. While an include is in
  flight its button is disabled, so a second click sends nothing. Keys and
  clicks on the button do not reach the page's bubbling handlers, as with
  the card.
  - **Only the selector goes.** The block gets a selector that matches it
    alone, and `capture.page.include({ selector })` hands it to the worker.
    The worker refuses the same pages as every staging method.
  - **The worker reads the block.** It asks the tab's top frame for the
    block (`content.extract`, element, `dropped`). The content script
    answers only for a block its readable page drops. The block's
    markdown is appended to the stored body after a blank line, and the
    selector to the capture's `include[]`. On an unchanged page that is
    exactly the body the preview shows with the block included.
  - **What stays.** The profile, pipeline and idempotency key are kept as
    staged. The fingerprint is recomputed for the new body. `include[]` is
    kept by the extension only and is never posted.
  - **Order.** Blocks follow the region in the order they were included.
    A block already included changes nothing. The preview lists included
    blocks in page order, so with several blocks its text order can differ
    from the body's. The words are the same, so the label's ~N is the
    posted count.
  - **Limits.** Selectors of at most 512 characters, at most 32 blocks per
    capture, and a body of at most 512 KiB. A block cut at the cap is
    refused. Nothing is sent before "Capture N".
  - **Refusals.** A refused include, or a block no selector matches alone,
    leaves the block dimmed and says why under its label: a named worker
    refusal (`CaptureRefused`, `CaptureOff`, `DraftTooLarge`,
    `NothingToInclude`, ...) shows its own fixed text, as the card and
    toolbar do; anything else says "Could not include this block. Try
    again." Clicking include anyway again clears the message. The worker
    refuses with `NothingToInclude` when no pending page capture with a
    body holds the tab: none was staged, it was sent or discarded, or the
    server fetches the page.
  - **When the capture lets go.** On submit or discard, the preview comes
    off, or is drawn again without include anyway while the form still
    holds the page.
- **Server-fetched pipelines.** For a pipeline that fetches the page on
  the server (`url.repo`), nothing is outlined and the worker builds the
  label; the content script only draws it. The label comes from a dry
  run, `POST /api/v1/capture/preview`: "Will be ingested · url.repo ·
  <fetch step> · ~N words · fetched by the server: <title or URL>", the
  title or URL cut at 120 characters.
  - **The URL leaves before submit, only to a local server.** The dry
    run sends the repository root (`https://host/owner/repo`) and the
    pipeline, before any submit, and only when the ctxt server is on
    this computer (a loopback host). The server refuses any other field.
  - **Only the repository root.** Query, fragment, user name, password,
    port and any deeper path (a file, a pull request) are cut off. A
    URL carrying credentials (a user name or password, or a
    credential-shaped query key such as `token`) is never sent.
  - **Code hosts only.** The dry run goes out only for GitHub, GitLab and
    Bitbucket pages. With `url.repo` as the options' default pipeline,
    any other page gets no dry run and no preview.
  - **Once per repository.** The answer, or a failure, is kept per
    server and repository root while the worker runs: moving around one
    repository sends one dry run.
  - **No dry run, label only.** For a server elsewhere, a code-host page
    that names no repository, or a URL with credentials, the label is
    shown without a request: "Will be ingested · url.repo · fetched by
    the server".
  - If the dry run fails, no preview is shown.
- **No requests.** Drawing the preview, dimming blocks and including one
  send nothing. The preview has no service, message bus or HTTP client;
  page content leaves only on submit. The one request before submit is
  the dry run above, URL only.

Strategy names in plain words. A name not in the table is shown as is.

| Name | Label |
|---|---|
| `selector` | page section |
| `readability` | readable text |
| `density` | main text |
| `body` | whole page |
| `url_fetcher` | web page |
| `github_repo_fetcher` | GitHub repository |

**Shown and removed by the worker.** The worker sends `content.preview`
to the tab's top frame. It is worker-only, like `content.extract`.

- The request carries labels and selectors only. `{ show: 'page',
  pipeline?, include? }` draws the preview from the page itself.
  `{ show: 'server', label }` draws the server-fetched label and no
  outline.
  `{ show: 'none' }` removes it. Each field is bounded: a pipeline name
  up to 128 characters, at most 32 include selectors of up to 512
  characters each, a label up to 512 characters. Anything else is
  refused.
- The answer is `{ shown }` and nothing else. The worker reduces it to a
  boolean, so nothing more a script returns gets past.
- A holder keeps a tab: the capture form, or a pending capture. The
  preview is drawn on each hold, so a tab that moved to another page
  gets it again. It is removed when the last holder lets go.
- A tab is previewed only where a page capture would be staged. Private
  windows, pages that are not http(s), pages of the ctxt server and
  pages the domain lists refuse get no preview and no dry run, nor does
  any tab while the default pipeline setting cannot be read.
- Requests for one tab run in order, so a release always lands after
  the hold before it.
- The capture form holds the active tab while the Page tab could
  capture it. It lets go on submit, on another kind, on another tab, on
  a new page in the tab and when the form closes. After a send the
  preview stays off until the next edit. After a refused send it comes
  back.
- The side panel holds over a port of its own, `ctxt-ingest-preview`
  (`src/services/preview.ts`), accepted from extension pages only like
  the event-stream port. It posts `{ hold: tabId }` and
  `{ release: tabId }`. Each port is its own holder: when it closes,
  the worker lets go of every tab it held. A panel closed without
  running its cleanup leaves no preview behind, and closing the panel
  in one window leaves another window's preview alone. If the worker
  restarts, the panel reopens the port and holds the tabs it still
  holds.
- A pending page capture holds the tab it was staged in as
  `capture:<id>` (`PendingWorker.staged`, then `IngestPreviews.hold` in
  `src/worker/preview.ts`). Selections, elements and notes hold nothing.
  It lets go on ×, on "Discard all", on "Capture N" once the batch is
  counted (a batch refused at the daily limit keeps it), when the tab
  leaves the page or closes, and when the capture is deleted 24 h after the visit ends.
  These holds live in the worker, so closing the panel keeps them; they
  do not survive a worker restart yet. No extra dry run: a repository
  page is still dry-run once per server and root, however many holds.

The content script is not registered on any page yet (see above), so in
the browser nothing is drawn until it is.

### Third-party runtime dependencies

The content script bundles these, pinned exactly (there is no lockfile
yet, see Known limits), plus the packages they depend on:

| Package | Version | Licence | Why |
|---|---|---|---|
| `@mozilla/readability` | 0.6.0 | Apache-2.0 | `page` fallback when no content region matches: finds the article in an arbitrary page |
| `turndown` | 7.2.5 | MIT | HTML to markdown for `page` and `element` content; pipe tables are a local rule on top |
| `react`, `react-dom` | 19.3.1 | MIT | renders the in-page card (`react-dom` brings `scheduler`) |
| `radix-ui` | 1.8.1 | MIT | the stance picker's toggle group (`@radix-ui/react-toggle-group`, `@radix-ui/react-toggle` and their Radix helpers) |
| `lucide-react` | 1.82.0 | ISC | the stance icons (the non-colour cue on each swatch) |
| `class-variance-authority` | 0.7.1 | Apache-2.0 | button and toggle variants in the shared primitives |
| `clsx` | 2.1.1 | MIT | class names in the shared primitives (`cn`) |
| `tailwind-merge` | 3.7.1 | MIT | class names in the shared primitives (`cn`) |

The card's stylesheet also inlines Tailwind CSS 4.3.5 (MIT) output into
the shadow root: built at build time, not a runtime package.
`scripts/third-party-notices.mjs` lists every one of these, with its
licence text, in `THIRD_PARTY_NOTICES.txt` (it walks the whole declared
runtime tree, not the content script alone).

`turndown` depends on `@mixmark-io/domino` for Node only; its `browser`
field drops it, so the bundle does not contain it. `@types/turndown` 5.0.6
is a dev dependency (types only).

## Capture

A capture gesture (context menu, keyboard command) names a tab and a kind.
The worker makes the tab ready (host access for its site, content script
in place), asks the content script for the content, and stages a pending
capture in the outbox. Nothing is sent yet: "Capture N" in the panel
submits the pending captures, counted against the daily limit, and the
`capture.submit` job sends them.

- A send that cannot reach the server, or gets a 5xx, is tried again: at
  most 8 attempts per capture. The wait before retry n is drawn at random
  from 30 s (the browser's alarm minimum) to 30 s + 2^(n−1) s, so the 7
  waits fall between 30 s and 94 s each, and all of them together between
  3.5 and about 5.6 min. The random spread keeps many queued captures
  from hitting a recovering server together. The growing part stops at
  5 min (not reached within 8 attempts).
- A 503 with `Retry-After` (seconds or an HTTP date) sets the next wait
  instead: what the server asked, at least 30 s and at most 1 h. A wait
  still uses an attempt. No wait is ever longer than 1 h. A `Retry-After`
  that cannot be read is ignored. A 429 is a refusal for now: the capture
  is kept as refused, not retried, and its `Retry-After` is not waited on.
- After the 8th failed attempt the capture is marked failed and offers
  Retry (see Capture status).

- The capture is bound to the server configured in options when it is
  staged; the worker takes the server from its settings, never from the
  caller.
- At most 500 captures (the daily limit) wait per profile and server.
  Staging one more, from a gesture or from the in-page card, is refused
  with `StagingFull` ("500 captures are already waiting. Capture or
  discard some, then clip again.") and nothing is stored. A re-clip that
  answers an earlier capture is not refused. Sent captures no longer
  count.
- `profile` is the session's active profile, else the default from
  options. A profile the gesture names (the form sends the session's) is
  kept only when it is one of those two; any other is dropped as if none
  was named, so a sidebar still showing a pick from another server never
  sends it. The in-page card names none: its selections go to the
  same profile, and count against its 500.
  `auth_state` is always `unknown`.
- `stance` is sent as the typed value (`agree`, `lean-agree`, `neutral`,
  `lean-disagree`, `disagree`) when the gesture carries one, and left out
  otherwise. The same passage captured again with another stance is a new
  capture with the same `source_key`, so the server updates the stored
  one: it sets the new stance and keeps the old one in the object's
  stance history, with no new pipeline run
  (`TestCapture_KeyedRepeatAppliesStance` in
  `internal/server/http/handlers_capture_repeat_test.go`). Two pending
  captures of one passage on one page share their `source_key` and land
  on one server object the same way
  (`TestCapture_KeyedRepeatAppliesSubmission`).
- `pipeline` is the default from options when set. Otherwise a page on
  `github.com`, `gitlab.com` or `bitbucket.org` (host suffix) goes to
  `url.repo` with its URL and title only, and the server fetches the
  repository; anything else names no pipeline and gets the server's
  default. A selection or element never gets `url.repo`: its content
  would conflict with a fetch.
- A re-clip of the same content (same redacted body) within 60 seconds,
  to the same server, answers the earlier capture instead of staging a
  new one.
- Never captured, refused with `CaptureRefused` before the tab is made
  ready, its content read or anything stored: incognito tabs, pages on the
  configured server, and pages that are not http(s) or whose URL the
  browser withholds. These refusals apply to this extension-page path, not
  only to a later in-page one. The page URL is the one the browser reports
  for the tab; a content answer from another origin is refused.
- A page the domain lists refuse is not staged. When the user refuses
  host access, the capture is kept as rejected with the reason and the
  site's origin only (not the page URL), for the user to discard; it is
  never retried.
- A batch that would pass the daily limit is refused whole with
  `LimitReached`, saying what is left today; the captures stay pending.
  The counts are kept per server and local calendar day in the
  extension's own database on this device (`ctxt-day-limits`,
  `src/models/day-counter.ts`), which only the background worker opens;
  a browser restart or reload does not reset them, and neither does an
  update while that database still holds the day's counts. If the browser
  cannot read the counts, captures are refused as at the limit for the
  rest of the day (or until the database can be read again). If the
  browser evicts that database, or its `meta` record is lost, and an
  update follows on the same day, that day's count starts again from zero.
  The update that first brings this database also starts today's count at
  zero on development builds. Only the 500 ceiling is enforced for now: a
  lower limit set in options does not yet reach the counter (known gap,
  follow-up).
  A retry of a failed or rejected capture keeps its idempotency key.
- Redaction (when on in options) applies to every text field sent:
  title, note, hints, mentions, the captured text, and a selection's anchor
  (`exact`, `prefix`, `suffix`). Anchors are staged with the capture but
  sent with none yet (`SEND_ANCHORS` in `src/jobs/capture-submit.ts`).
- `stance` is sent only when the user picked one, as the typed value
  (`agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree`); any
  other value is refused before anything is stored. The stance is part of
  the fingerprint, so a re-clip of the same page with a new stance is a new
  capture with the same `source_key`, and the server updates the existing
  object (no duplicate).
- `mentions` are kept on the staged capture and sent on every capture
  body (page, highlight, element, note) when there are any.
- Every capture joins the sitting of its page visit, and its body carries
  `sitting_id` (the inbox route has no such field). The re-clip check
  ignores it: the same content on another visit is still a re-clip.

### Capture form

The side panel's start view (`src/entrypoints/sidepanel/capture/`).

- Under the panel's header and nav (see Panel shell). Its submit button is
  drawn at the end of the panel footer, beside "Saving to {server} ›
  {profile}" ("default profile" when neither a session pick nor an options
  default exists); every capture sent goes there.
- Kind tabs Page / Selection / Element. A capture asks the capture
  service to stage a capture of the active tab, then submits exactly that
  capture on the same action. A repeat answered with an already submitted
  capture counts as sent. There is no quick note.
- The Page and Selection tabs name the page: its title, then host and path
  in the mono face.
- Page tab, the page found by the lookup: a "Captured before" banner
  ("Captured 9 months ago. 1 capture, 3 mentions linked.") with Details,
  which reads and shows the captures from the page, the object's mentions
  (each opens its entity), related objects and "Open in ctxt" (the
  server's own UI, in a new tab, when it serves one), on a white panel
  (padding 10, 8 between every part). Nothing past the page lookup is read
  until Details opens. Related shows here only: the form has no Related
  section of its own.
- Page tab, lookups off: "Page lookups are off" with Why? (what a lookup
  sends, and when Recent on this device last sent a capture of the page),
  "Open in settings" and "Turn on lookups", which asks for the `tabs`
  grant in the click, then saves the setting; the page is looked up at
  once. Refused, the banner says lookups stay off and why. When the
  setting cannot be saved, a `tabs` grant the click gave is given back
  (one held before stays) and the banner says the setting was not saved.
  A server not on
  this computer shows no banner: lookups are for a local server only.
- The submit is "Update" on the Page tab when the lookup found the object
  kept under the page's address as its source key in the active profile:
  the server then updates that object in place, however old. Otherwise
  "Capture page"; Selection always says "Capture selection", and Element
  follows its list (below). With no profile picked or set, it stays
  "Capture page". Update and the captured-before date read every match of
  the lookup, a page of 100 at a time (up to 1,000 for the date); past
  that, one targeted read for the source key decides Update. The words
  come from `primaryLabel` in
  `capture/primary.ts`, read through `submitLabel` (below). The page's read carries the canonical URL it was
  looked up for; a read about another page (one from before a tab switch,
  kept while the next read is in flight or has failed) shows no banner and
  no Update.
- Selection tab: the text selected in the tab, read through the worker
  (the first 1,000 characters and the whole length; only from a tab a
  capture could read, never prompting) at once, every second while the
  panel shows and on focus. Shown in the serif face, cut to six lines,
  with the line under it saying what is sent and, when cut, how long it
  is. Capture selection is off until the first read answers, and with
  nothing selected ("Select text on the page"). A selection cleared while
  the note has focus leaves the note and its text in place (Capture
  selection off); the fields go once focus leaves them. The tab is checked again
  once the text is read: one that moved to another site meanwhile, or a
  site the domain lists now leave out, gives no text. A tab that cannot be
  read shows only the line under it; the capture reads the selection
  itself.
- Element tab: a list of picked elements sent as one capture. Picking
  stages, it never sends.
  - Empty: "Pick parts of this page" with "Pick an element".
  - Picking: the tab shows "Picking on the page" with Done picking (focused)
    and the list as it grows, without remove buttons. The page shows each
    staged element outlined with "n · label" above it and the picker bar
    at the bottom: Picking, "n staged · click to add, click again to
    remove" (announced politely), Clear and Done (Esc). A click adds an
    element, a click on a staged one removes it, Clear empties the list and
    picking goes on; Done, Esc, Done picking and closing the panel end it,
    as does another tab or another page in this one becoming the shown
    page (a pick answered after that is not added). A pick that fails
    takes the picker off the page too. The panel asks the page for one
    pick at a time, naming the staged selectors; a round left idle for 20
    seconds is asked again, so picking waits as long as the user does. The
    bar only takes the user's own clicks. There is no stance
    on the bar: the stance is set in the panel, one for the whole capture.
  - Staged: "Staged · 1 element" or "Staged · n elements, one capture";
    rows with their number (when there are several), a picture of the kind
    (chart, quote, table, text), the label, a two-line preview and Remove;
    Clear all when there are several; "+ Pick another element". After
    Remove, focus goes to the next row's Remove (the last row's when it was
    last) or to Pick an element when none is left; after Clear all, to Pick
    an element. With several, the hints label reads "Hints · applied to all
    n".
  - At most 50 elements: a pick past that is not added and the tab says
    "At most 50 elements go in one capture. Remove one to add another."
  - The submit reads "Finish picking first" (off) while picking, "Capture
    element" for one and "Capture n elements" for several ("Capture 0
    elements", off, for none): `submitLabel` in
    `src/entrypoints/sidepanel/capture/submit-label.ts`, the one function
    the form's submit reads. On send the worker reads each element again by
    its selector in the page, in order, and stages and submits one capture
    whose `elements[]` keep that order.
- The staged elements are part of the draft (below): kept across kind tabs,
  other tabs and a related object and back, dropped on send, Clear all or
  closing the panel. Like the rest of the draft they are not cleared when
  the followed tab navigates, but they are only sent from the page they
  were picked on: elsewhere the tab says so and the submit stays off until
  that page is shown again or the list is picked again.
- The active tab is the one in the window the sidebar acts on: its own in
  the side panel, the last focused normal window when ctxt is a window
  (see Where ctxt opens).
- Ingest preview: while the Page tab could capture the active tab, the
  page shows what would be sent (see Ingest preview). It goes on submit.
- Stance: the picker starts at the default from options (highlights: their
  own default, `neutral` unless changed; other kinds: none unless set),
  shown picked and changeable or clearable before sending; after a send the
  next capture starts from the defaults again. A default only fills the
  field of a capture the user started; it never starts one.
- The note hint reads "notes are private to you" for the owner's token and
  the restricted wording otherwise (also while unknown).
- Refusals show their fixed reason, never a URL: daily limit reached (what
  is left today), capture off for the site, private window, a page of the
  ctxt server, a page that cannot be captured, a closed tab, a note too
  long to send.
- Suggested chips sit under the hints (see Suggestions): accepting one adds
  it to the hints, dismissing hides it. The note field has the same `#`/`@`
  completion as the hints.
- Keyboard: kind tabs (arrow keys), the body, hints, note, stance
  (keys 1–5), then the footer: "Saving to", submit; Enter in a single-line
  field submits (in hints, Enter first accepts an open completion).
- The draft (kind, hints, note, picked stance, staged elements) is kept
  in memory for as long as the panel is open: opening a related object and
  going Back finds it as it was. Closing the panel drops it.

### Related

The form draws no Related section of its own: as designed, Related shows
only inside the open Captured before banner (its Details: objects sharing
the page object's mentions, see Side panel: this page, related, search).
The worker's `related` service (`src/assist/related.ts`,
`src/worker/related.ts`; extension pages only, content scripts refused)
still answers related objects and seen-before for a draft
(`POST /api/v1/related`); the form does not ask it. Its rules:

- The worker reads the tab's URL and title from the browser, never from the
  page. It asks only while lookups are on in options and the server is
  local (remote lookups have no opt-in yet; lookups must be on even for a
  local server, as for the page badge), and only for a tab a capture
  would take: not incognito, http(s), not a page of the ctxt server, no
  credential-shaped query key, a domain the lists allow. Otherwise it sends
  nothing and answers `off` with the reason (lookups, remote, page).
- Sent: the tab URL as a capture posts it, the mentions given, the
  session's profile (a lens), at most 5 rows. The page title and the typed
  text go too, redacted, only when the server's embedder is known not to
  be hosted (`local` or `none`): no hosted opt-in exists yet, so a
  `hosted` embedder, or one not known yet, gets no title and no typed
  text, related comes from same source and shared mentions only, and the
  answer says what was withheld. The worker keeps the embedder kind per
  server origin in memory.
  Before the first related request to a server it asks the kind once, under
  the same lookups and local-server rules: `GET /api/v1/suggest/tags?q=a&limit=1`,
  a fixed letter, no page data. The worker holds one kind per server for
  both suggest and related: every suggest answer (the chips' `POST`s,
  autocomplete's `GET`s) and every related answer replace it, so a kind
  learned from the chips needs no probe. Each answer names the server's
  embedder whether or not that request embedded anything. A probe that fails (an older server
  without suggest, a key that is not the owner's) is not repeated while the
  worker runs, and the kind stays unknown; so does any value that is not
  `none`, `local` or `hosted`. Page content is never read for related.
- The kind can be stale: a server switched to a hosted embedder after the
  probe said `local` still gets the title and typed text. Every related
  request therefore carries `no_hosted_embedding: true` (the same
  decision as suggest's `no_hosted_model`), and the server
  then runs no hosted embedder on them: the similar leg is skipped and the
  answer says `hosted`. From then on the worker sends no title and no typed
  text to that server; the answers to those requests still say `hosted`.
- Up to 5 rows, same page first, then shared mention, then similar; each
  with type, title, reason, date and the caller's own stance (a restricted
  caller's rows carry none).

### Suggestions

Suggested tags and mentions and `#`/`@` completion
([US-0424](../../docs/stories/capture/US-0424-capture-assist.md) (a), (b)) for the
sidebar form. The form asks the worker's suggest service
(`src/assist/suggest.ts`, served to extension pages only;
`src/assist/suggest-worker.ts`); it never calls the server.

- When the form opens, and again for another tab, URL or profile, the
  worker sends `POST /api/v1/suggest/tags` and `/suggest/mentions` with the
  tab's URL and title in a JSON body and no page content: suggest is
  match-only for every server, whatever suggest model it reports (`none`,
  `local` or `hosted`). Each body also carries `no_hosted_model: true`, so
  the server sends the draft to no hosted model. There is no per-server
  hosted opt-in yet; one decision (`refusesHosted` in
  `src/models/hosted.ts`) sets this flag and the related
  `no_hosted_embedding` for every server, and a server opted in later gets
  neither.
  The worker reads URL and title from the tab itself; the form sends only
  the tab id. The title is redacted whatever the redaction setting; the URL
  goes canonical (fragment and tracking keys dropped) and is left out when
  it has a credential-shaped query key.
- Chips are dashed until accepted; `new` marks a value not yet in the
  knowledge base. They never block: a capture sent before they arrive goes
  without them, and an unreachable server, a refused key or a refused page
  shows no chips and no error. A tag label with a space is not offered (it
  cannot be typed as one `#tag`).
- Completion: typing `#` or `@` in the hints or the note asks
  `GET /api/v1/suggest/tags` or `/suggest/mentions` 150 ms after typing
  pauses, with the typed token alone as `q` (at most 64 characters, else
  nothing is sent; a dotted mention goes in mention form, `@person.ad`).
  An answer for an earlier token is dropped. Case variants show once with
  their counts added, ranked prefix-first, then "Create … as new".
  Arrows move, Enter or Tab accept, Esc closes. Only what is in the field
  is sent with the capture: a highlighted entry or its faded rest is not.
  A pick in the note goes into the note text only.
- A value committed through "Create … as new", in the hints or the note,
  shows under its field marked `new` while the field holds it, until the
  capture is sent.
- Nothing is sent about a tab the capture paths refuse (private window,
  not http(s), the server's own pages), a page the domain lists refuse, or
  anything when the server is not on this computer (the lookups setting
  does not change that).
- Every answer reports `model` and `embedding` (`none`, `local`,
  `hosted`). The worker keeps them per server: a `GET`'s `model` tells what
  a draft would reach, a match-only `POST`'s only what it used, so only a
  `GET` changes it. `embedding`, from either, goes to the one embedder kind
  related reads (see Related). While the suggest
  model is reported `hosted`, the form says "Suggestions use this page's
  URL and title only: this server's suggest model is hosted."
- Decisions on chips are kept with the staged capture; the body does not
  carry them yet (see Browsers, data collection), and a restricted caller's
  form keeps none, since the server refuses another caller's feedback.
- The in-page card has no chips and no completion yet.

### Panel shell

The frame around every sidebar screen, the same in the side panel and in a
popup window (`src/entrypoints/sidepanel/Sidebar.tsx`, `SidebarHeader.tsx`).
Designed at 380 px wide; every control's hit area is at least 32 px.

- Header: the mark "c", the server pill and the settings gear. The pill
  shows a dot, the saved server's name (the instance name set on the
  Servers page; while none is set, its host with the port; one line, cut
  with an ellipsis, the whole name on hover) and its state from the settings
  service's connection test: "online", "connecting…" while the test has
  not answered, "unreachable", "token rejected", "no access", "server
  error" (the failing ones in the error colours). "No server" only when
  none is saved; "connection unknown" when one may be saved but cannot be
  named (the setting cannot be read, no host is left in it) or the session
  cannot be read. An address that is no URL ("example.com:8080") is named
  by its host; any scheme, credentials, path and query are cut, so
  neither reaches a page. One rule (`serverName`,
  `src/models/server-name.ts`) names the server in the pill, in "Saving to"
  and in the settings root's Servers row. "No name set" is an empty name or the install
  default ("default"; a dev or staging build's badge), which is also what a
  cleared name field saves. The test is kept per saved server address (a new server
  is "connecting…", never the old one's state) and runs again on any
  settings change and when settings in the panel close. It is a status,
  read out whole ("Server Home, online"). Unreachable, a
  rejected token, no access and a server error also say so under the
  header, with "Open settings": the red notice's outlined button (red edge
  and text on the alert's own fill, never a white or neutral fill; hover
  and disabled in the red too); not while settings show. The gear opens settings in the panel.
- Nav: Capture / Recent as underlined tabs; arrow keys move and open the
  tab reached, focus staying on it. A view reached from another (an object,
  an entity) selects neither tab and has its Back; there a tab opens on
  Enter or Space, so tabbing past the nav never leaves the view. Any other
  route change (a handed-over route, a link) moves focus to the new view.
  The view is the main landmark; its tab panel is no tab stop of its own,
  so Tab from the nav goes into the view.
- Footer, on Capture only, kept at the panel's bottom: where captures go
  and the form's primary action (see Profile switcher). While it shows, the
  page's scroll padding is the footer's drawn height, so a field scrolled
  into view stops above it.

### Profile switcher

The panel footer's "Saving to" trigger on the Capture view (the shared
`ProfileSwitcher` composite).

- Reads "Saving to" over "{server} › {profile}" (the server named as the
  header's pill names it; "default profile" when
  none is picked or set), each line cut with an ellipsis, the whole target
  in a tooltip on hover and focus; the `switch-profile` shortcut is
  announced on it.
- A click or the `switch-profile` command opens the list of the server's
  profiles (`GET /api/v1/profiles`), the options default marked "default";
  keys 1–9 pick, Esc closes, focus returns to the trigger. When the
  profiles cannot be read the list says "Could not load the server's
  profiles" (not "No profiles on this server") and the target stays. The
  list closes with the footer: a route handed over while it is open does
  not bring it back on Capture. The command opens
  the panel inside the key press and leaves the request in session storage
  for the sidebar of that window, as routes are handed over; from any view
  it returns to Capture with the list open.
- Picking switches the session's active profile: kept by the worker in the
  session storage area (kept across sidebar reopening and worker restarts,
  cleared when the browser restarts), served to extension pages only by the
  `session` service; content scripts are refused and nothing widens the
  area. The options default stays unless "Make default" is chosen, which
  saves the active profile as `defaultProfile` through the settings service.
  With nothing picked this session, the options default is the active profile.
- A pick is bound to the server it was picked on, as the token is: it is
  kept with that server's origin, read only while the server in effect is
  on that origin, and dropped when options save a server on another origin
  (with or without a new token). From then on captures, notes and
  profile-scoped reads use the options default, or no profile. An open
  sidebar re-reads the session after any settings write. A slug often
  names a client; it never goes to another server. The options default is
  cleared too when the server moves to another origin, unless the same save
  enters one.
- A profile slug or pipeline name goes to a server only if it was stamped
  for that server's origin, on every path that sends one:
  - capture submit (page, selection, element) and the inbox note carry the
    profile and pipeline stamped when staged, for the server the capture
    is bound to; a capture bound to another server is held, not sent;
  - "Capture N" stamps the target profile only on pending captures bound
    to the server in effect; one bound to another server keeps the profile
    stamped for that server and is held;
  - Retry and the requeue after a token change re-bind nothing: same
    server only;
  - Resend keeps the staged profile and pipeline on the server they were
    stamped for, and stamps them again for another server, or is refused
    and the capture stays held;
  - panel requests carry no profile; suggestions, related, lookups and
    search use the worker's profile for the server they go to.
- The pick also sets where a command or menu capture goes, and those show
  no target before sending.
- After a switch, search and this page are read again with the new profile,
  the form's footer names it, and captures and notes sent from then on use
  it, including those started by a command or menu. Suggested chips, tag
  and mention completions and related are asked again; the worker sends
  its own profile (the same rule), never one a page names, and sends
  nothing while that profile cannot be known. `useActiveProfile()` gives the target for
  any capture list.

### Pending captures

Above the form, the panel lists the pending captures of the page in the
shown tab (`Pending.tsx`), read from the worker's
`capture.pending` service (`src/services/pending.ts`, extension pages
only) through the data layer, again every 1.5 s while the panel is open
(a local read; nothing reaches the server). It shows nothing while none
are pending.

- "Pending · not sent yet": each capture with its passage (or the page
  title), its stance and note, and × to remove it. "Discard all" removes
  every one. Nothing is sent. Both go through the worker
  (`remove`, `discardAll`), which also tells the sitting's tab
  (`content.unmark`, ids only) to clear exactly those captures' marks,
  while the tab still shows that page; a tab with no content script any
  more clears nothing and the captures still go.
- A pending page capture keeps the ingest preview on its page until it
  is removed, discarded or sent (see Ingest preview).
- Carry over: hints and `@ns.name` mentions typed there and added become
  chips applied to every pending capture when they are sent; a chip can be
  removed. A malformed mention is refused by the worker. The field
  completes `#`/`@` tokens as the form's hints do (the worker's prefix
  lookup), about the target profile.
- Suggestions feedback staged with a form capture stays on it while it is
  pending and through "Capture N"; no body carries it while
  `SEND_SUGGESTIONS_FEEDBACK` is off.
- Footer: "into <profile> · N pending" and "Capture N". The target is the
  worker's profile rule over the capture settings (`stampedProfile`: the
  session's pick on the server in effect, else the options default); the
  panel never sends one. After a profile switch the list is read again at
  once and the footer names the new profile; "Capture N" stamps it.
- "Capture N" sends the sitting's pending captures as one batch: counted
  against the daily limit, the carry applied to each and the target
  profile to each bound to the server in effect, then each queued as its
  own `capture.submit` job, all sharing the sitting id. A capture staged
  before the server moved to another origin keeps the profile stamped for
  its own server and is held (see Recent captures). A batch past the
  limit is refused whole, the panel says what is left today, and the
  captures stay pending with no carry written.

A sitting is one visit of a page in a tab (`src/models/sittings.ts`,
IndexedDB beside the captures: id, normalized URL, tab, start, end,
carry). The first capture staged on the visit opens it; later ones join
it, also after "Capture N". When the tab goes to another page or closes,
the sitting ends; its pending captures are kept 24 h and shown again when
the page is back in a tab, and the next capture there joins the same
sitting. Pending captures are deleted 24 h after the visit ends, whether
or not you come back, never sent. The extension checks when it starts and
every 15 minutes (the `capture.purge` alarm, `src/jobs/pending-sweep.ts`),
and before each new capture, so expired captures never count toward the
500 waiting. The same check ends a visit whose tab closed or moved to
another page while the extension was stopped, and deletes a visit's record
(page, tab, times) once it has ended and holds no pending capture. Pending
captures survive closing the panel and the worker being stopped until then.
Pending captures go to the profile shown when you press Capture N, except
those staged for another server, which keep their own and are held. While
that profile cannot be known (no pick in the side panel and the default
profile setting unreadable), Capture N is refused and the captures stay
pending, nothing counted.

## Capture status

The sidebar's Recent captures view (`/recent`, the Recent tab of the
panel's nav) lists the newest 20 captures: the local outbox merged with the
server's `GET /api/v1/capture/recent`, both read through the worker.

- Each row shows one of three statuses in a fixed-width slot: Sent (done,
  or its job still running), Queued (waiting: its turn, a reachable
  server, a new token, or another server) or Failed (refused, failed or
  cancelled); then the title, and a line with what was captured (Page,
  Selection, Element, Item, Note) and how long ago, in one unit ("2 min
  ago", "10 months ago"), or, for a queued or failed capture, why ("token
  rejected", "cancelled on the server", "server unreachable" for a server
  not reached, the server's reason). Row actions
  are icon buttons named by their tooltips. While one runs, that row's
  actions are disabled: a second click sends nothing.
  In the worker a submit, retry, resend or discard of one capture runs
  one at a time, so two at once take the daily limit once, and a discard
  never removes a capture a retry is queueing.
- A sent capture with an object offers Open in ctxt: the object in the
  server's own UI (`/ui/objects/{id}`) in a new tab when the server serves
  one, otherwise the object view in the panel. Only for the server now
  saved: an object made on an earlier server is not opened against this one,
  and the UI link is asked again after a server change. An object id of
  `.` or `..` offers no Open.
- Rows from today (the device's calendar day) are listed under Today,
  older ones under Earlier. A server job no local capture sent (another
  device, an earlier install) is a row of its own, with no actions but
  Open in ctxt.
- Search or RSQL: typing filters the list by title or address, on this
  device only; Enter runs the query as a server search in the panel
  (`/browse`). Only the latest captures are listed, so with nothing
  matching the view says no recent capture matches and offers "Search
  the server for …" (the same server search) and Clear search.
  With no captures at all it says "No captures yet", with no search field.
- Retry on a capture that failed before the server accepted it (out of
  attempts) or was refused sends it again with the same idempotency key,
  as a new round of up to 8 attempts, not counted against the daily limit
  again. A refused capture also offers Discard; one refused because site
  access was not granted has nothing to send and offers Discard only.
- A capture the server accepted and whose job then failed shows "Failed
  on the server" with the server's reason and offers Retry and Discard.
  Retry sends it again with the same idempotency key; the server re-runs
  a failed job on replay (once per failure, one run at a time) and answers
  the same job, which the row follows as Processing again. That re-run is
  spend, so this Retry counts against the server's daily limit (refused
  whole with `LimitReached`, saying what is left; the capture stays
  failed). Until the
  worker has settled such a capture (it is still sent locally while the
  server's list already shows the job failed) the row offers nothing. A
  server job no local capture sent shows the same label when it failed,
  with no actions.
- A queued capture (waiting for its next try, "server unreachable" when
  the server was not reached) offers Retry and Discard. Retry gives it
  one try now, never at the same time as a send the worker is running,
  and counts nothing (it was counted when captured). Still unreachable,
  it stays queued and its next try keeps its time. Staged for a server
  other than the one now saved, it is held, as any try would hold it, and
  nothing is sent: a held capture leaves only by Send or Discard, never
  by Retry. Discard drops the capture and its body; its waiting try then
  finds nothing to send. A sent capture still offers no Discard.
- A capture whose job the server cancelled shows "Cancelled on the
  server" (with the server's reason, if it gave one) and offers Discard
  only: the server re-runs failed jobs on replay, not cancelled ones, so
  there is no Retry. While the capture is still sent locally the row
  offers nothing; a cancelled server job no local capture sent shows the
  same label, with no actions.
- Captures held for a server other than the one now saved are listed
  first, one group per server, named by its host ("Queued for {host}",
  "sends when {host} is active"); the saved server's captures follow
  under "Active server: {host}". Nothing in such a group is sent until
  you send it. A capture held on the saved server itself (a setting it
  needs could not be read) stays in the main list with its reason.
  Send to {host} sends it to the server now configured, same key, counted against
  that server's daily limit (refused whole with `LimitReached`, saying
  what is left); Discard drops it. Resent to another origin, it takes that
  server's profile and pipeline (the side panel's pick there, else the
  options defaults), never the ones it was staged with. A page clipped for
  a repository pipeline and now routed to a text one, or the reverse, is
  refused ("This capture was made for another pipeline. Clip the page
  again."), as is any Resend while a setting it needs cannot be read; the
  capture stays held and nothing is counted.
- Every capture, with the page text it holds, stays in the extension's
  database on this device until you discard it or remove the extension;
  sending a capture does not delete it. The Recent captures view offers
  Discard for captures held because the server changed, captures the
  server refused, and captures the server accepted but failed to process.
  It also offers Discard for a queued capture (waiting for its next try).
  It offers no Discard for any other capture: captures being sent, captures that ran out of
  attempts before the server accepted them (these offer Retry), captures
  waiting for a new API token, and captures the server has processed.
  Those stay on this device until the extension is removed. Pending
  captures, staged but not yet sent, are deleted 24 h after their page
  visit ends (see Pending captures), or by × and Discard all. Held captures
  are kept with no time limit. The view lists only the 20 newest captures
  and jobs: an older held, refused or failed capture is no longer listed,
  so it cannot be discarded, and it stays on this device until the
  extension is removed.
- Live updates: while an extension page holds the event-stream port, the
  worker reads `GET /api/v1/events` (`src/api/sse.ts`: fetch and a
  streamed body with the bearer header; heartbeats skipped; lines over
  64 KiB or events over 256 KiB dropped; reconnect after 1 s doubling to
  30 s, resuming after the last event id; a 401 or 403 stops it; a resume
  the server refuses, 410 `EVENT_ID_EXPIRED` or 400 `INVALID_EVENT_ID`,
  drops the id and reconnects at once without one, after a resync). The
  first page opens it on the configured server, the last to leave closes
  it, and a new server or token restarts it. A job event moves the sent
  captures with that job id bound to that server only: done (with the
  object the job made, read from `GET /api/v1/jobs/{id}`) or failed with
  the server's reason. Event types match by suffix, so the short
  `object.updated` counts. The worker then posts pages the event's kind.
  On a resync (events may be lost) the worker settles each sent capture
  bound to that server from `GET /api/v1/jobs/{id}`, then posts pages
  `resync`, and they refetch captures, jobs and what the knowledge base
  knows.
- With no page open, `capture.poll` (an Exo schedule, alarm
  `exo:sched:capture.poll`, every minute) asks `GET /api/v1/jobs/{id}` for
  each sent capture bound to the configured server, and turns itself off
  when none is left or a page connects. Opening Recent also settles sent
  captures whose jobs the server's list shows finished.
- Pages cannot report a job outcome: the capture service has no such
  method; only the worker's stream and poll settle captures.

## Known limits

- Highlight repaint is not scoped to the active profile: the page-captures
  lookup sends no profile (the server's `GET /captures` takes none) and its
  cache is keyed by server and URL, so a profile switch does not repaint.
  This stays for v1; a test pins it (`src/worker/revisit.test.ts`).
- A clip from the side panel needs a tab whose URL the browser reports to
  the worker (`activeTab` after a toolbar click or shortcut, host access,
  or `tabs` with lookups on); otherwise it answers "This page cannot be
  captured."
- The side panel cannot see the domain lists, so its first-clip prompt
  can ask for a site whose pages the worker then refuses (the domain
  lists, or the server's own origin when only `scripting` is missing);
  nothing is read or captured.
- Once a site is granted, the content script is registered and runs on
  it even when the site is on the domain deny list: the registration
  leaves out only the server's origin. Nothing is read, staged or sent
  from such a page, because the worker refuses it there: capture
  (`checkDomain` and `linkAllowed`, `src/models/outbound.ts:63-64` and
  `:72-74`), lookups (`src/worker/lookup.ts:240`) and suggest
  (`src/assist/suggest-worker.ts:148`) all check `domainAllowed`.
  Leaving deny-listed sites out of the registration is planned.
- After the server URL changes to an origin open in a granted tab, the
  script already injected there stays in that tab until it is reloaded;
  captures there are still refused (the server origin check).
- A shortcut or menu clip never prompts: on a site not yet granted it is
  refused ("Access to this site was not granted…"); a clip from the side
  panel asks.
- A tab loaded before the extension was reloaded or updated keeps no
  content script until it is reloaded or its site is newly granted.
- Suggestions and completion need the server's `/api/v1/suggest/*`
  routes; without them the form shows no chips and completion offers only
  "Create … as new". They go only to a server on this computer; the
  lookups setting does not change that, and a server elsewhere gets
  nothing until a per-server opt-in exists.
- Suggest is match-only for every server (no hosted opt-in yet): page URL
  and title, never page content.
- Highlight repaint runs only in a tab the content script runs on: for
  any other tab no page-captures lookup is sent. The hover card is read
  only (no stance change in place), and is not reachable without a mouse.
- Note to inbox works for a tab whose URL the browser reports to the
  worker (activeTab after a toolbar click, or host access).
- The note's `source` is the full tab URL, query string included: URLs are
  checked, not redacted, as for captures.
- No badge count yet, so none is refetched on a switch.
- An item without a source is matched by content only: changed text or
  another list URL on a re-collect makes a new object (see List items).
- "All across pages" is shown and not available yet.
- Item links keep their query strings (normalized: no credentials,
  fragment or tracking keys); a token in a page-supplied link (`?token=`,
  `?sig=`) is sent as it is, as for page URLs.
- Picking a new list on the same page needs every item of the current
  one deselected first; the field map is that of the first pick.
- After "Capture N" the page's picker still shows the sent items as
  selected; toggling one off removes nothing (it is no longer pending).
- No "Already in memory from this page" list: it waits for the page
  lookups, still in review.
- The pending list labels a picked element, a whole page and a note by
  the page title only; the note's text and the element's content are not
  shown there.
- `content.unmark` (like `content.extract`) also accepts the side panel:
  see Content script.
- The embedder kind is forgotten when the browser stops the worker; the
  next suggest or related answer sets it again, and a related request with
  no kind yet asks first. While the worker runs it is not probed again: a
  server that switches embedders is caught by `no_hosted_embedding` and by
  the next answer, not by a probe. The in-page card has no related strip
  yet.
- An `attach_to` refusal shows in Recent captures, not in the form, which
  has already said "Captured." when the job is refused.
- No lockfile: `@exo/*` is not published, and the link install writes none.
- Firefox: toolbar button, shortcuts and server grant do not work yet (see
  Browsers and the [smoke checklist](docs/firefox-smoke.md)).
- The Firefox sources archive carries `LICENSE` but no notices file (see
  Licence and notices).

## License

AGPL-3.0-only, the same licence and copyright holders as the repository root. See
[LICENSE](./LICENSE).
