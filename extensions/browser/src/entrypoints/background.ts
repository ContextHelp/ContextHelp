import { defineBackground } from '@exo/cli';
import { registerCommands } from '../commands';
import { registerPanelBehavior } from '../panel';

// Service worker. Context menus, the HTTP client and the capture jobs land
// here.
export default defineBackground(() => {
  registerPanelBehavior();
  registerCommands();

  // Not wired yet: nothing registers the content script, so it runs on no
  // page. Registration comes with capture orchestration (captureService in
  // src/services/capture.ts). It must:
  // - call chrome.storage.session.setAccessLevel(TRUSTED_CONTEXTS) first,
  //   before any content script is registered;
  // - register via registerForGrantedOrigins (@exo/cli) for granted
  //   origins only, leaving out the configured server origin: `<all_urls>`
  //   covers captured sites and the server alike, so "granted" alone would
  //   inject the capture script into the server's own pages;
  // - be tested for both: order, and the server origin excluded.
});
