import { defineConfig } from '@playwright/test';
import { defineExoE2E } from '@exo/e2e/config';

/**
 * Playwright config for the documentation screenshots (`make
 * screenshots-browser-ext`): only `e2e/*.shots.ts`, which the default
 * config's `*.spec.ts` match never picks up, so the e2e suite and CI never
 * run them. One worker: the shots use fixed ports so the URLs they show
 * stay the same from run to run. The same warm-up as the e2e suite.
 */
export default defineConfig({
  ...defineExoE2E(),
  globalSetup: './e2e/warmup.ts',
  testMatch: '**/*.shots.ts',
  workers: 1,
  outputDir: '.exo/screenshots-results',
});
