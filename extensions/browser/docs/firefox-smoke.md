# Firefox smoke checklist

Manual, until Exo's e2e runner supports Firefox (it drives Chromium only).
Chrome is covered by `pnpm e2e`. Run this checklist on the Firefox build
before a release and when `exo.config.ts` or the Exo pin changes.

Steps marked **blocked on Exo** fail today by design: the app code stays
in the browsers' shared surface and Exo has no cross-browser API for that
step yet. Record the result anyway; do not patch around it in app code.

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
| 1 | `about:debugging` → This Firefox → Load Temporary Add-on → pick `manifest.json` in the dist dir (or the zip) | Loads as `ctxt (dev)`, id `ctxt-browser@ideacrafters.com` | |
| 2 | Read the load warnings on `about:debugging` | No warnings | **blocked on Exo**: `sidePanel` is in the install set (unknown permission in Firefox) until Exo has a panel API |
| 3 | View → Sidebar → ctxt (or the sidebar switcher) | Side panel opens with the capture form, title and URL of the active tab | |
| 4 | Click the ctxt toolbar button | Side panel opens | **blocked on Exo**: Firefox has no `setPanelBehavior`; needs an Exo panel primitive |
| 5 | Alt+Shift+C, then Alt+Shift+S (Option+Shift on macOS) | Each opens the side panel | **blocked on Exo**: `sidePanel.open` has no Firefox mapping in Exo |
| 6 | Shortcuts listed at `about:addons` → gear → Manage Extension Shortcuts | `clip-page` Alt+Shift+C, `clip-selection` Alt+Shift+S | |
| 7 | Options (`about:addons` → ctxt → Preferences): enter `http://127.0.0.1:8080` and the token, Save | Firefox asks for access to the server; after allowing, the page says access is allowed and the settings persist across a reload | **blocked on Exo**: Firefox match patterns carry no port, and the grant pattern is built from the URL with its port; needs an Exo per-target origin pattern helper |
| 8 | Open an `https` page, open the sidebar (step 3), Capture | The capture reaches the local server and shows up in `ctxt` | Depends on 7 |
| 9 | With a token saved (step 7), quit Firefox, start it again (load the temporary add-on again if needed), open options | Options says no API token is saved: the token lives in session storage, so the user enters it again after a browser restart | Depends on 7 |
| 10 | In options, change the server URL to another origin, Save | The page says the old API token was removed; captures go out without a token until one is entered | Depends on 7 |
| 11 | Remove the add-on, load it again | Fresh state, no leftover grants | |
| 12 | Install the zip through the install prompt: Firefox Developer Edition or Nightly with `xpinstall.signatures.required` set to `false`, `about:addons` → gear → Install Add-on From File (a temporary add-on skips the prompt) | The prompt lists authentication information, browsing activity and website content as required, and offers technical and interaction data as an optional choice; nothing else | |

## Also open in Exo

- `exo check` checks only the first browser in the matrix and takes no
  browser argument, so CI cannot run `exo check --strict` on the Firefox
  target. It passes when Firefox is put first locally.
- `optional_host_permissions` support on Firefox is unproven in Exo.
- `exo build` and `exo zip` print "The exo toolchain reported an
  unexpected internal message" on the Firefox target; the build still
  succeeds.
