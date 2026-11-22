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

## Develop

```sh
pnpm dev                 # exo dev
pnpm test                # unit tests
pnpm typecheck
pnpm check               # exo check --strict
pnpm build               # chrome + firefox -> .exo/dist-*-mv3/
pnpm zip
pnpm test:e2e            # popup render smoke (needs Playwright Chromium)
```

## Load unpacked

1. `pnpm build`
2. Chrome: `chrome://extensions`, enable Developer mode, Load unpacked,
   select `.exo/dist-chrome-mv3/`.
   Firefox: `about:debugging`, This Firefox, Load Temporary Add-on, select
   `.exo/dist-firefox-mv3/manifest.json`.

## Configure

Open the extension options:

- Server URL: default `http://127.0.0.1:8080`. For any other server, Save
  asks the browser for access to that origin.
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
