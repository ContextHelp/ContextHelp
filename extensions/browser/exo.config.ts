import { defineConfig } from '@exo/cli';
import { SERVER_URL_VAR, hostAccess, parseMode, resolveMode } from './src/env/definitions.ts';

// One codebase, three modes (development | staging | production) chosen with
// `exo build --mode <name>`; see the README. The same mode and the same
// EXO_PUBLIC_* values reach the bundle through `@exo/cli/env`.
export default defineConfig(({ mode, publicEnv }) => {
  const m = resolveMode(parseMode(mode), {
    [SERVER_URL_VAR]: publicEnv.EXO_PUBLIC_CTXT_SERVER_URL,
  });
  const host = hostAccess(m);

  return {
    // Distinct per mode so builds install side by side.
    name: m.displayName,
    description: 'Capture pages into your ctxt knowledge base.',
    browsers: ['chrome'],

    // Install-time grants are derived from the code (storage, sidePanel,
    // and alarms / contextMenus once the worker uses them); declaring a
    // grant no code uses fails `exo check --strict`. The raw hatch below
    // pins the two the derivation cannot prove.

    // Asked for when a feature first needs it, never at install: `tabs`
    // when the user turns on page lookups, `scripting` and page host
    // access on the first clip of each origin (the content script is then
    // registered for granted origins only).
    permissionPolicy: { tabs: 'runtime', scripting: 'runtime', hostAccess: 'runtime' },

    // Store-review text for every grant; `exo zip` folds it into
    // .exo/permissions.md.
    justifications: {
      activeTab:
        'reads the page the user is on when they click the toolbar button or press a clip shortcut',
      sidePanel: 'shows the capture form and what the knowledge base knows about the page',
      storage: 'keeps the server address, API token and capture defaults on this device',
      [host.required[0]]: 'sends captures to the ctxt server this build is configured for',
      tabs: 'reads the active tab URL to show what the knowledge base already knows about the page',
      scripting:
        'injects the capture script into a page only after the user grants access to its site',
      '<all_urls>':
        'reads a page only on sites the user grants, on first clip, to capture its content',
      ...Object.fromEntries(
        host.optional.map((p) => [
          p,
          'reaches a self-hosted ctxt server at an address the user enters on the options page',
        ]),
      ),
    },

    // Raw manifest hatch. The side panel is the only extension surface:
    // there is no popup entrypoint, so the toolbar click opens the panel.
    // `activeTab` is pinned so the toolbar click and the commands grant the
    // current tab. `sidePanel` is derived from the sidepanel entrypoint but
    // the drift gate does not count that as a use, so it is pinned too.
    // Commands go through the hatch because exo's typed `commands` are not
    // yet emitted into the built manifest.
    manifest: {
      action: { default_title: 'ctxt' },
      permissions: ['activeTab', 'sidePanel'],
      commands: {
        'clip-page': {
          description: 'Clip the current page',
          suggested_key: { default: 'Ctrl+Shift+C', mac: 'Command+Shift+C' },
        },
        'clip-selection': {
          description: 'Clip the selected text',
          suggested_key: { default: 'Ctrl+Shift+S' },
        },
      },
    },

    // Required access: this mode's own server only. Optional access backs
    // the options page "custom server" override and exists only in modes
    // that allow one.
    hostPermissions: host.required,
    ...(host.optional.length > 0 ? { optionalHostPermissions: host.optional } : {}),
  };
});
