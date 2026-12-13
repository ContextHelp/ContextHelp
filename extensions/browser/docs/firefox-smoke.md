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

Scripted headless run, 2026-12-13, Firefox 162.0, Exo `a4945c7`, the
development and production Firefox zips of the current build, installed as
a temporary add-on over WebDriver BiDi. Passed in both modes:

- background: the event page starts (`running`, reason `ADDON_INSTALL`);
- content script: injected after the optional grants, it returns the page
  extract (article tier) to the background and refuses the same request
  from an extension page in a tab (`UntrustedSender`);
- sidebar: opens on `sidepanel.html`, which renders, as does `options.html`.

The browser console showed no error from the extension, only Firefox's own
(telemetry client id, about:home startup cache). The run does not stand in
for any checklist step below.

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
| 2 | Read the load warnings on `about:debugging` | One warning: unknown permission `sidePanel`. Nothing else | **Exo gap**: shared code no longer calls `sidePanel`, but in a matrix build Exo shares the raw hatch's permission list between targets and the Chrome pass appends `sidePanel` to it, so the Firefox manifest still carries it. `exo build firefox` alone carries it too, because the raw hatch in `exo.config.ts` lists `sidePanel` for every target (checked at Exo a4945c7: with that entry removed, a Firefox-only build drops it and a matrix build still has it). To run manually |
| 3 | View → Sidebar → ctxt (or the sidebar switcher) | Side panel opens with the capture form, title and URL of the active tab | To run manually |
| 4 | Click the ctxt toolbar button, then click it again | The sidebar opens, then closes | Covered by tests: `src/panel.test.ts` (Exo panel primitive, Firefox toggles the sidebar on click). To run manually |
| 5 | Close the sidebar, press Alt+Shift+C; close it, press Alt+Shift+S (Option+Shift on macOS) | Each opens the sidebar | Covered by tests: `src/commands.test.ts` (Exo panel primitive, `sidebarAction.open` inside the command). To run manually |
| 6 | Shortcuts listed at `about:addons` → gear → Manage Extension Shortcuts | `clip-page` Alt+Shift+C, `clip-selection` Alt+Shift+S | To run manually |
| 7 | Options (`about:addons` → ctxt → Preferences): enter `http://127.0.0.1:8080` and the token, Save | Firefox asks for access to `127.0.0.1` (every port); after allowing, the page says access is allowed, says the Firefox access covers every port on the host, and the settings persist across a reload | Covered by tests: `src/env/definitions.test.ts`, `src/origin.test.ts`, `src/entrypoints/options/Options.test.tsx` (port-less pattern `http://127.0.0.1/*` on Firefox). To run manually |
| 8 | Open an `https` page, open the sidebar (step 3), Capture | The capture reaches the local server and shows up in `ctxt` | To run manually, after 7 |
| 9 | With a token saved (step 7), quit Firefox, start it again (load the temporary add-on again if needed), open options | Options says no API token is saved: the token lives in session storage, so the user enters it again after a browser restart | To run manually, after 7 |
| 10 | In options, change the server URL to another origin, Save | The page says the old API token was removed; captures go out without a token until one is entered | To run manually, after 7 |
| 11 | Remove the add-on, load it again | Fresh state, no leftover grants | To run manually |
| 12 | Install the zip through the install prompt: Firefox Developer Edition or Nightly with `xpinstall.signatures.required` set to `false`, `about:addons` → gear → Install Add-on From File (a temporary add-on skips the prompt) | The prompt lists authentication information, browsing activity and website content as required, and offers technical and interaction data as an optional choice; nothing else | To run manually |

## Also open in Exo

- `optional_host_permissions` support on Firefox is unproven in Exo.
- A matrix build leaks the Chrome pass's derived `sidePanel` permission into
  the Firefox manifest (step 2).
- `permissions.exclude` cannot remove a raw-hatch permission entry, so the
  leaked `sidePanel` cannot be dropped from config either (step 2).
- `@exo/storage` `requireNativeEnforcement` is not per storage area: with
  trusted-contexts mode and `requireNativeEnforcement: true`, the adapter
  throws on Firefox for `session` too (Firefox has no `setAccessLevel`;
  without the flag it falls back to an app-level guard;
  `packages/storage/src/chrome-storage-adapter.ts:211, 221-231` at Exo
  `a4945c7`). The token store does not use trusted-contexts mode, so no
  step depends on it (ADR-092 rule 10).
