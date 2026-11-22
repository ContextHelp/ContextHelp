import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from '@exo/cli';
import { hostAccess, parseMode, resolveMode } from './src/env/definitions.ts';
import { loadVars } from './src/env/load.ts';

const root = path.dirname(fileURLToPath(import.meta.url));

// One codebase, three modes (development | staging | production) chosen with
// `exo build --mode <name>`; see the README. The same mode and the same
// EXO_PUBLIC_* values reach the bundle through `@exo/cli/env`.
export default defineConfig(({ mode }) => {
  const m = resolveMode(parseMode(mode), loadVars(root, mode));
  const chrome = hostAccess(m, 'chrome');
  const firefox = hostAccess(m, 'firefox');

  return {
    // Distinct per mode so builds install side by side.
    name: m.displayName,
    description: 'Capture the current page into your ctxt knowledge base.',
    // The popup reads the active tab it was opened on.
    permissions: ['activeTab'],

    justifications: {
      tabs: 'the popup reads the title and URL of the active tab to capture it',
    },

    // Required access: this mode's own server only. Match patterns differ per
    // browser (Firefox has no ports), hence the per-target overlays. Optional
    // access backs the options page "custom server" override and exists only
    // in modes that allow one.
    ...(chrome.optional.length > 0 ? { optionalHostPermissions: chrome.optional } : {}),

    // Build both browsers with one `exo build` (`exo build firefox` builds one).
    browsers: ['chrome', 'firefox'],
    targets: {
      chrome: { hostPermissions: chrome.required },
      firefox: {
        hostPermissions: firefox.required,
        // Distinct add-on id per mode.
        extensionId: m.geckoId,
      },
    },
  };
});
