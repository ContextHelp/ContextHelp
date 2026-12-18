import { defineConfig } from '@exo/cli';
import { SERVER_URL_VAR, parseMode, resolveMode } from './src/env/definitions.ts';

/**
 * Firefox add-on id (emitted as browser_specific_settings.gecko.id): the
 * add-on's permanent identity once signed. Email-style, not a mailbox.
 */
const GECKO_ID = 'ctxt-browser@ideacrafters.com';

/**
 * Lowest Firefox version the add-on installs on: the built-in data consent
 * experience needs it (exo derives the same floor from the data collection
 * declaration and refuses anything lower). Desktop only: no gecko_android, so the add-on is
 * not offered on Firefox for Android, which has no sidebar.
 */
const FIREFOX_MIN_VERSION = '140.0';

/**
 * What Firefox shows at install as collected or transmitted. Captures send
 * page URLs and content plus the API token to the configured server, which
 * is outside the add-on, so `none` would be false. Suggestion feedback is
 * the optional technicalAndInteraction type.
 */
const DATA_COLLECTION = {
  required: ['authenticationInfo', 'browsingActivity', 'websiteContent'],
  optional: ['technicalAndInteraction'],
};

/**
 * Public key (base64 DER SPKI) that pins the Chrome extension id to
 * mibindpgfialdklihhfhnmhgagckgeeg, so unpacked and packed builds share one
 * id. Chrome only. The private key is not in the repo and builds do not
 * need it.
 */
const CHROME_PUBLIC_KEY =
  'MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAjKrTJEaKCB8go0aydShxkSLoudBLHiLafSm9uQ0+ZExJbKmS8Vp751i2lSzvC/1b5YX5p23HJ5Qp9OO0UOLcS/HnQlbFXxg1e0C7MmGu5SFe1a/FMQ7c+JKv2DXK3pg54W62r/i9lsZRU8HuwIrzZn+Rna5AkQb611nBji7UiNvs+f1J2m62pSim23eALSy2NN3y1OiIFyrLNmsdY4jUy+TYgZTm65mBsw1Ej81jvp1x+0hzOQhzfYuV9UjRkzHzBhoKyucA464YCwRE5lBqBp5NM1f71AyLHsfPjePy7Bquz2/yzHNr3fsiZD6nNyB8ugnz8cuO085I2UBrGgQGpQIDAQAB';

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
      chrome: { manifest: { key: CHROME_PUBLIC_KEY } },
      // Firefox has no sidePanel permission (the panel is sidebar_action)
      // and warns about an unknown one on load; the exclude drops the
      // hatch's entry from the firefox manifest only.
      // Typed gecko settings: exo emits them under
      // browser_specific_settings.gecko and checks them against its derived
      // floor and Mozilla's data types.
      firefox: {
        permissions: { exclude: ['sidePanel'] },
        extensionId: GECKO_ID,
        strictMinVersion: FIREFOX_MIN_VERSION,
        dataCollection: DATA_COLLECTION,
      },
    },

    // The install-time set is fixed and pinned in the raw hatch below, so it
    // does not move with what the code happens to use yet.
    // src/manifest.build.test.ts checks the emitted manifest against it.

    // Asked for when a feature first needs it, never at install: `tabs`
    // when the user turns on page lookups, `scripting` and page host
    // access on the first clip of each origin (the worker registers the
    // content script for granted origins, minus the server's; see
    // src/permissions/register.ts), and the server origin when the
    // user saves or tests the connection. A granted origin is exempt from
    // CORS, so the server needs no extension-specific CORS rule.
    permissionPolicy: { tabs: 'runtime', scripting: 'runtime', hostAccess: 'runtime' },

    // Store-review text for every grant; `exo zip` folds it into
    // .exo/permissions.md.
    justifications: {
      activeTab:
        'reads the page the user is on when they click the toolbar button or press a capture shortcut',
      alarms:
        'retries captures that could not reach the server, even after the browser stops the extension, ' +
        'asks the server about sent captures while no extension page is open, ' +
        'and deletes unsent pending captures 24 h after the visit ends',
      contextMenus:
        'adds five menu items: capture page, capture selection, capture element and open ctxt side panel ' +
        'on the page right-click menu, and open side panel on the toolbar button menu',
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
    // open the panel, or the panel page in a popup window where the "Open
    // ctxt in" setting asks for one (src/panel.ts). Install-time permissions, all without
    // an install warning: activeTab (toolbar click and commands grant the
    // current tab), alarms (capture retry, sent-capture job poll, pending sweep),
    // contextMenus (right-click captures), sidePanel (chrome only, see
    // targets), storage. `tabs` and `scripting` are declared optional so
    // they exist before code first requests them.
    // Commands go through the hatch because exo's typed `commands` are not
    // yet emitted into the built manifest. Alt+Shift (Option+Shift on mac):
    // Ctrl/Command+Shift+C is the DevTools inspect shortcut, and
    // Ctrl/Command+Shift+P opens a private window in Firefox. Chrome takes
    // at most four suggested keys; three are used
    // (https://developer.chrome.com/docs/extensions/reference/api/commands).
    // The `ctxt` address bar keyword (src/omnibox/omnibox.ts) is a manifest
    // key, not a permission: Chrome's install warnings come from permissions
    // (https://developer.chrome.com/docs/extensions/develop/concepts/permission-warnings),
    // and the install sets stay as they are (src/manifest.build.test.ts).
    manifest: {
      action: { default_title: 'ctxt' },
      omnibox: { keyword: 'ctxt' },
      permissions: ['activeTab', 'alarms', 'contextMenus', 'sidePanel', 'storage'],
      optional_permissions: ['scripting', 'tabs'],
      commands: {
        'clip-page': {
          description: 'Capture the current page',
          suggested_key: { default: 'Alt+Shift+C' },
        },
        'clip-selection': {
          description: 'Capture the selected text',
          suggested_key: { default: 'Alt+Shift+S' },
        },
        'switch-profile': {
          description: 'Switch profile',
          suggested_key: { default: 'Alt+Shift+P' },
        },
      },
    },

    // One notices file per zip: scripts/third-party-notices.mjs writes
    // LICENSE and THIRD_PARTY_NOTICES.txt (declared runtime tree plus the
    // substrate list, each with its licence text) into public/. exo's own
    // notices list only the measured bundle, without the linked @exo/*
    // packages or licence text for every package, so they stay off; that
    // also drops modules.json from each dist. exo archives the project
    // LICENSE either way, the sources archive included.
    // src/zip.build.test.ts still builds with them on to check ours covers
    // every package exo measured.
    notices: false,

    // No install-time host access. One optional grant covers both page
    // capture and whatever server the user configures.
    optionalHostPermissions: ['<all_urls>'],

    // Five install-time permissions on chrome trip permission-count (>= 5;
    // firefox has four). The waiver covers that rule only; it also matches
    // the required-host count, which the manifest test keeps at zero. Exo
    // applies it to every target, firefox included, so it is safe only while
    // src/manifest.build.test.ts pins the exact install set of both targets:
    // keep both exact-set tests.
    compliance: {
      waive: [
        {
          rule: 'permission-count',
          file: 'exo.config.ts',
          because:
            'chrome install set is exactly storage, alarms, contextMenus, sidePanel, activeTab (firefox: ' +
            'the same minus sidePanel), none of which shows an install warning; ' +
            'src/manifest.build.test.ts pins that exact set per target and no required ' +
            'hosts in the emitted manifest, so any addition fails the tests. alarms keeps offline ' +
            'capture retries and the sent-capture job poll alive across worker eviction; ' +
            'contextMenus backs the five menu items ' +
            '(capture page, capture selection, capture element, open ctxt side panel, open side panel); ' +
            'dropping either removes a capture path for no install-warning gain',
        },
      ],
    },
  };
});
