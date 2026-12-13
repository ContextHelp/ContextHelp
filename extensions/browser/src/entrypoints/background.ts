import { defineBackground } from '@exo/cli';
import { panel } from '@exo/cli/panel';
import type { RuntimeLike, TabsLike } from '@exo/messaging';
import { createChromeStorageAdapter, createIndexedDbAdapter } from '@exo/storage';
import type { Opening, Target } from '../services/navigate';
import { registerCommands } from '../commands';
import { activeTabId } from '../gestures';
import { createCaptureJobs } from '../jobs/registry';
import { registerMenus } from '../menus';
import { createCaptureStore } from '../models/captures';
import { createDailyLimit } from '../models/daily-limit';
import { activeProfile } from '../models/session';
import { registerPanelBehavior } from '../panel';
import { pendingRoute, pendingSwitcher } from '../routes/pending';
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
import { NotImplemented } from '../services/contracts';
import { ApiService, serverConnection, streamConnection, type ApiServiceDeps } from '../worker/api';
import { CaptureWorker, readCaptureSettings, readHighlightStance, type TabAccess, type TabInfo } from '../worker/capture';
import { CardGestures } from '../worker/card-gestures';
import { contentClient } from '../worker/content';
import { InboxWorker } from '../worker/inbox';
import { EventRelay } from '../worker/events';
import { Navigator, sidebarSurface, sidebarSwitcher } from '../worker/navigate';
import { acceptPagePorts } from '../worker/ports';
import { PageCaptureWorker } from '../worker/page-capture';
import { contentBus, servePageCapture, servePageServices, serveTokenServices, workerBus } from '../worker/serve';
import { SessionWorker } from '../worker/session';
import { SettingsService } from '../worker/settings';
import { KnowledgeStub, LookupStub } from '../worker/stubs';
import { apiToken } from '../worker/token';

declare const chrome: {
  runtime: RuntimeLike & { id: string; getURL(path: string): string; onConnect: NonNullable<RuntimeLike['onConnect']> };
  tabs: TabsLike & {
    get(tabId: number): Promise<{ url?: string; incognito: boolean }>;
  };
};

// Service worker: panel behaviour, commands, context menus, the HTTP client,
// capture staging and submit, and the services extension pages call.
// Lookups and knowledge are stubs until their tasks land: they reject with
// NotImplemented, or NotSupported where the server has no such feature.
export default defineBackground(() => {
  // Every request about a page passes the domain lists and redaction in
  // the worker, whichever page sent it.
  const apiDeps: ApiServiceDeps = {
    serverUrl,
    token: apiToken,
    defaultServerUrl: BUILD.serverUrl,
    rules: { domainAllow, domainDeny, redactEnabled, redactCustom },
  };
  const api = new ApiService(apiDeps);

  // Captures and their job queue live in IndexedDB, the day counters in
  // storage.local, so neither eviction nor a restart loses or resets them.
  // Each submit attempt reads server, token and rules afresh.
  const captures = createCaptureStore({ adapter: createIndexedDbAdapter({ database: 'ctxt-captures' }) });
  // The server's event stream is held while an extension page holds the
  // event-stream port; with none, capture.poll asks for sent captures'
  // jobs on an alarm instead (ADR-092 rule 6).
  const relay = new EventRelay({
    connect: () => streamConnection(apiDeps),
    captures,
    onPages: () => void jobs.syncPoll(),
  });
  const jobs = createCaptureJobs({
    adapter: createIndexedDbAdapter({ database: 'ctxt-capture-jobs' }),
    captures,
    limit: createDailyLimit({ adapter: createChromeStorageAdapter('local') }),
    connect: () => serverConnection(apiDeps),
    pagesConnected: () => relay.pages(),
  });
  jobs.listen();
  // Repair after eviction: a queued capture whose dispatch was lost.
  jobs.drain().catch((err: unknown) => console.error('capture jobs: drain:', err));

  // Not wired yet: nothing registers the content script (see the end of
  // this function), so no tab can be made ready and every capture gesture
  // ends here; gestures take NotImplemented as no capture.
  const tabs: TabAccess = { ensure: () => Promise.reject(new NotImplemented('capture: content script in tab')) };
  // tabs.get needs no permission; the URL is withheld without host access
  // or activeTab, and a capture of a tab whose URL is withheld is refused.
  const tabInfo: TabInfo = {
    get: async (tabId) => {
      const { url, incognito } = await chrome.tabs.get(tabId);
      return { url, incognito };
    },
  };
  const captureSettings = () =>
    readCaptureSettings({
      serverUrl,
      defaultServerUrl: BUILD.serverUrl,
      defaultProfile,
      activeProfile,
      defaultPipeline,
      rules: apiDeps.rules,
    });
  // Open-card requests in flight: a card claims its gesture before it
  // opens; once a gesture's fallback ran, its card never opens.
  const cardGestures = new CardGestures();
  const content = contentClient(contentBus(chrome.runtime, chrome.tabs), cardGestures);
  const capture = new CaptureWorker({
    captures,
    jobs,
    tabs,
    tabInfo,
    content,
    settings: captureSettings,
    server: async () => {
      const { serverUrl: url, api: client } = await streamConnection(apiDeps);
      return { serverUrl: url, api: client };
    },
    highlightStance: () => readHighlightStance(defaultHighlightStance),
    // The sidebar's source for its note hint (FR-16).
    isOwner: () => api.isOwner(),
  });
  // Note to inbox: the source is the tab the panel shows, read here by id.
  // Its URL is withheld without host access or activeTab, and a note from a
  // tab whose URL is withheld is refused.
  const inbox = new InboxWorker({ captures, jobs, tabInfo, settings: captureSettings });

  // One panel path for both browsers: Exo maps it to Chrome's side panel
  // and Firefox's sidebar. Listeners register on every start; the menus
  // themselves only on install and update. Every gesture opens a view
  // through navigate(): the sidebar on the route today; a full-tab page
  // claims targets with navigator.register later.
  registerPanelBehavior(panel);
  const navigator = new Navigator(sidebarSurface(panel, pendingRoute));
  const gestures = {
    navigate: (t: Target, at?: Opening) => navigator.navigate(t, at),
    capture,
    activeTabId,
    card: { open: (tabId: number) => content.openCard(tabId) },
  };
  registerCommands({ ...gestures, openSwitcher: sidebarSwitcher(panel, pendingSwitcher) });
  registerMenus(gestures);

  // The token is read only here; extension pages get settings and server
  // calls over these services, and content scripts are refused. One bus
  // carries both services; its event hub admits extension pages only.
  const bus = workerBus(chrome.runtime, chrome.tabs);
  // A new token resends the captures parked as unauthorized, same keys.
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
      activeProfile,
    },
    { connect: () => api.connect(), onTokenSaved: () => jobs.requeueUnauthorized() },
  );
  serveTokenServices(bus, { settings, api });
  // The sidebar's active profile (FR-22): session area, worker only, bound
  // to the server it was picked on.
  const session = new SessionWorker({ activeProfile, defaultProfile, serverUrl, defaultServerUrl: BUILD.serverUrl });
  servePageServices(bus, {
    capture,
    lookup: new LookupStub(),
    knowledge: new KnowledgeStub(),
    navigate: navigator,
    inbox,
    session,
  });
  // The one service content scripts reach: the in-page card reads its
  // defaults and stages a selection of its own tab, nothing else.
  servePageCapture(bus, new PageCaptureWorker(capture, cardGestures));

  // The server's event stream reaches pages over this port, from extension
  // pages only; any other opener is disconnected before the relay sees it.
  acceptPagePorts(chrome.runtime, (port) => relay.attach(port));
  // A new server or token: an open stream starts over on what is saved now
  // (changing the server clears the token, rule 7).
  serverUrl.subscribe(() => relay.restart());
  apiToken.subscribe(() => relay.restart());
  // After eviction or a restart: the poll matches the captures sent now.
  void jobs.syncPoll();

  // Not wired yet: nothing registers the content script, so it runs on no
  // page. src/permissions/register.ts holds the registration; calling it
  // here must leave out the configured server origin: `<all_urls>` covers
  // captured sites and the server alike, so "granted" alone would inject
  // the capture script into the server's own pages. Exo's registrar has no
  // way to leave one origin out yet. Test the server origin excluded.
});
