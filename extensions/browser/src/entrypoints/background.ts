import { defineBackground } from '@exo/cli';
import { defineMessages } from '@exo/messaging';
import type { PortLike, RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { registerCommands } from '../commands';
import { registerPanelBehavior } from '../panel';
import {
  BUILD,
  defaultPipeline,
  defaultProfile,
  domainAllow,
  domainDeny,
  instanceName,
  lookupsEnabled,
  redactCustom,
  redactEnabled,
  serverUrl,
} from '../settings';
import { ApiService } from '../worker/api';
import { acceptPagePorts, serveWorkerServices } from '../worker/sender';
import { SettingsService } from '../worker/settings';
import { apiToken } from '../worker/token';

declare const chrome: {
  runtime: { id: string; getURL(path: string): string; onConnect: NonNullable<RuntimeLike['onConnect']> };
};

// Service worker. Context menus, the HTTP client and the capture jobs land
// here.
export default defineBackground(() => {
  registerPanelBehavior();
  registerCommands();

  // The token is read only here; extension pages get settings and server
  // calls over these services, and content scripts are refused.
  const bus = defineMessages({ context: 'background' }) as unknown as MessageBus;
  // Every request about a page passes the domain lists and redaction in
  // ApiService, whichever page sent it.
  const api = new ApiService({
    serverUrl,
    token: apiToken,
    defaultServerUrl: BUILD.serverUrl,
    rules: { domainAllow, domainDeny, redactEnabled, redactCustom },
  });
  // Not wired yet: onTokenSaved (retry captures parked as unauthorized)
  // comes with the capture jobs in the worker.
  const settings = new SettingsService(
    {
      instanceName,
      serverUrl,
      defaultProfile,
      defaultPipeline,
      domainAllow,
      domainDeny,
      lookupsEnabled,
      redactEnabled,
      redactCustom,
      token: apiToken,
    },
    { connect: () => api.connect() },
  );
  serveWorkerServices(bus, chrome.runtime.getURL(''), { settings, api });

  // The server's event stream reaches pages over this port, from extension
  // pages only; any other opener is disconnected. The relay that posts
  // events to these ports is not built yet.
  const eventPorts = new Set<PortLike>();
  acceptPagePorts(
    chrome.runtime.onConnect,
    { runtimeId: chrome.runtime.id, extensionBase: chrome.runtime.getURL('') },
    (port) => {
      eventPorts.add(port);
      port.onDisconnect.addListener(() => eventPorts.delete(port));
    },
  );

  // Not wired yet: nothing registers the content script, so it runs on no
  // page. Registration comes with capture orchestration (captureService in
  // src/services/capture.ts). It must:
  // - register via registerForGrantedOrigins (@exo/cli) for granted
  //   origins only, leaving out the configured server origin: `<all_urls>`
  //   covers captured sites and the server alike, so "granted" alone would
  //   inject the capture script into the server's own pages;
  // - be tested for the server origin excluded.
});
