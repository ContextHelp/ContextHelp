import { defineBackground, detectSeam, registerForGrantedOrigins } from '@exo/cli';
import { createPanel, detectPanelSeam, panel } from '@exo/cli/panel';
import type { RuntimeLike, TabsLike } from '@exo/messaging';
import { permissions } from '@exo/permissions';
import { createIndexedDbAdapter } from '@exo/storage';
import { suggestService } from '../assist/suggest';
import { SuggestWorker } from '../assist/suggest-worker';
import type { Opening, Target } from '../services/navigate';
import { BadgeController, type BadgeAction, type BadgeTab } from '../badge/badge';
import { badgeStatus } from '../badge/state';
import { registerCommands } from '../commands';
import { activeTabId } from '../gestures';
import { createPendingSweep } from '../jobs/pending-sweep';
import { createCaptureJobs } from '../jobs/registry';
import { registerMenus } from '../menus';
import { Omnibox, registerOmnibox, type OmniboxLike } from '../omnibox/omnibox';
import { createCaptureStore, originOf } from '../models/captures';
import { DAY_LIMITS_DATABASE, createDayLimits } from '../models/day-counter';
import { createLookupStore } from '../models/lookups';
import { PageCapturesCache } from '../models/page-captures';
import { activeProfile } from '../models/session';
import { createSittingStore } from '../models/sittings';
import { PanelOpener, registerToolbar, type ActionClicked, type PanelLike } from '../panel';
import { ContentScriptRegistration } from '../permissions/register';
import { serverPattern } from '../origin';
import { pendingRoute, pendingSwitcher } from '../routes/pending';
import { profileFor } from '../server-change';
import { SETTINGS_CHANGED } from '../data/settings-events';
import { SETTINGS_DEFAULTS, SettingsUnavailable, type StoredSettings } from '../models/settings';
import { DEFAULT_INSTANCE_NAME, DEFAULT_SERVER_URL } from '../settings';
import { ApiService, readRules, serverConnection, streamConnection, type ApiServiceDeps } from '../worker/api';
import { CaptureWorker, readCaptureSettings, readHighlightStance, stampedProfile, type TabAccess, type TabInfo } from '../worker/capture';
import { CardGestures } from '../worker/card-gestures';
import { contentClient } from '../worker/content';
import { InboxWorker } from '../worker/inbox';
import { EventRelay } from '../worker/events';
import { Navigator, sidebarSurface, sidebarSwitcher } from '../worker/navigate';
import { EVENT_STREAM_PORT, PREVIEW_PORT, acceptPagePorts } from '../worker/ports';
import { PageCaptureWorker } from '../worker/page-capture';
import { PendingWorker } from '../worker/pending';
import { IngestPreviews, formHolds } from '../worker/preview';
import { EmbeddingKinds, RelatedWorker } from '../worker/related';
import { PAGES_ONLY, contentBus, servePageCapture, servePageServices, serveTokenServices, workerBus } from '../worker/serve';
import { SessionWorker } from '../worker/session';
import { SettingsService, readStanceStyle } from '../worker/settings';
import { capturedBefore, LookupWorker } from '../worker/lookup';
import { KnowledgeWorker } from '../worker/knowledge';
import { ActiveTabBroadcaster, PageWorker, SidepanelWorker, probeUi } from '../worker/page';
import { RevisitWorker } from '../worker/revisit';
import { TabAccessWorker } from '../worker/tab-access';
import { SETTINGS_DATABASE, createSettingsStores, migrateSettings, seedSettings } from '../worker/settings-store';
import { createAutoResend } from '../worker/auto-resend';
import { apiToken } from '../worker/token';

declare const chrome: {
  runtime: RuntimeLike & {
    id: string;
    getURL(path: string): string;
    onConnect: NonNullable<RuntimeLike['onConnect']>;
    onInstalled: { addListener(cb: (details: { reason: string }) => void): void };
  };
  tabs: TabsLike & {
    get(tabId: number): Promise<{ url?: string; title?: string; incognito: boolean; windowId?: number; active?: boolean }>;
    query(q: { active?: boolean; windowId?: number; lastFocusedWindow?: boolean }): Promise<Array<BadgeTab & { windowId?: number }>>;
    onUpdated: {
      addListener(
        fn: (
          tabId: number,
          change: { url?: string; status?: string },
          tab: BadgeTab & { windowId?: number; title?: string; active?: boolean },
        ) => void,
      ): void;
    };
    onActivated: { addListener(fn: (info: { tabId: number }) => void): void };
    onRemoved: { addListener(fn: (tabId: number) => void): void };
  };
  action: BadgeAction & { onClicked: ActionClicked };
  omnibox: OmniboxLike;
  permissions: {
    contains(p: { origins?: string[]; permissions?: string[] }): Promise<boolean>;
    request(p: { origins?: string[]; permissions?: string[] }): Promise<boolean>;
    onAdded: { addListener(fn: () => void): void };
  };
};

// Service worker: panel behaviour, commands, context menus, the omnibox, the HTTP client,
// capture staging and submit, URL lookups, the known-page badge and
// highlight repaint, and the services extension pages call, the sidebar's
// knowledge and page sections among them (NotSupported where the server has
// no such feature).
/** What a fresh install starts with: the build's server and name, the documented defaults. */
const INSTALL_DEFAULTS: StoredSettings = {
  ...SETTINGS_DEFAULTS,
  domainAllow: [...SETTINGS_DEFAULTS.domainAllow],
  domainDeny: [...SETTINGS_DEFAULTS.domainDeny],
  redactCustom: [...SETTINGS_DEFAULTS.redactCustom],
  instanceName: DEFAULT_INSTANCE_NAME,
  serverUrl: DEFAULT_SERVER_URL,
};

export default defineBackground(() => {
  // The settings live in the extension's own database, which only the
  // extension origin opens: content scripts can write storage.local and
  // storage.sync, never this. A setting that cannot be read fails closed.
  const settingsDb = createIndexedDbAdapter({ database: SETTINGS_DATABASE });
  const settingsSet = createSettingsStores({ adapter: settingsDb });
  const stored = settingsSet.stores;

  // The content script on the http(s) sites the user granted, never on the
  // configured server's origin (re-read on every round; no server or an
  // unreadable one: nowhere). Starts once `scripting` is granted, which a
  // grant event announces; grants added or removed re-run it, a server
  // change refreshes it (onWritten below).
  const registration = new ContentScriptRegistration({
    registrar: (specs, options) => registerForGrantedOrigins(specs, undefined, options),
    available: () => {
      const seam = detectSeam();
      return seam.scripting !== undefined || seam.contentScripts !== undefined;
    },
    serverUrl: async () => {
      const r = await stored.serverUrl.read();
      return r.ok ? r.value : null;
    },
    pattern: serverPattern,
    granted: (pattern) => chrome.permissions.contains({ origins: [pattern] }),
    onError: (id) => console.error('content script: not registered:', id),
  });
  // Fresh install: nothing to read until the settings are seeded (below).
  void registration.start();
  chrome.permissions.onAdded.addListener(() => void registration.start());

  // The token is read only here; extension pages get settings and server
  // calls over these services, and content scripts are refused. One bus
  // carries both services; its event hub admits extension pages only.
  const bus = workerBus(chrome.runtime, chrome.tabs);
  /** Tell extension pages to read the settings again; carries nothing. */
  const settingsChanged = () =>
    void (bus as unknown as { broadcast(type: string, data: object): Promise<void> })
      .broadcast(SETTINGS_CHANGED, {})
      .catch(() => undefined);
  // Seeded on install only: an update or a restart never fills a field
  // that cannot be read.
  // Every start fills the settings this build brings in an existing
  // database (the redaction preset from the earlier on/off switch, never
  // less redaction): queued before any read, so the first drain waits for
  // it. A fresh database is left to install seeding.
  migrateSettings(settingsSet, settingsDb)
    .then((written) => {
      if (written.length > 0) settingsChanged();
    })
    .catch((err: unknown) => console.error('settings: migration:', err instanceof Error ? err.message : String(err)));
  chrome.runtime.onInstalled.addListener(({ reason }) => {
    if (reason !== 'install') return;
    seedSettings(settingsSet, INSTALL_DEFAULTS)
      .then(() => {
        settingsChanged();
        void registration.refresh();
      })
      .catch((err: unknown) => console.error('settings: seeding:', err instanceof Error ? err.message : String(err)));
  });
  // The per-day spend counters, in the worker's own database (ADR-092
  // rule 27): a restart or reload never resets a limit, nor does an update
  // while the database holds the day's counts. Seeded on install, and on
  // the update that brings this database (counts kept by an earlier build
  // are not carried over: today starts at zero); once seeded, never again,
  // unless eviction or a lost `meta` record is followed by an update on
  // the same day, which resets that day's count. The options limit does
  // not reach the counter yet (known gap, follow-up): only the ceiling.
  const dayLimits = createDayLimits({ adapter: createIndexedDbAdapter({ database: DAY_LIMITS_DATABASE }) });
  chrome.runtime.onInstalled.addListener(({ reason }) => {
    if (reason !== 'install' && reason !== 'update') return;
    dayLimits.seed().catch((err: unknown) => console.error('day limits: seeding:', err instanceof Error ? err.message : String(err)));
  });
  askPersistentStorage();

  // Every request about a page passes the domain lists and redaction in
  // the worker, whichever page sent it.
  const apiDeps: ApiServiceDeps = {
    serverUrl: stored.serverUrl,
    token: apiToken,
    rules: {
      domainAllow: stored.domainAllow,
      domainDeny: stored.domainDeny,
      redactPreset: stored.redactPreset,
      redactCustom: stored.redactCustom,
    },
  };
  const api = new ApiService(apiDeps);

  // Captures and their job queue live in IndexedDB, like the day counters,
  // so a restart neither loses nor resets them.
  // Each submit attempt reads server, token and rules afresh.
  // Sittings (page visits in capture mode) beside the captures they group.
  const captureDb = createIndexedDbAdapter({ database: 'ctxt-captures' });
  // Any capture write repaints the badge (queued, failed); a settled job
  // drops its page's lookup so the badge counts it without a reload. Bound
  // once the badge exists below: the drain may write before that.
  const onCaptures = { changed: () => {}, settled: (_url: string) => {} };
  const captures = createCaptureStore({
    adapter: captureDb,
    onChange: () => onCaptures.changed(),
    onSettled: (c) => onCaptures.settled(c.url),
  });
  const sittings = createSittingStore({ adapter: captureDb });
  // The server's event stream is held while an extension page holds the
  // event-stream port; with none, capture.poll asks for sent captures'
  // jobs on an alarm instead (ADR-092 rule 6).
  // An object event drops the lookups it names; the active tabs showing
  // one of those pages get a fresh count.
  const relay = new EventRelay({
    connect: () => streamConnection(apiDeps),
    captures,
    onPages: () => void jobs.syncPoll(),
    onObjectEvent: async (e) => {
      await revisit.onServerEvent(e);
      if ((await lookups.onServerEvent(e)).length > 0) await badge.refresh();
    },
  });
  const jobs = createCaptureJobs({
    adapter: createIndexedDbAdapter({ database: 'ctxt-capture-jobs' }),
    captures,
    limit: dayLimits.counters.captures,
    connect: () => serverConnection(apiDeps),
    pagesConnected: () => relay.pages(),
  });
  jobs.listen();
  // Repair after eviction: a queued capture whose dispatch was lost.
  jobs.drain().catch((err: unknown) => console.error('capture jobs: drain:', err));

  // A tab is ready once host access for its site and `scripting` are held
  // (the side panel asks for both in its click handler; the worker only
  // checks); the registration then puts the content script on that site
  // (never on the server's origin).
  const tabs: TabAccess = new TabAccessWorker({
    tabs: { get: (tabId) => chrome.tabs.get(tabId) },
    pattern: serverPattern,
    permissions: { contains: (p) => chrome.permissions.contains(p) },
    registration,
  });
  // tabs.get needs no permission; the URL is withheld without host access
  // or activeTab, and a capture of a tab whose URL is withheld is refused.
  const tabInfo: TabInfo = {
    get: async (tabId) => {
      const { url, incognito, title } = await chrome.tabs.get(tabId);
      return { url, incognito, ...(title !== undefined ? { title } : {}) };
    },
  };
  const captureSettings = () =>
    readCaptureSettings({
      serverUrl: stored.serverUrl,
      defaultProfile: stored.defaultProfile,
      activeProfile,
      defaultPipeline: stored.defaultPipeline,
      rules: apiDeps.rules,
    });
  // Open-card requests in flight: a card claims its gesture before it
  // opens; once a gesture's fallback ran, its card never opens.
  const cardGestures = new CardGestures();
  const content = contentClient(contentBus(chrome.runtime, chrome.tabs), cardGestures);
  // The ingest preview on a tab the form or a pending page capture holds.
  // A code-host page is dry-run after the same refusals and domain
  // lists as a capture, only to a server on this computer, on the
  // repository root and pipeline only, once per root (IngestPreviews).
  // While a pending page capture holds the tab, its dropped blocks offer
  // include anyway (the pending list knows which capture holds it).
  const previews = new IngestPreviews({
    tabInfo,
    settings: captureSettings,
    content,
    dryRun: async (req) => (await streamConnection(apiDeps)).api.capturePreview(req),
    includeOf: (tabId: number, url: string): Promise<string[] | null> => pending.includeOf(tabId, url),
  });
  // Pending captures of a page visit (capture mode). Their target profile is
  // the worker's rule over the capture settings (the session's pick on the
  // server in effect, else the options default). × and Discard all
  // clear the captures' marks in the sitting's tab. A pending page capture
  // holds its tab's ingest preview until ×, Discard all or Capture N.
  // The embedder kind per server (ADR-092 rule 18), one for every worker:
  // every suggest answer, the related kind probe and every related answer
  // set it; related reads it to decide whether the draft's text goes out;
  // the question before more than 50 items shows it.
  const embeddings = new EmbeddingKinds();
  const pending = new PendingWorker({
    captures,
    sittings,
    jobs,
    tabInfo,
    settings: captureSettings,
    content,
    previews,
    embedding: (origin) => embeddings.get(origin),
  });
  // The 24 h deletion needs no user activity: a sweep on every worker
  // start and on the capture.purge alarm every SWEEP_MINUTES (the alarms
  // permission is already held for capture.poll).
  const sweep = createPendingSweep({ purge: () => pending.purge() });
  sweep.listen();
  void sweep.start();
  // A tab that leaves a page or closes ends its sitting there: its pending
  // captures are kept 24 h. Only the tab id is used; the page is read again
  // by id. Called from the tab listeners below, beside the badge's.
  const leftPage = (tabId: number) =>
    void pending.tabChanged(tabId).catch((err: unknown) => console.error('capture: sitting:', err));
  // URL lookups, cached in IndexedDB. Each lookup reads afresh the
  // server and its token, the profile captures go into (the session's pick
  // on that very server, else the options default), the lookups
  // switch, the domain lists and the tabs grant, and reads them again right
  // before the URL is sent. Pages only; content scripts never
  // reach it. The badge needs the runtime tabs grant, asked for when the
  // user turns lookups on in options; without it nothing is looked up.
  const tabsGrant = permissions.api('tabs');
  // The profile reads use on a server: the session's pick made on it, else
  // the options default (one rule for lookups, search and the page sections).
  // No pick and an unreadable default: refused, never read without a profile.
  const profileOn = async (server: string) => {
    await activeProfile.ready;
    const picked = profileFor(activeProfile.get(), server);
    if (picked !== null) return picked.trim();
    const saved = await stored.defaultProfile.read();
    if (!saved.ok) throw new SettingsUnavailable('defaultProfile');
    return saved.value.trim();
  };
  const lookups = new LookupWorker({
    store: createLookupStore({ adapter: createIndexedDbAdapter({ database: 'ctxt-lookups' }) }),
    context: async () => {
      const [s, conn, enabled] = await Promise.all([
        captureSettings(),
        streamConnection(apiDeps),
        stored.lookupsEnabled.read(),
      ]);
      // Both reads on one server, else no lookup this time (a save in between).
      if (originOf(s.serverUrl) !== originOf(conn.serverUrl)) throw new SettingsUnavailable('serverUrl', true);
      return {
        serverUrl: conn.serverUrl,
        // Unknown while the default profile cannot be read: no lookup then.
        profile: stampedProfile(s),
        // An unreadable switch is off.
        lookupsEnabled: enabled.ok && enabled.value,
        domainAllow: s.rules.domainAllow,
        domainDeny: s.rules.domainDeny,
        api: conn.api,
      };
    },
    tabsGranted: () => tabsGrant.granted(),
  });
  const badge = new BadgeController({
    lookups,
    tabsGranted: () => tabsGrant.granted(),
    status: async () => badgeStatus(await captures.list()),
    action: chrome.action,
    tabs: chrome.tabs,
  });
  onCaptures.changed = () => void badge.statusChanged();
  onCaptures.settled = (url) => {
    void lookups
      .invalidate(url)
      .then(() => badge.pageChanged(url))
      .catch((err: unknown) => console.warn('badge: settled page:', (err as Error)?.name ?? 'error'));
  };
  // Painted on every start: the dash while lookups are off, queued or failed captures.
  void badge.start();
  // Revisit: a loaded page's highlight captures, fetched through
  // the same lookup gate and kept in memory 10 minutes (they carry notes
  // and stances, which stay off disk), handed to the tab to paint. Only a
  // tab the content script runs on can paint (the registration below);
  // for any other no lookup is sent.
  const revisit = new RevisitWorker({
    lookups,
    cache: new PageCapturesCache(),
    content,
    tabs: chrome.tabs,
    painterIn: async (tabId) => {
      const { url } = await chrome.tabs.get(tabId);
      return url !== undefined && registration.runsOn(url);
    },
  });
  // Answers are kept only while lookups are in effect: on start expired
  // ones go, or all of them when lookups are off or the grant is gone.
  // Lookups switched, a domain list changed or the tabs grant lost: every
  // answer goes and every badge is cleared; the active tabs are looked up
  // again while lookups are in effect. A new profile, from options or a
  // session pick, refetches them.
  const forgetLookups = async () => {
    await lookups.forget();
    await Promise.all([badge.refresh(), revisit.refresh()]);
  };
  void lookups.sweep().catch((err: unknown) => console.warn('lookups: sweep:', (err as Error)?.name ?? 'error'));
  // Settings are written only by the settings service (onWritten below);
  // the session pick is the one store watched here.
  activeProfile.subscribe(() => void badge.refresh());
  tabsGrant.granted$.subscribe((held) => {
    if (!held) void forgetLookups();
  });

  // Knowledge reads with the token; search reads the profile here, never
  // from the page.
  const knowledge = new KnowledgeWorker({ connect: () => streamConnection(apiDeps), profile: profileOn });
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
    highlightStance: () => readHighlightStance(stored.defaultHighlightStance),
    stanceStyle: () => readStanceStyle(settingsSet.stanceStyle),
    // The sidebar's source for its note hint.
    isOwner: () => api.isOwner(),
    // The in-page card's "captured before": the page lookup's gate and
    // cache (nothing while lookups are off), its earliest object date.
    capturedBefore: (url) => capturedBefore(lookups, url),
    sittingFor: (url, tabId) => pending.sittingFor(url, tabId),
    staged: (c, tabId) => pending.staged(c, tabId),
    purge: () => pending.purge(),
    // Include anyway adds to the pending page capture holding the tab's preview.
    heldPage: (tabId, url) => pending.heldPage(tabId, url),
    embedding: (origin) => embeddings.get(origin),
  });
  // With "Review queued captures after a server change" off, captures held
  // for an earlier server are resent to the one saved now; tried after any
  // capture write and after the server or the setting changes.
  const autoResend = createAutoResend({ reviewQueued: stored.reviewQueued, captures, resend: (id) => capture.resend(id) });
  const runAutoResend = () =>
    void autoResend.run().catch((err: unknown) => console.warn('captures: auto resend:', (err as Error)?.name ?? 'error'));
  onCaptures.changed = () => {
    void badge.statusChanged();
    runAutoResend();
  };
  // Note to inbox: the source is the tab the panel shows, read here by id.
  // Its URL is withheld without host access or activeTab, and a note from a
  // tab whose URL is withheld is refused.
  const inbox = new InboxWorker({ captures, jobs, tabInfo, settings: captureSettings });

  // One panel path for both browsers: Exo maps it to Chrome's side panel
  // and Firefox's sidebar. Listeners register on every start; the menus
  // themselves only on install and update. Every gesture opens a view
  // through navigate(): the sidebar on the route today; a full-tab page
  // claims targets with navigator.register later.
  //
  // Where gestures open ctxt (src/panel.ts): the "Open ctxt in" setting,
  // held in memory so nothing is read before the open. Exo's live `panel.open` drops its options, so opens go through a
  // panel built per call; the fallback is reported by the opener, not
  // twice. The toolbar keeps one shared panel: Firefox's click listener
  // must be the same one to remove.
  const livePanel: PanelLike = {
    open: (target, options) => createPanel({ ...detectPanelSeam(), onWarn: () => undefined }).open(target, options),
    openOnActionClick: (enabled) => panel.openOnActionClick(enabled),
  };
  const opener = new PanelOpener(livePanel);
  registerToolbar(livePanel, opener, chrome.action.onClicked);
  // A choice that cannot be read, or fails the check, opens the default.
  const readOpenIn = async () => {
    const r = await stored.openIn.read();
    return r.ok ? r.value : SETTINGS_DEFAULTS.openIn;
  };
  void (async () => {
    opener.load({ openIn: await readOpenIn() });
  })().catch((err: unknown) => {
    console.error('panel: where ctxt opens:', err instanceof Error ? err.message : String(err));
    if (!opener.known) opener.load({});
  });
  const navigator = new Navigator(sidebarSurface(opener, pendingRoute));
  const gestures = {
    navigate: (t: Target, at?: Opening) => navigator.navigate(t, at),
    capture,
    activeTabId,
    card: { open: (tabId: number) => content.openCard(tabId) },
  };
  registerCommands({ ...gestures, openSwitcher: sidebarSwitcher(opener, pendingSwitcher) });
  registerMenus(gestures);

  // A new token resends the captures parked as unauthorized, same keys. A
  // new server or token: an open stream starts over on what is saved now
  // (changing the server clears the token, rule 7).
  const settings = new SettingsService(
    { settings: settingsSet, token: apiToken, activeProfile },
    {
      connect: () => api.connect(),
      serverAccess: async (url) => {
        const pattern = serverPattern(url);
        return pattern !== null && chrome.permissions.contains({ origins: [pattern] });
      },
      onTokenSaved: () => jobs.requeueUnauthorized(),
      onServerChanged: () => relay.restart(),
      onChanged: settingsChanged,
      onWritten: (written) => {
        // A new server: the lookups cache is deleted, the server is probed
        // again before any URL goes to it, and its badges start empty.
        // The content script leaves the new server's pages and may run on
        // the old one's, if granted.
        if (written.has('serverUrl')) {
          void registration.refresh();
          void lookups.serverChanged().then(() => Promise.all([badge.refresh(), revisit.refresh()]));
        }
        else if (['lookupsEnabled', 'domainAllow', 'domainDeny'].some((f) => written.has(f as keyof StoredSettings)))
          void forgetLookups();
        else if (written.has('defaultProfile')) void badge.refresh();
        if (written.has('openIn')) void readOpenIn().then((openIn) => opener.load({ openIn }));
        if (written.has('serverUrl')) autoResend.serverChanged();
        if (written.has('serverUrl') || written.has('reviewQueued')) runAutoResend();
      },
    },
  );
  serveTokenServices(bus, { settings, api });
  // The sidebar's active profile: session area, worker only, bound
  // to the server it was picked on.
  const session = new SessionWorker({ activeProfile, defaultProfile: stored.defaultProfile, serverUrl: stored.serverUrl });
  // The page sections read the window's active tab here and ask about it
  // only through the lookup gate.
  const page = new PageWorker({
    tabs: chrome.tabs,
    lookups,
    knowledge,
    uiProbe: async () => probeUi((await streamConnection(apiDeps)).serverUrl, (input, init) => fetch(input, init)),
    // The page's highlights for the panel: revisit's read, same gate and
    // cache; nothing goes to the tab.
    revisit,
  });
  // Related and seen-before for the sidebar's draft: lookups rules,
  // and the draft only to an embedder known not to be hosted.
  const related = new RelatedWorker({
    connect: async () => {
      const { serverUrl: url, api: client } = await streamConnection(apiDeps);
      return { serverUrl: url, api: client, rules: await readRules(apiDeps.rules) };
    },
    // An unreadable switch is off.
    lookupsEnabled: async () => {
      const r = await stored.lookupsEnabled.read();
      return r.ok && r.value;
    },
    tabInfo: {
      get: async (tabId) => {
        const { url, incognito, title } = await chrome.tabs.get(tabId);
        return { url, incognito, title };
      },
    },
    embeddings,
    profile: profileOn,
  });
  const sidepanel = new SidepanelWorker(navigator);
  servePageServices(bus, {
    capture,
    related,
    lookup: lookups,
    knowledge,
    navigate: navigator,
    inbox,
    session,
    pending,
    page,
    sidepanel,
  });
  // The `ctxt` address bar keyword: suggestions through the lookup
  // gate (lookups on, a local server that confirmed it keeps no search
  // history, history=false), so a typed prefix is never recorded; Enter
  // opens the sidebar on the results through navigate(). The focused
  // window is read while the user types: its id, and whether it is
  // private; a private or unknown window sends nothing.
  registerOmnibox(
    chrome.omnibox,
    new Omnibox({
      suggest: async (q, limit) => {
        const r = await lookups.search(q, limit);
        return r.blocked ? null : r.items;
      },
      navigate: (t, at) => navigator.navigate(t, at),
      sidepanel,
      currentWindow: async () => {
        const [tab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
        return tab ? { windowId: tab.windowId, incognito: tab.incognito } : undefined;
      },
    }),
  );
  // Suggested chips and #/@ completion for the sidebar's form:
  // extension pages only. Each request names the form's tab; the worker
  // reads its URL and title and applies the domain lists, the lookups
  // opt-in for a non-loopback server and pre-submit redaction.
  suggestService.serve(
    new SuggestWorker({
      connect: () => streamConnection(apiDeps),
      rules: () => readRules(apiDeps.rules),
      // An unreadable switch is off.
      lookupsEnabled: async () => {
        const r = await stored.lookupsEnabled.read();
        return r.ok && r.value;
      },
      tab: async (tabId) => {
        const { url, title, incognito } = await chrome.tabs.get(tabId);
        return { url, title, incognito };
      },
      embeddings,
      // The profile is the worker's rule, never the page's.
      profile: profileOn,
    }),
    { bus, allow: PAGES_ONLY },
  );
  // One listener per tab event: the page visit's sitting, the badge,
  // pages read their page again, and revisit.
  const activeTab = new ActiveTabBroadcaster({ bus, tabs: chrome.tabs });
  chrome.tabs.onUpdated.addListener((tabId, change, tab) => {
    if (change.url !== undefined || change.status === 'loading') leftPage(tabId);
    badge.onUpdated(tabId, change, tab);
    void activeTab.onUpdated(tabId, change, tab);
    void revisit.onUpdated(tabId, change, tab);
  });
  chrome.tabs.onActivated.addListener((info) => {
    badge.onActivated(info);
    void activeTab.onActivated(info);
  });
  chrome.tabs.onRemoved.addListener((tabId) => {
    leftPage(tabId);
    badge.onRemoved(tabId);
    revisit.onRemoved(tabId);
  });
  // The one service content scripts reach: the in-page card reads its
  // defaults and stages a selection of its own tab, nothing else.
  servePageCapture(bus, new PageCaptureWorker(capture, cardGestures, pending));

  // The server's event stream reaches pages over this port, from extension
  // pages only; any other opener is disconnected before the relay sees it.
  acceptPagePorts(chrome.runtime, EVENT_STREAM_PORT, (port) => relay.attach(port));
  // The side panel holds the ingest preview over a port of its own; the
  // holds go with it when it closes.
  acceptPagePorts(chrome.runtime, PREVIEW_PORT, formHolds(previews));
  // A new token, through the settings service or not: the stream starts
  // over, and the highlights go (they are the caller's view of the store:
  // another token may see others).
  apiToken.subscribe(() => {
    relay.restart();
    void revisit.forget();
  });
  // After eviction or a restart: the poll matches the captures sent now.
  void jobs.syncPoll();

});

/**
 * Ask the browser to keep the extension's storage under pressure; the
 * answer is logged, nothing depends on it.
 */
function askPersistentStorage(): void {
  const storage = (globalThis as { navigator?: { storage?: { persist?: () => Promise<boolean> } } }).navigator?.storage;
  if (typeof storage?.persist !== 'function') return;
  storage
    .persist()
    .then((granted) => console.info('settings: persistent storage', granted ? 'granted' : 'not granted'))
    .catch(() => undefined);
}
