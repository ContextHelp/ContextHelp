import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from '@exo/cli';
import { hostAccess, parseEnvName, resolveEnv } from './src/env/definitions.ts';
import { writeBuildInfo } from './src/env/generate.ts';

// One codebase, three environments chosen at build time by CTXT_ENV
// (development | staging | production; default development), for example
// `CTXT_ENV=staging CTXT_STAGING_URL=https://... exo build`. exo has no
// build-mode flag, so the environment is an env var; see the README.
const env = resolveEnv(parseEnvName(process.env.CTXT_ENV), process.env);

// The bundle reads its environment from a generated module, written here so
// every exo command (build, dev, check, manifest) agrees with the manifest.
writeBuildInfo(path.dirname(fileURLToPath(import.meta.url)), env);

const chrome = hostAccess(env, 'chrome');
const firefox = hostAccess(env, 'firefox');

export default defineConfig({
  // Distinct per environment so builds install side by side.
  name: env.displayName,
  description: 'Capture the current page into your ctxt knowledge base.',
  // The popup reads the active tab it was opened on.
  permissions: ['activeTab'],

  justifications: {
    tabs: 'the popup reads the title and URL of the active tab to capture it',
  },

  // Required access: this environment's own server only. Match patterns
  // differ per browser (Firefox has no ports), hence the per-target overlays.
  // Optional access backs the options page "custom server" override and
  // exists only in environments that allow one.
  ...(chrome.optional.length > 0 ? { optionalHostPermissions: chrome.optional } : {}),

  // Build both browsers with one `exo build` (`exo build firefox` builds one).
  browsers: ['chrome', 'firefox'],
  targets: {
    chrome: { hostPermissions: chrome.required },
    firefox: {
      hostPermissions: firefox.required,
      // Distinct add-on id per environment (raw overlay; no typed gecko id
      // config in exo yet).
      manifest: { browser_specific_settings: { gecko: { id: env.geckoId } } },
    },
  },
});
