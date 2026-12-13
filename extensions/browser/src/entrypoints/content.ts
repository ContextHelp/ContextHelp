import { defineContentScript } from '@exo/cli';

// Page extraction, selection helper and element picker land here. Host
// access is a runtime grant (see exo.config.ts), so the script runs only on
// origins the user has granted.
export default defineContentScript({
  matches: ['<all_urls>'],
  main() {},
});
