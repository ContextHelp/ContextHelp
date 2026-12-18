/**
 * @jest-environment node
 */
/**
 * The worker as the browser starts it, on Chrome and on Firefox: the real
 * entrypoint over a fake `chrome`. Menus are created once per install,
 * commands and menu clicks open the panel inside the gesture and route
 * captures to the capture service, and the skeleton services answer
 * extension pages only.
 */
import { SenderNotAllowed, defineMessages } from '@exo/messaging';
import type { PlatformSenderLike } from '@exo/messaging';
import type { MessageBus, StorageAdapter } from '@exo/types';
import { createMemoryStorageAdapter } from '@exo/testing';
import { PENDING_SWEEP, SWEEP_MINUTES } from '../jobs/pending-sweep';
import { createCaptureStore } from '../models/captures';
import { createLookupStore } from '../models/lookups';
import { SITTING_RETENTION_MS, createSittingStore } from '../models/sittings';
import { MENUS } from '../menus';
import { LOOKUPS_OFF_TEXT } from '../badge/state';
import { BADGE_DEBOUNCE_MS } from '../badge/badge';
import { CAPTURE_POLL } from '../jobs/job-poll';
import { scheduleAlarmName } from '@exo/jobs';
import {
  captureService,
  knowledgeService,
  lookupService,
  navigateService,
  type CaptureRequest,
} from '../services/contracts';
import { pageService, sidepanelService } from '../services/page';
import { BASE, EXT_ID, Event, FIREFOX_BASE, fakeChrome, startInstalledWorker, startWorker, stopWorker } from './testing/fake-chrome';
import { lookupsOnDisk } from './testing/lookups-on-disk';
import { controllableAdapter } from './testing/storage';
import { settingsService } from '../services/settings';
import type { SettingsPatch } from './settings';

const mockTarget = { browser: 'chrome', manifestVersion: 3 };
jest.mock('@exo/cli/env', () => ({
  target: mockTarget,
  mode: 'development',
  env: { EXO_PUBLIC_CTXT_SERVER_URL: 'http://localhost:8080' },
}));

// No IndexedDB on Node: captures, jobs and lookups go to memory, one
// adapter per database, kept across a worker restart.
const mockDatabases = new Map<string, StorageAdapter>();
jest.mock('@exo/storage', () => {
  const actual = jest.requireActual<typeof import('@exo/storage')>('@exo/storage');
  const { createMemoryStorageAdapter } = jest.requireActual<typeof import('@exo/testing')>('@exo/testing');
  return {
    ...actual,
    // One store per database name, kept across worker starts within a test.
    createIndexedDbAdapter: ({ database }: { database: string }) => {
      if (!mockDatabases.has(database)) mockDatabases.set(database, createMemoryStorageAdapter());
      return mockDatabases.get(database)!;
    },
  };
});

// Observe the capture service the worker serves and routes gestures to.
const mockRequests: CaptureRequest[] = [];
jest.mock('./capture', () => {
  const actual = jest.requireActual<typeof import('./capture')>('./capture');
  class RecordingCapture extends actual.CaptureWorker {
    override request(input: CaptureRequest) {
      mockRequests.push(input);
      return super.request(input);
    }
  }
  return { ...actual, CaptureWorker: RecordingCapture };
});

type Fake = ReturnType<typeof fakeChrome>;

const SIDE_PANEL: PlatformSenderLike = { id: EXT_ID, url: `${BASE}/sidepanel.html`, origin: BASE };
const pageBus = (fake: Fake, sender: PlatformSenderLike, context: 'sidepanel' | 'content-script') =>
  defineMessages({
    context,
    runtime: fake.from(sender),
    streams: false,
    defaultTimeoutMs: 500,
    defaultMaxReplays: 0,
  }) as unknown as MessageBus;
/** Settings change only through the worker's settings service, as options saves them. */
const saveSettings = (fake: Fake, patch: SettingsPatch) =>
  settingsService.get({ bus: pageBus(fake, SIDE_PANEL, 'sidepanel'), timeoutMs: 500 }).update(patch);
const flush = () => new Promise((r) => setTimeout(r, 0));

function chromeWorld() {
  const f = fakeChrome();
  (globalThis as { chrome?: unknown }).chrome = f.chrome;
  return f;
}

/** Firefox: no sidePanel; the sidebar and the toolbar action instead. */
function firefoxWorld() {
  const f = fakeChrome(FIREFOX_BASE);
  const { sidePanel: _, ...rest } = f.chrome;
  const ns = {
    ...rest,
    sidebarAction: { open: jest.fn(async () => undefined), close: jest.fn(async () => undefined), toggle: jest.fn(async () => undefined) },
    action: { ...f.chrome.action, onClicked: new Event() },
  };
  const g = globalThis as { chrome?: unknown; browser?: unknown };
  g.chrome = ns;
  g.browser = ns;
  return { ...f, ns };
}

beforeEach(() => {
  mockDatabases.clear();
  mockRequests.length = 0;
  mockTarget.browser = 'chrome';
});

afterEach(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
  delete (globalThis as { browser?: unknown }).browser;
});

describe('omnibox', () => {
  const TYPED = 'acme layoffs';
  let fetchSpy: jest.Mock;
  /** Every request with the typed text: method, path and history parameter. */
  const typedRequests = () =>
    fetchSpy.mock.calls
      .map(([u]) => new URL(String(u)))
      .filter((u) => u.searchParams.get('q') === TYPED)
      .map((u) => ({ path: u.pathname, history: u.searchParams.get('history') }));
  /** A local server answering searches; `historyOff` sends `X-Search-History: off`. */
  const serve = (historyOff = true) => {
    fetchSpy = jest.fn(
      async () =>
        new Response(JSON.stringify({ data: [{ id: 'o1', type: 'article', summaries: ['Acme'] }], total: 1 }), {
          status: 200,
          headers: { 'Content-Type': 'application/json', ...(historyOff ? { 'X-Search-History': 'off' } : {}) },
        }),
    );
    (globalThis as { fetch?: unknown }).fetch = fetchSpy;
  };
  afterEach(() => {
    delete (globalThis as { fetch?: unknown }).fetch;
  });

  /** Type `TYPED` and wait out the debounce; resolves the rows suggested. */
  const type = async (omnibox: Fake['chrome']['omnibox']) => {
    const suggest = jest.fn();
    omnibox.onInputChanged.fire(TYPED, suggest);
    await new Promise((r) => setTimeout(r, 300));
    await flush();
    await flush();
    return suggest;
  };

  it('Chrome: Enter opens the side panel on the focused window, inside the event, on the search', async () => {
    serve();
    const fake = chromeWorld();
    fake.chrome.tabs.query.mockResolvedValue([{ id: 11, windowId: 4, incognito: false }]);
    await startWorker();
    fake.chrome.omnibox.onInputStarted.fire();
    await flush();
    fake.chrome.omnibox.onInputEntered.fire(' rust book ', 'currentTab');
    expect(fake.chrome.sidePanel.open).toHaveBeenCalledWith({ windowId: 4 });
    await flush();
    await flush();
    expect(fake.chrome.storage.session.data.get('state:sidebarRoute')).toEqual({ v: { path: '/browse?q=rust%20book', windowId: 4 } });
    expect(fake.chrome.storage.local.data.has('state:sidebarRoute')).toBe(false);
  });

  it('Firefox: Enter opens the sidebar inside the event', async () => {
    serve();
    const ff = firefoxWorld();
    mockTarget.browser = 'firefox';
    ff.ns.tabs.query.mockResolvedValue([{ id: 11, windowId: 4, incognito: false }]);
    await startWorker();
    ff.ns.omnibox.onInputStarted.fire();
    await flush();
    ff.ns.omnibox.onInputEntered.fire('rust', 'currentTab');
    expect(ff.ns.sidebarAction.open).toHaveBeenCalledTimes(1);
  });

  it('suggests nothing and sends nothing for blank input', async () => {
    serve();
    const fake = chromeWorld();
    await startWorker();
    const suggest = jest.fn();
    fake.chrome.omnibox.onInputChanged.fire('   ', suggest);
    expect(suggest).toHaveBeenCalledWith([]);
  });

  it('suggestions go through the lookup gate: probe confirmed, then history=false; never a recorded search', async () => {
    serve();
    const fake = chromeWorld();
    fake.chrome.tabs.query.mockResolvedValue([{ id: 11, windowId: 4, incognito: false }]);
    await startInstalledWorker(fake.chrome);
    await saveSettings(fake, { lookupsEnabled: true });
    await flush();
    const suggest = await type(fake.chrome.omnibox);
    expect(suggest).toHaveBeenCalledWith([{ content: 'o1', description: 'Acme' }]);
    const q = fetchSpy.mock.calls.map(([u]) => new URL(String(u)).searchParams.get('q'));
    expect(q[0]).toMatch(/^source=="ctxt-history-probe:/);
    expect(typedRequests()).toEqual([{ path: '/api/v1/search', history: 'false' }]);
  });

  it.each<[string, boolean, boolean]>([
    ['lookups off (the default)', false, true],
    ['a server that does not confirm it keeps no history', true, false],
  ])('input changes reach no recorded search: %s', async (_, lookupsOn, historyOff) => {
    serve(historyOff);
    const fake = chromeWorld();
    fake.chrome.tabs.query.mockResolvedValue([{ id: 11, windowId: 4, incognito: false }]);
    await startInstalledWorker(fake.chrome);
    if (lookupsOn) await saveSettings(fake, { lookupsEnabled: true });
    await flush();
    const suggest = await type(fake.chrome.omnibox);
    expect(suggest).toHaveBeenCalledWith([]);
    expect(typedRequests()).toEqual([]);
  });

  it.each<[string, () => Promise<Array<{ id?: number; windowId?: number; incognito?: boolean }>>]>([
    ['private', async () => [{ id: 11, windowId: 4, incognito: true }]],
    ['unknown: no incognito field', async () => [{ id: 11, windowId: 4 }]],
    ['unknown: no focused tab', async () => []],
    ['unknown: the read failed', async () => Promise.reject(new Error('no window'))],
  ])('%s window: no search and no navigation, typing or on Enter', async (_, query) => {
    serve();
    const fake = chromeWorld();
    await startInstalledWorker(fake.chrome);
    await saveSettings(fake, { lookupsEnabled: true });
    await flush();
    fetchSpy.mockClear();
    // Set after start: the badge reads the active tabs on start too.
    fake.chrome.tabs.query.mockImplementation(query);
    fake.chrome.omnibox.onInputStarted.fire();
    const suggest = await type(fake.chrome.omnibox);
    fake.chrome.omnibox.onInputEntered.fire(TYPED, 'currentTab');
    await flush();
    expect(suggest).toHaveBeenCalledWith([]);
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(fake.chrome.sidePanel.open).not.toHaveBeenCalled();
    expect(fake.chrome.storage.session.data.has('state:sidebarRoute')).toBe(false);
  });

  it('a keystroke and Enter before the window read is in: nothing is searched or opened', async () => {
    serve();
    const fake = chromeWorld();
    let answer!: (tabs: Array<{ id?: number; windowId?: number; incognito?: boolean }>) => void;
    await startInstalledWorker(fake.chrome);
    await saveSettings(fake, { lookupsEnabled: true });
    await flush();
    fetchSpy.mockClear();
    fake.chrome.tabs.query.mockImplementation(() => new Promise((r) => (answer = r)));
    const suggest = jest.fn();
    fake.chrome.omnibox.onInputChanged.fire(TYPED, suggest);
    fake.chrome.omnibox.onInputEntered.fire(TYPED, 'currentTab');
    await new Promise((r) => setTimeout(r, 300));
    answer([{ id: 11, windowId: 4, incognito: true }]);
    await flush();
    await flush();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(fake.chrome.sidePanel.open).not.toHaveBeenCalled();
    expect(fake.chrome.storage.session.data.has('state:sidebarRoute')).toBe(false);
  });
});

describe('worker skeleton on Chrome', () => {
  let fake: Fake;
  beforeEach(async () => {
    fake = chromeWorld();
    fake.chrome.tabs.query.mockResolvedValue([{ id: 11 }]);
    await startWorker();
  });

  it('makes the toolbar click open the side panel on every start', () => {
    expect(fake.chrome.sidePanel.setPanelBehavior).toHaveBeenCalledWith({ openPanelOnActionClick: true });
  });

  it('creates the menus once per install, not on start', async () => {
    expect(fake.chrome.contextMenus.create).not.toHaveBeenCalled();
    fake.chrome.runtime.onInstalled.fire({ reason: 'install' });
    await flush();
    expect(fake.chrome.contextMenus.removeAll).toHaveBeenCalledTimes(1);
    expect(fake.chrome.contextMenus.create.mock.calls.map(([m]) => (m as { id: string }).id)).toEqual(
      MENUS.map((m) => m.id),
    );
  });

  it("routes the clip-page command to the capture service with the tab's id", async () => {
    fake.chrome.commands.onCommand.fire('clip-page', { id: 5, windowId: 2 });
    expect(fake.chrome.sidePanel.open).toHaveBeenCalledWith({ windowId: 2 });
    await flush();
    expect(mockRequests).toEqual([{ kind: 'page', tabId: 5, meta: {} }]);
  });

  it('routes a command without a tab to the active tab', async () => {
    fake.chrome.commands.onCommand.fire('clip-page', undefined);
    await flush();
    expect(fake.chrome.tabs.query).toHaveBeenCalledWith({ active: true, lastFocusedWindow: true });
    expect(mockRequests).toEqual([{ kind: 'page', tabId: 11, meta: {} }]);
  });

  it('opens the side panel on the clicked tab from the open-panel menu, inside the click', () => {
    fake.chrome.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 2 });
    expect(fake.chrome.sidePanel.open).toHaveBeenCalledWith({ tabId: 6, windowId: 2 });
  });

  it('hands the route to the sidebar in session storage, never local', async () => {
    fake.chrome.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 2 });
    await flush();
    await flush();
    expect(fake.chrome.storage.session.data.get('state:sidebarRoute')).toEqual({ v: { path: '/', windowId: 2 } });
    expect(fake.chrome.storage.local.data.has('state:sidebarRoute')).toBe(false);
  });

  it('switch-profile opens the panel inside the command and asks it, in session storage, for the profile list', async () => {
    fake.chrome.commands.onCommand.fire('switch-profile', { id: 5, windowId: 2 });
    expect(fake.chrome.sidePanel.open).toHaveBeenCalledWith({ windowId: 2 });
    await flush();
    await flush();
    expect(fake.chrome.storage.session.data.get('state:sidebarSwitcher')).toMatchObject({ v: { windowId: 2 } });
    expect(fake.chrome.storage.local.data.has('state:sidebarSwitcher')).toBe(false);
    expect(fake.chrome.storage.session.data.has('state:sidebarRoute')).toBe(false);
    expect(mockRequests).toEqual([]);
  });
});

describe('worker skeleton on Firefox', () => {
  let ff: ReturnType<typeof firefoxWorld>;
  beforeEach(async () => {
    mockTarget.browser = 'firefox';
    ff = firefoxWorld();
    await startWorker();
  });

  it('makes the toolbar click toggle the sidebar', async () => {
    await flush();
    (ff.ns.action.onClicked as Event<(tab: object) => void>).fire({ id: 6, windowId: 4 });
    expect(ff.ns.sidebarAction.toggle).toHaveBeenCalledTimes(1);
    expect(ff.ns.windows.create).not.toHaveBeenCalled();
  });

  it('opens the sidebar from the open-panel menu, inside the click, and hands it the route', async () => {
    ff.ns.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 4 });
    expect(ff.ns.sidebarAction.open).toHaveBeenCalledTimes(1);
    await flush();
    await flush();
    expect(ff.storage.session.data.get('state:sidebarRoute')).toEqual({ v: { path: '/', windowId: 4 } });
  });

  it('opens the sidebar and routes clip-selection to the capture service', async () => {
    ff.ns.commands.onCommand.fire('clip-selection', { id: 5 });
    expect(ff.ns.sidebarAction.open).toHaveBeenCalledTimes(1);
    await flush();
    expect(mockRequests).toEqual([{ kind: 'selection', tabId: 5, meta: {} }]);
  });

  it('creates the same menus on install', async () => {
    ff.ns.runtime.onInstalled.fire({ reason: 'install' });
    await flush();
    expect(ff.ns.contextMenus.create).toHaveBeenCalledTimes(MENUS.length);
  });
});

describe('where ctxt opens: the "Open ctxt in" setting', () => {
  const POPUP = expect.objectContaining({ url: `${BASE}/sidepanel.html`, type: 'popup', width: 400 });
  /** A worker context with navigator.brave, as Brave may expose it. */
  function withBraveApi(answer: boolean) {
    const nav = globalThis.navigator as { brave?: unknown };
    Object.defineProperty(globalThis.navigator, 'brave', {
      configurable: true,
      value: { isBrave: () => Promise.resolve(answer) },
    });
    return () => void delete nav.brave;
  }
  const settle = async () => {
    for (let i = 0; i < 20; i++) await flush();
  };

  it('chrome, defaults: the native side panel, the toolbar opens it natively', async () => {
    const fake = chromeWorld();
    await startInstalledWorker(fake.chrome);
    await settle();
    expect(fake.chrome.sidePanel.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: true });
    fake.chrome.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 2 });
    expect(fake.chrome.sidePanel.open).toHaveBeenCalledWith({ tabId: 6, windowId: 2 });
    expect(fake.chrome.windows.create).not.toHaveBeenCalled();
  });

  it('window saved in options: the toolbar behaviour goes off and every gesture opens the window', async () => {
    const fake = chromeWorld();
    await startInstalledWorker(fake.chrome);
    await saveSettings(fake, { openIn: 'window' });
    await settle();
    expect(fake.chrome.sidePanel.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: false });
    fake.chrome.action.onClicked.fire({ id: 6, windowId: 2 });
    expect(fake.chrome.windows.create).toHaveBeenCalledWith(POPUP);
    fake.chrome.commands.onCommand.fire('clip-page', { id: 5, windowId: 2 });
    expect(fake.chrome.windows.create).toHaveBeenCalledTimes(2);
    expect(fake.chrome.sidePanel.open).not.toHaveBeenCalled();
  });

  it('the choice survives a worker restart: read at start, before any page opens', async () => {
    const fake = chromeWorld();
    await startInstalledWorker(fake.chrome);
    await saveSettings(fake, { openIn: 'window' });
    stopWorker(fake.chrome);
    fake.chrome.sidePanel.setPanelBehavior.mockClear();
    await startWorker();
    await settle();
    expect(fake.chrome.sidePanel.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: false });
    fake.chrome.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 2 });
    expect(fake.chrome.windows.create).toHaveBeenCalledWith(POPUP);
  });

  it('in Brave (the worker has navigator.brave): the side panel too, from the first gesture', async () => {
    const restore = withBraveApi(true);
    try {
      const fake = chromeWorld();
      // The settings database answers nothing yet: the gesture comes first.
      const held = controllableAdapter();
      let release!: () => void;
      held.ctl.holdGet = new Promise<void>((r) => (release = r));
      mockDatabases.set('ctxt-settings', held.adapter);
      await startWorker();
      fake.chrome.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 2 });
      expect(fake.chrome.sidePanel.open).toHaveBeenCalledTimes(1);
      expect(fake.chrome.windows.create).not.toHaveBeenCalled();
      held.ctl.holdGet = null;
      release();
      await settle();
      expect(fake.chrome.sidePanel.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: true });
    } finally {
      restore();
    }
  });

  it('a stored automatic choice from an older build: the side panel', async () => {
    const fake = chromeWorld();
    await startInstalledWorker(fake.chrome);
    await saveSettings(fake, { openIn: 'window' });
    stopWorker(fake.chrome);
    await mockDatabases.get('ctxt-settings')!.set('state:openIn', 'auto');
    fake.chrome.sidePanel.setPanelBehavior.mockClear();
    await startWorker();
    await settle();
    expect(fake.chrome.sidePanel.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: true });
    fake.chrome.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 2 });
    expect(fake.chrome.sidePanel.open).toHaveBeenCalledTimes(1);
    expect(fake.chrome.windows.create).not.toHaveBeenCalled();
  });

  it('the native panel rejecting: the window opens instead and the cause is logged', async () => {
    const warn = jest.spyOn(console, 'warn').mockImplementation(() => {});
    try {
      const fake = chromeWorld();
      await startInstalledWorker(fake.chrome);
      const cause = new Error('sidePanel.open() may only be called in response to a user gesture.');
      fake.chrome.sidePanel.open.mockRejectedValueOnce(cause);
      fake.chrome.contextMenus.onClicked.fire({ menuItemId: 'open-panel' }, { id: 6, windowId: 2 });
      await settle();
      expect(fake.chrome.windows.create).toHaveBeenCalledWith(POPUP);
      expect(warn).toHaveBeenCalledWith('panel: the side panel did not open; opened a window instead:', cause);
      // Once: Exo's own warning is not repeated.
      const panelWarnings = warn.mock.calls.filter(([m]) => /panel/i.test(String(m)));
      expect(panelWarnings).toHaveLength(1);
    } finally {
      warn.mockRestore();
    }
  });
});

describe('worker skeleton services', () => {
  let fake: Fake;
  beforeEach(async () => {
    fake = chromeWorld();
    await startInstalledWorker(fake.chrome);
  });

  const CONTENT_SCRIPT: PlatformSenderLike = {
    id: EXT_ID,
    tab: { id: 3 },
    url: 'https://example.com/a',
    origin: 'https://example.com',
    frameId: 0,
  };
  const bus = (sender: PlatformSenderLike, context: 'sidepanel' | 'content-script') => pageBus(fake, sender, context);
  const opts = (sender: PlatformSenderLike, context: 'sidepanel' | 'content-script') => ({
    bus: bus(sender, context),
    timeoutMs: 500,
  });

  const save = (patch: SettingsPatch) => saveSettings(fake, patch);

  it('serves captures to the side panel: the site and scripting are checked, never asked for; not held, only the site is kept', async () => {
    const capture = captureService.get(opts(SIDE_PANEL, 'sidepanel'));
    const { captureId } = await capture.request({ kind: 'page', tabId: 3, meta: {} });
    expect(fake.chrome.permissions.contains).toHaveBeenCalledWith({ permissions: ['scripting'], origins: ['https://example.com/*'] });
    // The side panel asks, in its click handler; the worker never prompts.
    expect(fake.chrome.permissions.request).not.toHaveBeenCalled();
    const [rejected] = await capture.list();
    expect(rejected).toMatchObject({ id: captureId, state: 'rejected', url: 'https://example.com' });
    expect(fake.chrome.tabs.sendMessage).not.toHaveBeenCalled();
    await expect(capture.submit([])).resolves.toBeUndefined();
  });

  it('granted, but the browser exposes no registration API: no capture, nothing staged', async () => {
    fake.chrome.permissions.contains.mockImplementation(async (p) => (p.permissions ?? []).includes('scripting'));
    const capture = captureService.get(opts(SIDE_PANEL, 'sidepanel'));
    await expect(capture.request({ kind: 'page', tabId: 3, meta: {} })).rejects.toMatchObject({
      name: 'NotImplemented',
    });
    expect(fake.chrome.tabs.sendMessage).not.toHaveBeenCalled();
    await expect(capture.list()).resolves.toEqual([]);
  });

  it("reads the tab's facts from the browser: an incognito tab is refused before it is touched", async () => {
    fake.chrome.tabs.get.mockResolvedValueOnce({ id: 3, url: 'https://example.com/a', incognito: true });
    const capture = captureService.get(opts(SIDE_PANEL, 'sidepanel'));
    await expect(capture.request({ kind: 'page', tabId: 3, meta: {} })).rejects.toMatchObject({
      name: 'CaptureRefused',
    });
    expect(fake.chrome.tabs.get).toHaveBeenCalledWith(3);
    expect(fake.chrome.tabs.sendMessage).not.toHaveBeenCalled();
    await expect(capture.list()).resolves.toEqual([]);
  });

  it('answers lookups for the side panel: off by default, so nothing is sent', async () => {
    const fetchSpy = jest.fn();
    (globalThis as { fetch?: unknown }).fetch = fetchSpy;
    try {
      const lookup = lookupService.get(opts(SIDE_PANEL, 'sidepanel'));
      await expect(lookup.forUrl('https://example.com/')).resolves.toBeNull();
      await expect(lookup.status()).resolves.toBe('off');
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      delete (globalThis as { fetch?: unknown }).fetch;
    }
  });

  it('watches tab loads and activation for the badge; turning lookups off puts the dash on every badge', async () => {
    expect(fake.chrome.tabs.onUpdated.fns.size).toBe(1);
    expect(fake.chrome.tabs.onActivated.fns.size).toBe(1);
    expect(fake.chrome.tabs.onRemoved.fns.size).toBe(1);

    fake.chrome.tabs.query.mockResolvedValue([{ id: 4 }, { id: 9 }]);
    fake.chrome.permissions.contains.mockResolvedValue(true);
    await save({ lookupsEnabled: true });
    await flush();
    await flush();
    expect(fake.chrome.action.setBadgeText.mock.calls.at(-1)?.[0]).toEqual({ tabId: 9, text: '' });
    fake.chrome.action.setBadgeText.mockClear();
    await save({ lookupsEnabled: false });
    await flush();
    await flush();
    expect(fake.chrome.action.setBadgeText.mock.calls.map(([a]) => a)).toEqual([
      { text: LOOKUPS_OFF_TEXT },
      { tabId: 4, text: LOOKUPS_OFF_TEXT },
      { tabId: 9, text: LOOKUPS_OFF_TEXT },
    ]);
  });

  describe('lookups kept only while they are in effect', () => {
    const lookupsDb = () => mockDatabases.get('ctxt-lookups')!;
    async function seedLookup() {
      await createLookupStore({ adapter: lookupsDb() }).put({
        urlNormalized: 'https://example.com/a',
        total: 2,
        objectIds: ['o1', 'o2'],
        serverOrigin: 'http://localhost:8080',
        profile: '',
      });
      await expect(lookupsOnDisk(lookupsDb())).resolves.toEqual(['https://example.com/a']);
    }

    it.each<[string, (f: Fake) => Promise<void>]>([
      ['lookups turned off', () => save({ lookupsEnabled: false }).then(() => undefined)],
      ['the server changed', () => save({ serverUrl: 'http://127.0.0.1:9000' }).then(() => undefined)],
      ['the deny list changed', () => save({ domainDeny: ['example.com'] }).then(() => undefined)],
      ['the allow list changed', () => save({ domainAllow: ['other.test'] }).then(() => undefined)],
      [
        'the tabs grant removed',
        async (f) => {
          f.chrome.permissions.contains.mockResolvedValue(false);
          f.chrome.permissions.onRemoved.fire({ permissions: ['tabs'] });
        },
      ],
    ])('empties the lookups store when %s', async (_, transition) => {
      fake.chrome.permissions.contains.mockResolvedValue(true);
      fake.chrome.permissions.onAdded.fire({ permissions: ['tabs'] });
      await save({ lookupsEnabled: true });
      await flush();
      await seedLookup();
      await transition(fake);
      await flush();
      await flush();
      await expect(lookupsOnDisk(lookupsDb())).resolves.toEqual([]);
    });

    it('empties the lookups store on start while lookups are off', async () => {
      await seedLookup();
      await startWorker();
      await flush();
      await expect(lookupsOnDisk(lookupsDb())).resolves.toEqual([]);
    });
  });

  describe('lookups ask with the profile captures go into', () => {
    const LOCAL = 'http://localhost:8080';
    let fetchSpy: jest.Mock;
    beforeEach(async () => {
      fetchSpy = jest.fn(
        async () =>
          new Response(JSON.stringify({ data: [], total: 1 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json', 'X-Search-History': 'off' },
          }),
      );
      (globalThis as { fetch?: unknown }).fetch = fetchSpy;
      fake.chrome.permissions.contains.mockResolvedValue(true);
      fake.chrome.permissions.onAdded.fire({ permissions: ['tabs'] });
      await save({ lookupsEnabled: true, defaultProfile: 'home' });
      await flush();
    });
    afterEach(() => {
      delete (globalThis as { fetch?: unknown }).fetch;
    });
    const profileSent = async (page: string) => {
      fetchSpy.mockClear();
      await lookupService.get(opts(SIDE_PANEL, 'sidepanel')).forUrl(page);
      const urls = fetchSpy.mock.calls.map(([u]) => new URL(String(u))).filter((u) => u.searchParams.get('q')?.includes(page));
      expect(urls).toHaveLength(1);
      return urls[0].searchParams.get('profile');
    };
    const pick = (slug: string, serverOrigin: string) =>
      fake.storage.session.set({ 'state:activeProfile': { v: { slug, serverOrigin } } });

    it("the session's pick on the server in effect, else the options default", async () => {
      await expect(profileSent('https://example.com/a')).resolves.toBe('home');
      await pick('work', LOCAL);
      await flush();
      await expect(profileSent('https://example.com/b')).resolves.toBe('work');
      // A pick made on another server never applies here.
      await pick('client', 'http://127.0.0.1:9000');
      await flush();
      await expect(profileSent('https://example.com/c')).resolves.toBe('home');
    });

    it("search over RPC asks with the worker's profile, never the page's", async () => {
      await pick('work', LOCAL);
      await flush();
      fetchSpy.mockClear();
      await knowledgeService.get(opts(SIDE_PANEL, 'sidepanel')).search('rust', { profile: 'evil', limit: 5 });
      const [url] = fetchSpy.mock.calls.map(([u]) => new URL(String(u)));
      expect(url.pathname).toBe('/api/v1/search');
      expect(url.searchParams.get('profile')).toBe('work');
    });

    it("the sidebar's page view looks the active tab up through the lookup gate", async () => {
      fake.chrome.tabs.query.mockResolvedValue([{ id: 4, windowId: 2, url: 'https://example.com/p', title: 'P' }]);
      fetchSpy.mockClear();
      await expect(pageService.get(opts(SIDE_PANEL, 'sidepanel')).view({ windowId: 2 })).resolves.toEqual({
        url: 'https://example.com/p',
        title: 'P',
        total: 1,
      });
      expect(fake.chrome.tabs.query).toHaveBeenCalledWith({ active: true, windowId: 2 });
      const q = fetchSpy.mock.calls.map(([u]) => new URL(String(u)).searchParams.get('q'));
      expect(q).toContain('source=="https://example.com/p",source_key=="https://example.com/p"');
    });

    it('a new session pick refreshes the badges', async () => {
      fake.chrome.tabs.query.mockResolvedValue([{ id: 4 }]);
      fake.chrome.action.setBadgeText.mockClear();
      await pick('work', LOCAL);
      await flush();
      await flush();
      expect(fake.chrome.action.setBadgeText).toHaveBeenCalledWith({ tabId: 4, text: '' });
    });
  });

  it('answers the side panel: not supported by the server, or a cursor it never issued', async () => {
    const knowledge = knowledgeService.get(opts(SIDE_PANEL, 'sidepanel'));
    await expect(knowledge.objects.history('o1')).rejects.toMatchObject({ name: 'NotSupported' });
    await expect(knowledge.objects.history('o1', { cursor: 'c2' })).rejects.toMatchObject({ name: 'NotSupported' });
    await expect(knowledge.lists.get('l1')).rejects.toMatchObject({ name: 'NotSupported' });
    await expect(knowledge.lists.get('l1', { cursor: 'c2' })).rejects.toMatchObject({ name: 'NotSupported' });
    await expect(knowledge.entities.backlinks('a.b', { cursor: 'c2' })).rejects.toMatchObject({
      name: 'InvalidRequest',
    });
  });

  it('lookups off: the page view says so and sends nothing about the page', async () => {
    const fetchSpy = jest.fn();
    (globalThis as { fetch?: unknown }).fetch = fetchSpy;
    try {
      fake.chrome.tabs.query.mockResolvedValue([{ id: 4, windowId: 2, url: 'https://example.com/p', title: 'P' }]);
      const page = pageService.get(opts(SIDE_PANEL, 'sidepanel'));
      await expect(page.view({ windowId: 2 })).resolves.toEqual({ blocked: 'lookups-off' });
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      delete (globalThis as { fetch?: unknown }).fetch;
    }
  });

  it('refuses a content script on every page service', async () => {
    const o = () => opts(CONTENT_SCRIPT, 'content-script');
    await expect(captureService.get(o()).list()).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(captureService.get(o()).request({ kind: 'page', tabId: 3, meta: {} })).rejects.toBeInstanceOf(
      SenderNotAllowed,
    );
    await expect(captureService.get(o()).submit([])).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(captureService.get(o()).retry('c')).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(lookupService.get(o()).forUrl('https://example.com/')).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(knowledgeService.get(o()).search('q', { profile: null, limit: 5 })).rejects.toBeInstanceOf(
      SenderNotAllowed,
    );
    await expect(navigateService.get(o()).navigate({ kind: 'page' })).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(pageService.get(o()).view({})).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(pageService.get(o()).uiLink()).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(sidepanelService.get(o()).showSearch('q')).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(fake.chrome.storage.session.data.has('state:sidebarRoute')).toBe(false);
  });

  it('navigates for an extension page: the route reaches the sidebar; no gesture, so the open is refused', async () => {
    const nav = navigateService.get(opts(SIDE_PANEL, 'sidepanel'));
    await expect(nav.navigate({ kind: 'object', id: '../settings' })).rejects.toBeDefined();
    expect(fake.chrome.storage.session.data.get('state:sidebarRoute')).toEqual({ v: { path: '/objects/..%2Fsettings' } });
  });
});

describe('pending captures are deleted 24 h after the visit ends, with nobody using the extension', () => {
  const PAGE = 'https://example.com/a';
  let fake: Fake;
  let alarms: { create: jest.Mock; clear: jest.Mock; onAlarm: Event<(a: { name: string }) => void> };
  let db: StorageAdapter;
  beforeEach(() => {
    fake = chromeWorld();
    alarms = { create: jest.fn(async () => undefined), clear: jest.fn(async () => true), onAlarm: new Event() };
    (fake.chrome as unknown as { alarms: typeof alarms }).alarms = alarms;
    db = createMemoryStorageAdapter();
    mockDatabases.set('ctxt-captures', db);
  });

  /** A visit of PAGE in `tabId` with one pending page capture; ended `endedAgo` ms ago, open when absent. */
  async function seedVisit(tabId: number, endedAgo?: number) {
    const at = Date.now() - (endedAgo ?? 0);
    const sittings = createSittingStore({ adapter: db, now: () => at });
    const captures = createCaptureStore({ adapter: db, now: () => at });
    const s = await sittings.create(PAGE, tabId, '');
    if (endedAgo !== undefined) await sittings.end(s.id);
    const c = await captures.stage(
      {
        kind: 'page',
        url: PAGE,
        title: 'A',
        sourceKey: `sk-${s.id}`,
        fingerprint: `fp-${s.id}`,
        hints: [],
        mentions: [],
        sittingId: s.id,
        serverOrigin: 'http://localhost:8080',
      },
      'the whole page text',
    );
    return { sittingId: s.id, captureId: c.id };
  }
  const stores = () => ({ sittings: createSittingStore({ adapter: db }), captures: createCaptureStore({ adapter: db }) });
  async function expectGone({ sittingId, captureId }: { sittingId: string; captureId: string }) {
    const { sittings, captures } = stores();
    expect(await captures.get(captureId)).toBeNull();
    expect(await captures.body(captureId)).toBeNull();
    expect(await sittings.get(sittingId)).toBeNull();
  }
  const settled = async () => {
    for (let i = 0; i < 5; i++) await flush();
  };

  it('on worker start: a visit ended over 24 h ago is gone; one ended under 24 h ago is kept', async () => {
    const old = await seedVisit(9, SITTING_RETENTION_MS + 60_000);
    const recent = await seedVisit(8, 60_000);
    await startWorker();
    await settled();
    await expectGone(old);
    expect(await stores().captures.get(recent.captureId)).not.toBeNull();
  });

  it(`on the ${PENDING_SWEEP} alarm, every ${SWEEP_MINUTES} minutes: a visit that expired since start is gone`, async () => {
    await startWorker();
    await settled();
    expect(alarms.create).toHaveBeenCalledWith(PENDING_SWEEP, { periodInMinutes: SWEEP_MINUTES });
    const old = await seedVisit(9, SITTING_RETENTION_MS + 60_000);
    alarms.onAlarm.fire({ name: 'some.other.alarm' });
    await settled();
    expect(await stores().captures.get(old.captureId)).not.toBeNull();
    alarms.onAlarm.fire({ name: PENDING_SWEEP });
    await settled();
    await expectGone(old);
  });

  it('on worker start: an open visit whose tab is gone, or shows another page, is ended', async () => {
    const gone = await seedVisit(9);
    const moved = await seedVisit(8);
    const still = await seedVisit(7);
    fake.chrome.tabs.get.mockImplementation(async (id: number) => {
      if (id === 9) throw new Error('No tab with id: 9');
      return { id, url: id === 8 ? 'https://example.com/elsewhere' : PAGE, incognito: false };
    });
    await startWorker();
    await settled();
    const { sittings } = stores();
    expect((await sittings.get(gone.sittingId))?.endedAt).toEqual(expect.any(Number));
    expect((await sittings.get(moved.sittingId))?.endedAt).toEqual(expect.any(Number));
    expect((await sittings.get(still.sittingId))?.endedAt).toBeUndefined();
  });
});

describe('content script registration: granted sites, never the server', () => {
  type Registered = { id: string; js?: string[]; matches?: string[]; excludeMatches?: string[] };
  const SITE = 'https://example.com/*';

  /** chrome.scripting and host grants as the browser keeps them; `contains` covers exact patterns. */
  function withScripting(ns: Fake['chrome'], granted: string[]) {
    const registered: Registered[] = [];
    const scripting = {
      getRegisteredContentScripts: jest.fn(async (f?: { ids?: string[] }) =>
        registered.filter((r) => !f?.ids || f.ids.includes(r.id)).map((r) => ({ ...r })),
      ),
      registerContentScripts: jest.fn(async (s: Registered[]) => void registered.push(...s.map((r) => ({ ...r })))),
      updateContentScripts: jest.fn(async (s: Registered[]) => {
        for (const u of s) {
          const i = registered.findIndex((r) => r.id === u.id);
          registered[i] = { ...registered[i], ...u };
        }
      }),
      unregisterContentScripts: jest.fn(async () => void registered.splice(0)),
      executeScript: jest.fn(async () => undefined),
    };
    const p = ns.permissions as typeof ns.permissions & { getAll?: () => Promise<{ origins: string[] }> };
    p.getAll = async () => ({ origins: [...granted] });
    p.contains.mockImplementation(async ({ origins = [], permissions = [] }) =>
      origins.every((o) => granted.includes(o)) && permissions.every((n) => n === 'scripting'),
    );
    return { scripting, registered, granted };
  }
  const settle = async () => {
    for (let i = 0; i < 30; i++) await flush();
  };

  it('Chrome: registered on start for the granted sites, the configured server excluded', async () => {
    const fake = chromeWorld();
    const s = withScripting(fake.chrome, [SITE, 'http://localhost:8080/*']);
    (fake.chrome as { scripting?: unknown }).scripting = s.scripting;
    await startInstalledWorker(fake.chrome);
    await settle();
    expect(s.registered).toEqual([
      { id: 'ctxt-content', js: ['content-scripts/content.js'], matches: [SITE], excludeMatches: ['http://localhost:8080/*'] },
    ]);
  });

  it('Chrome: a server saved in options is excluded instead, at once', async () => {
    const fake = chromeWorld();
    const s = withScripting(fake.chrome, ['*://*/*']);
    (fake.chrome as { scripting?: unknown }).scripting = s.scripting;
    await startInstalledWorker(fake.chrome);
    await settle();
    await saveSettings(fake, { serverUrl: 'http://127.0.0.1:9000' });
    await settle();
    expect(s.registered).toEqual([
      { id: 'ctxt-content', js: ['content-scripts/content.js'], matches: ['*://*/*'], excludeMatches: ['http://127.0.0.1:9000/*'] },
    ]);
  });

  it('Chrome: nothing registered until scripting is granted; the grant event starts it', async () => {
    const fake = chromeWorld();
    const s = withScripting(fake.chrome, [SITE]);
    await startInstalledWorker(fake.chrome);
    await settle();
    expect(s.registered).toEqual([]);
    (fake.chrome as { scripting?: unknown }).scripting = s.scripting;
    fake.chrome.permissions.onAdded.fire({ permissions: ['scripting'], origins: [SITE] });
    await settle();
    expect(s.registered[0]).toMatchObject({ matches: [SITE], excludeMatches: ['http://localhost:8080/*'] });
  });

  it('Firefox: the exclusion has no port, like the server grant', async () => {
    mockTarget.browser = 'firefox';
    const f = firefoxWorld();
    const s = withScripting(f.ns as unknown as Fake['chrome'], ['*://*/*']);
    (f.ns as { scripting?: unknown }).scripting = s.scripting;
    await startInstalledWorker(f.ns as unknown as Fake['chrome']);
    await settle();
    expect(s.registered[0]).toMatchObject({ matches: ['*://*/*'], excludeMatches: ['http://localhost/*'] });
  });

  describe('only a tab the content script runs on is looked up to paint', () => {
    let fetchSpy: jest.Mock;
    const capturesAsked = () =>
      fetchSpy.mock.calls.map(([u]) => new URL(String(u))).filter((u) => u.pathname === '/api/v1/captures').map((u) => u.searchParams.get('source'));

    async function lookupsOnWith(granted: string[]) {
      const fake = chromeWorld();
      const s = withScripting(fake.chrome, granted);
      (fake.chrome as { scripting?: unknown }).scripting = s.scripting;
      fetchSpy = jest.fn(
        async () =>
          new Response(JSON.stringify({ data: [], total: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json', 'X-Search-History': 'off' },
          }),
      );
      (globalThis as { fetch?: unknown }).fetch = fetchSpy;
      await startInstalledWorker(fake.chrome);
      s.granted.push('tabs');
      fake.chrome.permissions.contains.mockImplementation(async ({ origins = [] }) => origins.every((o) => s.granted.includes(o)));
      await saveSettings(fake, { lookupsEnabled: true });
      await settle();
      return fake;
    }
    afterEach(() => {
      delete (globalThis as { fetch?: unknown }).fetch;
    });

    const load = async (fake: Fake, tabId: number, url: string) => {
      fake.chrome.tabs.get.mockResolvedValue({ id: tabId, url, incognito: false });
      fake.chrome.tabs.onUpdated.fire(tabId, { status: 'complete' }, { id: tabId, url, incognito: false } as never);
      await settle();
    };

    it('a granted site: asked for its highlights', async () => {
      const fake = await lookupsOnWith([SITE, 'http://localhost:8080/*']);
      await load(fake, 3, 'https://example.com/a');
      expect(capturesAsked()).toEqual(['https://example.com/a']);
    });

    it('a site not granted, and the server itself: never asked', async () => {
      const fake = await lookupsOnWith([SITE, 'http://localhost:8080/*']);
      await load(fake, 3, 'https://other.example/a');
      await load(fake, 4, 'http://localhost:8080/ui');
      expect(capturesAsked()).toEqual([]);
    });
  });
});

describe('the toolbar badge reads the captures', () => {
  const PAGE = 'https://example.com/a';
  let fake: Fake;
  let db: StorageAdapter;
  beforeEach(() => {
    fake = chromeWorld();
    db = createMemoryStorageAdapter();
    mockDatabases.set('ctxt-captures', db);
  });

  async function seed(state: 'queued' | 'failed' | 'held' | 'done' | 'sent') {
    const captures = createCaptureStore({ adapter: db });
    const c = await captures.stage(
      {
        kind: 'page',
        url: PAGE,
        title: 'A',
        sourceKey: PAGE,
        fingerprint: 'f'.repeat(64),
        hints: [],
        mentions: [],
        sittingId: 's',
        serverOrigin: 'http://localhost:8080',
      },
      'the page',
    );
    await captures.transition(c.id, 'queued');
    if (state === 'failed') await captures.transition(c.id, 'failed', { error: 'out of attempts' });
    if (state === 'held') await captures.transition(c.id, 'held');
    if (state === 'done') await captures.transition(c.id, 'done');
    if (state === 'sent') await captures.transition(c.id, 'sent', { jobId: 'j1' });
  }
  const settled = async () => {
    for (let i = 0; i < 8; i++) await flush();
  };
  const globalBadge = () =>
    fake.chrome.action.setBadgeText.mock.calls.map(([a]) => a).filter((a) => a.tabId === undefined).at(-1)?.text;

  it.each([
    ['a failed capture', 'failed', '!'],
    ['a capture held for another server', 'held', '1'],
    ['nothing waiting, lookups off', 'done', LOOKUPS_OFF_TEXT],
  ] as const)('on start, %s shows "%s"', async (_, state, text) => {
    await seed(state);
    fake.chrome.tabs.query.mockResolvedValue([]);
    await startWorker();
    await settled();
    expect(globalBadge()).toBe(text);
  });

  // With the grant held nothing else repaints on start: the start itself must.
  it('on start with the tabs grant held, a failed capture shows "!"', async () => {
    await seed('failed');
    fake.chrome.permissions.contains.mockResolvedValue(true);
    fake.chrome.tabs.query.mockResolvedValue([]);
    await startWorker();
    await settled();
    expect(globalBadge()).toBe('!');
  });

  it("a capture's job settling drops its page's lookup and counts the tab showing it again", async () => {
    const alarms = { create: jest.fn(async () => undefined), clear: jest.fn(async () => true), onAlarm: new Event<(a: { name: string }) => void>() };
    (fake.chrome as unknown as { alarms: typeof alarms }).alarms = alarms;
    const fetchSpy = jest.fn(async (u: string | URL) => {
      const path = new URL(String(u)).pathname;
      const body = path === '/api/v1/jobs/j1' ? { id: 'j1', status: 'completed', result_id: 'o1' } : { data: [], total: 1 };
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json', 'X-Search-History': 'off' },
      });
    });
    (globalThis as { fetch?: unknown }).fetch = fetchSpy;
    try {
      await seed('sent');
      fake.chrome.permissions.contains.mockResolvedValue(true);
      fake.chrome.tabs.query.mockResolvedValue([{ id: 7, url: PAGE, active: true }]);
      await startInstalledWorker(fake.chrome);
      await saveSettings(fake, { lookupsEnabled: true });
      // The next start finds the settings and turns the job poll on.
      stopWorker(fake.chrome);
      await startWorker();
      await settled();
      const lookupsDb = mockDatabases.get('ctxt-lookups')!;
      await createLookupStore({ adapter: lookupsDb }).put({
        urlNormalized: PAGE,
        total: 1,
        objectIds: ['o0'],
        serverOrigin: 'http://localhost:8080',
        profile: '',
      });
      await expect(lookupsOnDisk(lookupsDb)).resolves.toContain(PAGE);
      // The tab shows its count (from the kept lookup, nothing asked).
      fetchSpy.mockClear();
      fake.chrome.tabs.onUpdated.fire(7, { status: 'complete' }, { id: 7, url: PAGE, active: true });
      await new Promise((r) => setTimeout(r, BADGE_DEBOUNCE_MS + 100));
      for (let i = 0; i < 4; i++) await settled();
      expect(fake.chrome.action.setBadgeText).toHaveBeenLastCalledWith({ tabId: 7, text: '1' });
      fetchSpy.mockClear();

      alarms.onAlarm.fire({ name: scheduleAlarmName(CAPTURE_POLL) });
      for (let i = 0; i < 6; i++) await settled();
      expect(fetchSpy.mock.calls.map(([u]) => new URL(String(u)).pathname)).toContain('/api/v1/jobs/j1');
      await expect(lookupsOnDisk(lookupsDb)).resolves.not.toContain(PAGE);
      // After the badge's debounce, the tab showing the page is looked up again.
      await new Promise((r) => setTimeout(r, BADGE_DEBOUNCE_MS + 100));
      for (let i = 0; i < 4; i++) await settled();
      const asked = fetchSpy.mock.calls.map(([u]) => new URL(String(u)).searchParams.get('q') ?? '');
      expect(asked.some((q) => q.includes(PAGE))).toBe(true);
    } finally {
      delete (globalThis as { fetch?: unknown }).fetch;
    }
  });
});
