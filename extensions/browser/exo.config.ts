import { defineConfig } from '@exo/cli';
import { SERVER_URL_VAR, parseMode, resolveMode } from './src/env/definitions.ts';

// One codebase, three modes (development | staging | production) chosen with
// `exo build --mode <name>`; see the README. The same mode and the same
// EXO_PUBLIC_* values reach the bundle through `@exo/cli/env`.
export default defineConfig(({ mode, publicEnv }) => {
  const m = resolveMode(parseMode(mode), {
    [SERVER_URL_VAR]: publicEnv.EXO_PUBLIC_CTXT_SERVER_URL,
  });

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
    // registered for granted origins only), and the server origin when the
    // user saves or tests the connection. A granted origin is exempt from
    // CORS, so the server needs no extension-specific CORS rule.
    permissionPolicy: { tabs: 'runtime', scripting: 'runtime', hostAccess: 'runtime' },

    // Store-review text for every grant; `exo zip` folds it into
    // .exo/permissions.md.
    justifications: {
      activeTab:
        'reads the page the user is on when they click the toolbar button or press a clip shortcut',
      sidePanel: 'shows the capture form and what the knowledge base knows about the page',
      storage: 'keeps the server address, API token and capture defaults on this device',
      tabs: 'reads the active tab URL to show what the knowledge base already knows about the page',
      scripting:
        'injects the capture script into a page only after the user grants access to its site',
      '<all_urls>':
        'reads a page only on sites the user grants, on first clip, to capture its content; ' +
        'reaches the ctxt server the user sets in options, once they save or test the connection',
    },

    // Raw manifest hatch. The side panel is the only extension surface:
    // there is no popup entrypoint, so the toolbar click opens the panel.
    // `activeTab` is pinned so the toolbar click and the commands grant the
    // current tab. `sidePanel` is derived from the sidepanel entrypoint but
    // the drift gate does not count that as a use, so it is pinned too.
    // Commands go through the hatch because exo's typed `commands` are not
    // yet emitted into the built manifest. Alt+Shift (Option+Shift on mac):
    // Ctrl/Command+Shift+C is the DevTools inspect shortcut.
    manifest: {
      action: { default_title: 'ctxt' },
      permissions: ['activeTab', 'sidePanel'],
      commands: {
        'clip-page': {
          description: 'Clip the current page',
          suggested_key: { default: 'Alt+Shift+C' },
        },
        'clip-selection': {
          description: 'Clip the selected text',
          suggested_key: { default: 'Alt+Shift+S' },
        },
      },
    },

    // No install-time host access. One optional grant covers both page
    // capture and whatever server the user configures.
    optionalHostPermissions: ['<all_urls>'],
  };
});
