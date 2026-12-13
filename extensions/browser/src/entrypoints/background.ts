import { defineBackground } from '@exo/cli';
import { panel } from '@exo/cli/panel';
import type { PortLike, RuntimeLike, TabsLike } from '@exo/messaging';
import { registerCommands } from '../commands';
import { activeTabId } from '../gestures';
import { registerMenus } from '../menus';
import { registerPanelBehavior } from '../panel';
import {
  BUILD,
  defaultHighlightStance,
  defaultPipeline,
  defaultProfile,
  defaultStance,
  domainAllow,
  domainDeny,
  instanceName,
  lookupsEnabled,
  redactCustom,
  redactEnabled,
  serverUrl,
} from '../settings';
import { ApiService } from '../worker/api';
import { acceptPagePorts } from '../worker/ports';
import { servePageServices, serveTokenServices, workerBus } from '../worker/serve';
import { SettingsService } from '../worker/settings';
import { CaptureStub, KnowledgeStub, LookupStub } from '../worker/stubs';
import { apiToken } from '../worker/token';

declare const chrome: {
  runtime: RuntimeLike & { id: string; getURL(path: string): string; onConnect: NonNullable<RuntimeLike['onConnect']> };
  tabs: TabsLike;
};

// Service worker: panel behaviour, commands, context menus, the HTTP client
// and the services extension pages call. Capture, lookups and knowledge are
// stubs until their tasks land: they reject with NotImplemented, or
// NotSupported where the server has no such feature.
export default defineBackground(() => {
  const capture = new CaptureStub();

  // One panel path for both browsers: Exo maps it to Chrome's side panel
  // and Firefox's sidebar. Listeners register on every start; the menus
  // themselves only on install and update.
  registerPanelBehavior(panel);
  const gestures = { panel, capture, activeTabId };
  registerCommands(gestures);
  registerMenus(gestures);

  // The token is read only here; extension pages get settings and server
  // calls over these services, and content scripts are refused. One bus
  // carries both services; its event hub admits extension pages only.
  const bus = workerBus(chrome.runtime, chrome.tabs);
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
      defaultHighlightStance,
      defaultStance,
      token: apiToken,
    },
    { connect: () => api.connect() },
  );
  serveTokenServices(bus, { settings, api });
  servePageServices(bus, { capture, lookup: new LookupStub(), knowledge: new KnowledgeStub() });

  // The server's event stream reaches pages over this port, from extension
  // pages only; any other opener is disconnected. The relay that posts
  // events to these ports is not built yet.
  const eventPorts = new Set<PortLike>();
  acceptPagePorts(chrome.runtime, (port) => {
    eventPorts.add(port);
    port.onDisconnect.addListener(() => eventPorts.delete(port));
  });

  // Not wired yet: nothing registers the content script, so it runs on no
  // page. src/permissions/register.ts holds the registration; calling it
  // here must leave out the configured server origin: `<all_urls>` covers
  // captured sites and the server alike, so "granted" alone would inject
  // the capture script into the server's own pages. Exo's registrar has no
  // way to leave one origin out yet. Test the server origin excluded.
});
