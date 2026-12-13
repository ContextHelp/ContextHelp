import { defineBackground } from '@exo/cli';
import { defineMessages } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { registerCommands } from '../commands';
import { registerPanelBehavior } from '../panel';
import { BUILD, defaultProfile, instanceName, serverUrl } from '../settings';
import { ApiService } from '../worker/api';
import { serveWorkerServices } from '../worker/sender';
import { SettingsService } from '../worker/settings';
import { apiToken } from '../worker/token';

declare const chrome: { runtime: { getURL(path: string): string } };

// Service worker. Context menus, the HTTP client and the capture jobs land
// here.
export default defineBackground(() => {
  registerPanelBehavior();
  registerCommands();

  // The token is read only here; extension pages get settings and server
  // calls over these services, and content scripts are refused.
  const bus = defineMessages({ context: 'background' }) as unknown as MessageBus;
  serveWorkerServices(bus, chrome.runtime.getURL(''), {
    settings: new SettingsService({ instanceName, serverUrl, defaultProfile, token: apiToken }),
    api: new ApiService({ serverUrl, token: apiToken, defaultServerUrl: BUILD.serverUrl }),
  });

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
