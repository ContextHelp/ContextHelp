import { defineConfig } from '@exo/cli';
import { SERVER_URL_VAR, parseMode, resolveMode } from './src/env/definitions.ts';

/**
 * Firefox add-on id (browser_specific_settings.gecko.id): the add-on's
 * permanent identity once signed. Interim value, pending the owner's choice;
 * change it before any signing.
 */
const GECKO_ID = 'ctxt-browser@ideacrafters.com';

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
    // One build per browser: .exo/dist-chrome-mv3 and .exo/dist-firefox-mv3.
    // exo maps side_panel to sidebar_action and the service worker to
    // background scripts for firefox. Browser divergence lives only in
    // `targets`, never in app code.
    browsers: ['chrome', 'firefox'],
    targets: {
      firefox: { extensionId: GECKO_ID },
    },

    // The install-time set is fixed and pinned in the raw hatch below, so it
    // does not move with what the code happens to use yet.
    // src/manifest.build.test.ts checks the emitted manifest against it.

    // Asked for when a feature first needs it, never at install: `tabs`
    // when the user turns on page lookups, `scripting` and page host
    // access on the first clip of each origin (the worker is to register the
    // content script for granted origins, minus the server's; not wired yet,
    // see src/entrypoints/background.ts), and the server origin when the
    // user saves or tests the connection. A granted origin is exempt from
    // CORS, so the server needs no extension-specific CORS rule.
    permissionPolicy: { tabs: 'runtime', scripting: 'runtime', hostAccess: 'runtime' },

    // Store-review text for every grant; `exo zip` folds it into
    // .exo/permissions.md.
    justifications: {
      activeTab:
        'reads the page the user is on when they click the toolbar button or press a clip shortcut',
      alarms: 'retries captures that could not reach the server, even after the browser stops the extension',
      contextMenus: 'adds the clip page, clip selection and clip element items to the right-click menu',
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
    // there is no popup entrypoint, and the worker sets the toolbar click to
    // open the panel (src/panel.ts). Install-time permissions, all without
    // an install warning: activeTab (toolbar click and commands grant the
    // current tab), alarms (capture retry), contextMenus (right-click
    // clips), sidePanel, storage. `tabs` and `scripting` are declared
    // optional so they exist before code first requests them.
    // Commands go through the hatch because exo's typed `commands` are not
    // yet emitted into the built manifest. Alt+Shift (Option+Shift on mac):
    // Ctrl/Command+Shift+C is the DevTools inspect shortcut.
    manifest: {
      action: { default_title: 'ctxt' },
      permissions: ['activeTab', 'alarms', 'contextMenus', 'sidePanel', 'storage'],
      optional_permissions: ['scripting', 'tabs'],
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

    // Five install-time permissions trip permission-count (>= 5). The waiver
    // covers that rule only; it also matches the required-host count, which
    // the manifest test keeps at zero.
    compliance: {
      waive: [
        {
          rule: 'permission-count',
          file: 'exo.config.ts',
          because:
            'install set is exactly storage, alarms, contextMenus, sidePanel, activeTab, none of which ' +
            'shows an install warning; src/manifest.build.test.ts pins that exact set and no required ' +
            'hosts in the emitted manifest, so any addition fails the tests. alarms keeps offline ' +
            'capture retries alive across worker eviction; contextMenus backs the right-click clip ' +
            'actions; dropping either removes a capture path for no install-warning gain',
        },
      ],
    },
  };
});
