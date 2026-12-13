# ctxt browser extension (early draft)

Chrome (Manifest V3, Chrome 116+) extension that captures pages into a ctxt
server. Built on [Exo](https://github.com/ExoFramework/exo). Talks to
`dpkms serve` over HTTP only.

- Side panel: the only extension surface (there is no popup). Today it holds
  the capture form: active tab title and URL, a hint field with
  `@mention` / `#tag` autocomplete, an optional note, and a Capture button.
- Options: server URL, API token, default profile.
- Keyboard commands: `clip-page` (Ctrl+Shift+C, Command+Shift+C on macOS) and
  `clip-selection` (Ctrl+Shift+S). Both open the side panel for now. Change
  them at `chrome://extensions/shortcuts`.
- Only `http` and `https` pages can be captured. `utm_*` parameters and the
  URL fragment are removed before sending.

## Layout

```
exo.config.ts        permissions, permission policy, justifications, raw manifest hatch
catalog.json         contribution catalog entry (.github/catalog.schema.json)
public/icon/         toolbar and store icons (16, 32, 48, 128)
src/entrypoints/     background.ts, content.ts, sidepanel/, options/
src/                 shared modules (api, env, hint, url, settings, commands)
e2e/                 Playwright specs (exo test:e2e)
```

exo derives the manifest from `src/entrypoints/`: `sidepanel/index.html`
becomes `side_panel`, `options/index.html` becomes `options_ui`. Do not add a
`popup/` entrypoint.

## Permissions

| Grant | When | Why |
|---|---|---|
| `storage` | install | server address, token and defaults on this device |
| `sidePanel` | install | the side panel |
| `activeTab` | install (pinned in the raw hatch) | the page under a toolbar click or shortcut |
| this build's server origin | install | send captures |
| `tabs` | runtime, when page lookups are turned on | read the active tab URL for lookups |
| `scripting` + page hosts (`<all_urls>`) | runtime, first clip on each origin | run the capture script on granted sites only |
| `http://*/*`, `https://*/*` | runtime, development and staging only | a custom server entered in options |

`alarms` and `contextMenus` join the install-time set once the worker uses
them: exo derives grants from the code, and `exo check --strict` rejects a
grant no code uses. Justifications live in `exo.config.ts`; `exo zip` writes
them to `.exo/permissions.md` for store review.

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

`EXO_LOCAL` is the Exo working tree (the directory containing `packages/`).
`scripts/link-exo.sh` runs `pnpm install` with `scripts/local-exo.pnpmfile.cjs`,
which rewrites every `@exo/*` dependency to a `link:` path under `EXO_LOCAL`.
No lockfile is read or written, so no machine-specific path is committed.
Rebuild the Exo packages after pulling Exo changes.

Once `@exo/*` 0.1.0 is published, a plain `pnpm install` works and a lockfile
can be committed.

## Modes

One codebase, three exo build modes: `development` (default for `exo dev`),
`staging`, `production`. Pick one with `--mode`; `exo.config.ts` is a
`defineConfig(({ mode, env, publicEnv }) => ...)` function, and the bundle
reads `mode` and `env` from `@exo/cli/env`. See exo's `modes` doc.

| | development | staging | production |
|---|---|---|---|
| Name | `ctxt (dev)` | `ctxt (staging)` | `ctxt` |
| Server origin | `EXO_PUBLIC_CTXT_SERVER_URL`, committed in `.env.development` (`http://127.0.0.1:8080`) | `EXO_PUBLIC_CTXT_SERVER_URL` (required, https) | `EXO_PUBLIC_CTXT_SERVER_URL` (required, https) |
| Required hosts | that server only | that server only | that server only |
| Optional hosts | any `http://*/*`, `https://*/*` | any `http://*/*`, `https://*/*` | none |
| Custom server in options | yes | yes | no (read-only URL) |
| Output dir | `.exo/dist-chrome-mv3-development` | `.exo/dist-chrome-mv3-staging` | `.exo/dist-chrome-mv3` |
| Zip | `ctxt-browser-0.1.0-chrome-development.zip` | `ctxt-browser-0.1.0-chrome-staging.zip` | `ctxt-browser-0.1.0-chrome.zip` |

A missing required variable fails the build and `exo check`. Distinct names
and output dirs let the three builds install side by side; dev and staging
show a badge in the side panel and options page.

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
EXO_PUBLIC_CTXT_SERVER_URL=https://ctxt-staging.example.com pnpm build:staging
EXO_PUBLIC_CTXT_SERVER_URL=https://ctxt.example.com pnpm build:prod
pnpm check:dev | check:staging | check:prod   # exo check --strict --mode <mode>
pnpm zip:dev | zip:staging | zip:prod
```

Permission model: the manifest asks for the mode's own server origin only. A
match pattern cannot name an origin that is unknown at build time, so a
user-chosen server needs the broad optional `http(s)://*/*` hosts; that is the
trade-off. Development and staging accept it (LAN and tunnel servers,
requested at runtime when the user saves). Production does not: it declares no
optional hosts, the options page cannot change the server URL, and a saved URL
other than the build's origin is ignored. To use another server, build with a
different `EXO_PUBLIC_CTXT_SERVER_URL` (or use a staging build). The runtime
`permissions.host(...)` call lives in a component rendered only when
`mode !== 'production'`; exo folds that branch and skips the helper, so it is
absent from the production bundle and needs no declaration there.

The options page mirrors one entry of the CLI's `server.urls` (`name`, `url`,
`token`): it is pre-filled with the mode's default instance, and the
URL (where allowed) and token can be overridden.

## Develop

```sh
pnpm dev                 # exo dev (development mode)
pnpm test                # unit tests
pnpm typecheck
pnpm check               # exo check --strict (development)
pnpm build               # development -> .exo/dist-chrome-mv3-development/
pnpm e2e                 # side panel and options smoke (needs Playwright Chromium)
```

## Sideload

1. `pnpm build:dev` (or `build:staging` / `build:prod`), or `pnpm zip:<mode>`.
2. `chrome://extensions`, enable Developer mode, then either Load unpacked and
   select `.exo/dist-chrome-mv3-<mode>/` (`dist-chrome-mv3` for production), or
   drag the zip from `.exo/` onto the page.

## Configure

Open the extension options:

- Instance name: label only.
- Server URL: the mode default (see Modes). Where a custom
  server is allowed, Save asks the browser for access to that origin.
- API token: sent as `Authorization: Bearer <token>`. Stored unencrypted in
  the browser profile.
- Default profile: optional; sent as `profile`.

## Hints

Separate with commas or spaces. `#x` is hint `x`; `@a.b` is a mention
(`^@[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`); anything else is a plain hint.
A malformed `@token` (e.g. `@Foo`) is sent as a plain hint with a warning.
Text with an inner `@` (`jo@acme.com`) is a plain hint, no warning.
To send a literal `@` hint, escape it: `\@foo` is the hint `@foo`, never a
mention, no warning (autocomplete does not trigger after `\@`). The server
stores hints verbatim and takes mentions only from the `mentions` field, so no
encoding is needed.
Type `@` or `#` for suggestions (arrow keys, Enter or Tab to pick, Esc to
dismiss).

## Known limits

- CORS: the server must allow the extension origin for non-loopback hosts; a
  server-side fix is pending, so use a localhost server for now.
- `#tag` suggestions need `GET /api/v1/tags`; without it the field simply
  shows no tag suggestions.
- Capture only: no inbox, selection or element clips, profile picker, or
  history. The side panel reads the active tab once, when it opens.
- The toolbar button does not open the side panel yet; use a shortcut or
  Chrome's side panel menu.
- No lockfile: `@exo/*` is not published, and the link install writes none.
