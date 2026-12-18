# Firefox smoke checklist

Manual, until Exo's e2e runner supports Firefox (it drives Chromium only).
Chrome is covered by `pnpm e2e`. Run this checklist on the Firefox build
before a release and when `exo.config.ts` or the Exo pin changes.

Status column:

- **Covered by tests** names the unit tests that exercise the step's code
  path on both browsers; the step still needs a manual run on Firefox.
- **To run manually** has not been run on a real Firefox yet. Record the
  date, Firefox version and result when it is.
- **Exo gap** is a known difference caused by Exo itself, raised upstream;
  record the result anyway and do not patch around it in app code.

No checklist step has been run by hand on Firefox yet: every step is to
run manually.

Scripted headless run, 2026-12-13, Firefox 162.0, Exo `e0f8bdd`, the
development and production Firefox zips of the current build, installed as
a temporary add-on over WebDriver BiDi. Passed in both modes, as at Exo
`5b07db1` (same zips: the bump changed only Exo's e2e harness and
`test:e2e`, and two zip runs at `e0f8bdd` hash the same as at `5b07db1`):

- background: the event page starts (`running`, reason `ADDON_INSTALL`);
- content script: injected after the optional grants, it returns the page
  extract (the article's heading and paragraphs) to the background and
  refuses the same request from an extension page in a tab
  (`UntrustedSender`);
- sidebar: opens on `sidepanel.html`, which renders, as does `options.html`.

The browser console showed no load warning from the extension (no
unknown-permission `sidePanel` warning). Besides Firefox's own errors
(telemetry client id, a closed-port notice from its message conduits), each
run logged three `uncaught exception: Object { message }` from privileged
code with no source file; the same three appear with the Exo `5b07db1` and
`f188b7d` builds of the same tree, and their origin is not identified. Both runs also
show failed requests to the placeholder server both zips were built with
(`https://ctxt.example.test`, which does not resolve; Firefox reports each
as a CORS failure). The run does not stand in for any checklist step below.

The same scripted check on Chrome for Testing 151 (the unpacked dev and
production builds, plus a content-script extract round trip) passed in
both modes, every step on the first attempt, with the extension id
`mibindpgfialdklihhfhnmhgagckgeeg` the manifest `key` pins. On earlier runs its first
step sometimes found `chrome.runtime` undefined in the worker before the
worker was up (development build) and passed on one retry. The cause is
not investigated; treat a second failure as a real one.

## Setup

- Firefox for desktop, 140 or later (the manifest's `strict_min_version`).
  Firefox for Android is not supported: the manifest has no
  `gecko_android`.
- A local server: `dpkms serve` (default `http://127.0.0.1:8080`) and an
  API token for it.
- `pnpm build` (development), or `pnpm zip` for the archive.
  Output: `.exo/dist-firefox-mv3-development/` and
  `.exo/ctxt-browser-0.1.0-firefox-development.zip`.

## Checklist

| # | Step | Expected | Status |
|---|---|---|---|
| 1 | `about:debugging` → This Firefox → Load Temporary Add-on → pick `manifest.json` in the dist dir (or the zip) | Loads as `ctxt (dev)`, id `ctxt-browser@ideacrafters.com` | To run manually |
| 2 | Read the load warnings on `about:debugging` | No warning | Covered by tests: `src/manifest.build.test.ts` (Firefox manifest has no `sidePanel` permission; `targets.firefox` excludes it). To run manually |
| 3 | View → Sidebar → ctxt (or the sidebar switcher) | Side panel opens with the capture form, title and URL of the active tab | To run manually |
| 4 | Click the ctxt toolbar button, then click it again | The sidebar opens, then closes | Covered by tests: `src/panel.test.ts` (Exo panel primitive, Firefox toggles the sidebar on click). To run manually |
| 5 | Close the sidebar, press Alt+Shift+C; close it, press Alt+Shift+S (Option+Shift on macOS) | Each opens the sidebar | Covered by tests: `src/commands.test.ts` (Exo panel primitive, `sidebarAction.open` inside the command). To run manually |
| 6 | Shortcuts listed at `about:addons` → gear → Manage Extension Shortcuts | `clip-page` Alt+Shift+C, `clip-selection` Alt+Shift+S | To run manually |
| 7 | Options (`about:addons` → ctxt → Preferences): enter `http://127.0.0.1:8080` and the token, Save | Firefox asks for access to `127.0.0.1` (every port); after allowing, the page says access is allowed, says the Firefox access covers every port on the host, and the settings persist across a reload | Covered by tests: `src/env/definitions.test.ts`, `src/origin.test.ts`, `src/entrypoints/options/Options.test.tsx` (port-less pattern `http://127.0.0.1/*` on Firefox). To run manually |
| 8 | Open an `https` page, open the sidebar (step 3), Capture page | On the first clip of the site, Firefox asks for access to the site (and to run scripts) on the click itself; after allowing, the capture reaches the local server and shows up in `ctxt`; a second clip there asks nothing | Covered by tests: `src/entrypoints/sidepanel/capture/CaptureForm.test.tsx` (request inside the click handler, before the worker is called), `src/worker/tab-access.test.ts` (the worker never prompts). To run manually, after 7 |
| 9 | With a token saved (step 7): `about:debugging` → This Firefox → ctxt → Terminate background script; open options | Options says an API token is saved; a capture still reaches the server | Covered by tests: `src/worker/start.test.ts` (a worker restarted over the same database reads the token back). To run manually, after 7 |
| 10 | On an `https` page the add-on has access to (step 8), run the content-script probe below in the content script's context | `typeof browser.storage.session` is `undefined`; `storage.local` holds no token; `indexedDB.open('ctxt-secrets')` creates a new, empty database on the page's origin (`oldVersion` 0, no object stores) | Covered by tests: `src/token-isolation.test.ts` (no page or content-script module names `ctxt-secrets` or loads the token store), `src/worker/start.test.ts` (Firefox shape: the token is in `ctxt-secrets` only); Chrome: `e2e/token.spec.ts`. To run manually, after 8 |
| 11 | In options, click Forget token; then enter the token again and Save | The page says "API token forgotten.", the "An API token is saved" line and the Forget token button go; after Save the line is back | Covered by tests: `src/entrypoints/options/Options.test.tsx`, `src/worker/start.test.ts` (the token is cleared on disk; a content script's request to clear it is refused). To run manually, after 7 |
| 12 | In options, change the server URL to another origin, Save | The page says the old API token was removed; captures go out without a token until one is entered | To run manually, after 7 |
| 13 | Remove the add-on, load it again | Fresh state, no leftover grants, no API token saved | To run manually |
| 14 | Install the zip through the install prompt: Firefox Developer Edition or Nightly with `xpinstall.signatures.required` set to `false`, `about:addons` → gear → Install Add-on From File (a temporary add-on skips the prompt) | The prompt lists authentication information, browsing activity and website content as required, and offers technical and interaction data as an optional choice; nothing else | To run manually |
| 15 | In the add-on installed in step 14, with Firefox's default privacy settings: enter the server and the token (step 7), quit Firefox, start it again, open options | Options says an API token is saved | Covered by tests: `src/worker/start.test.ts` (a fresh worker over the same database after a browser restart, reload, update, disable and enable). To run manually, after 14 |

### Content-script probe (step 10)

Open the page's Web Console and pick the ctxt content script in the
console's JavaScript context selector (if the console offers no
content-script context, record that and leave the step open). Then run:

```js
(async () => {
  const session = typeof browser.storage.session;
  const local = JSON.stringify(await browser.storage.local.get(null));
  const secrets = await new Promise((resolve) => {
    let oldVersion = -1;
    const req = indexedDB.open('ctxt-secrets');
    req.onupgradeneeded = (e) => (oldVersion = e.oldVersion);
    req.onerror = () => resolve({ error: String(req.error) });
    req.onsuccess = () => {
      const db = req.result;
      const stores = Array.from(db.objectStoreNames);
      db.close();
      indexedDB.deleteDatabase('ctxt-secrets');
      resolve({ oldVersion, stores });
    };
  });
  return { origin: location.origin, session, local, secrets };
})();
```

Expected: `origin` is the page's, `session` is `"undefined"`, `local` does
not contain the token, and `secrets` is `{ oldVersion: 0, stores: [] }`.
The probe deletes the empty database it created on the page's origin.

### Notes on the token steps

- Step 15 needs the installed add-on of step 14. A temporary add-on loaded
  again after a restart can get a new internal id, and with it an empty
  database: the token then reads as unset, which says nothing about the
  installed add-on.
- With "Delete cookies and site data when Firefox is closed" on, or after
  clearing history with site data, Firefox may clear the extension's
  database: options then say no API token is saved and ask for it again.
  That is the expected fail-safe; record the setting with the result.
- Forget token and a server change remove the token from the extension but
  are not secure erasure. If the profile may have been copied, revoke the
  key on the server (`ctxt auth key revoke`) and save a new one.

## Also open in Exo

- `optional_host_permissions` support on Firefox is unproven in Exo.
