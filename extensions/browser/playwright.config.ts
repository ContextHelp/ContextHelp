import { defineConfig } from '@playwright/test';
import { defineExoE2E } from '@exo/e2e/config';

/**
 * Playwright config for `exo test:e2e`. The command builds the extension
 * first and points the fixture at the fresh build (via EXO_E2E_DIST), so
 * `defineExoE2E()` needs no explicit `dist` here — it reads the build the
 * command produced. Add Playwright options (retries, reporters, trace)
 * around the spread as your project grows.
 *
 * globalSetup (e2e/warmup.ts) builds or finds dpkms once and launches the
 * browser once before any worker starts, so no test pays for a cold
 * machine.
 */
export default defineConfig({
  ...defineExoE2E(),
  globalSetup: './e2e/warmup.ts',
});
