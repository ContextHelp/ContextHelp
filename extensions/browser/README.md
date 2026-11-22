# ctxt browser extension (early draft)

Chrome and Firefox (Manifest V3) popup that captures the current page into a
ctxt server. Built on [Exo](https://github.com/ExoFramework/exo).

- Popup: active tab title and URL, a hint field with `@mention` / `#tag`
  autocomplete, an optional note, and a Capture button.
- Options: server URL, API token, default profile.
- Only `http` and `https` pages can be captured. `utm_*` parameters and the
  URL fragment are removed before sending.

## Setup

Requires Node and pnpm as pinned in the repo (`mise.toml`, `packageManager`).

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
| Firefox gecko id | `CTXT_GECKO_ID`, default `ctxt-browser-dev@ctxt.invalid` | `CTXT_GECKO_ID`, default `ctxt-browser-staging@ctxt.invalid` | `CTXT_GECKO_ID` (required) |
| Output dir | `.exo/dist-<browser>-mv3-development` | `.exo/dist-<browser>-mv3-staging` | `.exo/dist-<browser>-mv3` |

A missing required variable fails the build and `exo check`. Distinct names,
gecko ids and output dirs let the three builds install side by side; dev and
staging show a badge in the popup and options page.

Setting values. `EXO_PUBLIC_CTXT_SERVER_URL` reaches the bundle (exo only
exposes `EXO_PUBLIC_*`, so it is public by design; the config reads it from
`publicEnv`); `CTXT_GECKO_ID` is read only by `exo.config.ts`, from `env`, for
the manifest. exo layers the files, so there is no custom loader. Precedence,
lowest to highest:
`.env`, `.env.local`, `.env.<mode>`, `.env.<mode>.local`, process env. Only
`.env.development` is committed. Put staging and production values in
`.env.staging.local` / `.env.production.local` (gitignored) or in CI env;
never commit them.

```sh
pnpm build:dev        # also :chrome / :firefox
EXO_PUBLIC_CTXT_SERVER_URL=https://ctxt-staging.example.com pnpm build:staging
EXO_PUBLIC_CTXT_SERVER_URL=https://ctxt.example.com CTXT_GECKO_ID=ctxt@example.com pnpm build:prod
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
`mode !== 'production'`; exo folds that branch and skips the helper, so it is absent from the production bundle and needs no
declaration there. Firefox patterns carry no port, so there the grant covers
every port on the host.

The options page mirrors one entry of the CLI's `server.urls` (`name`, `url`,
`token`): it is pre-filled with the mode's default instance, and the
URL (where allowed) and token can be overridden.

## Develop

```sh
pnpm dev                 # exo dev (development mode)
pnpm test                # unit tests
pnpm typecheck
pnpm check               # exo check --strict (development)
pnpm build               # development, chrome + firefox -> .exo/dist-*-mv3-development/
pnpm test:e2e            # popup render smoke (needs Playwright Chromium)
```

## Load unpacked

1. `pnpm build:dev` (or `build:staging` / `build:prod`)
2. Chrome: `chrome://extensions`, enable Developer mode, Load unpacked,
   select `.exo/dist-chrome-mv3-<mode>/` (`dist-chrome-mv3` for production).
   Firefox: `about:debugging`, This Firefox, Load Temporary Add-on, select
   `.exo/dist-firefox-mv3-<mode>/manifest.json`.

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
  history.
- Firefox: match patterns ignore ports, so granting a server grants every port
  on that host. Host-access parity is untested.
- Firefox gecko ids for development and staging are `.invalid` placeholders;
  set `CTXT_GECKO_ID` for real signing.
