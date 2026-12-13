import { defineBackground } from '@exo/cli';
import { registerCommands } from '../commands';
import { registerPanelBehavior } from '../panel';
import { apiService } from '../services/api';
import { settingsService } from '../services/settings';
import { BUILD, defaultProfile, instanceName, serverUrl } from '../settings';
import { ApiService } from '../worker/api';
import { SettingsService } from '../worker/settings';
import { apiToken } from '../worker/token';

// Service worker. Context menus, the HTTP client and the capture jobs land
// here.
export default defineBackground(() => {
  registerPanelBehavior();
  registerCommands();

  // The token is read only here; pages get settings and server calls over
  // these services (ADR-092 rule 10).
  settingsService.serve(new SettingsService({ instanceName, serverUrl, defaultProfile, token: apiToken }));
  apiService.serve(new ApiService({ serverUrl, token: apiToken, defaultServerUrl: BUILD.serverUrl }));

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
