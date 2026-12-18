import { createPanel, type PanelSeam, type PanelTarget } from '@exo/cli/panel';
import { NotImplemented, type CaptureRequest } from './services/contracts';
import type { Gestures } from './gestures';
import type { PendingRoute } from './routes/handoff';
import { sidebarNavigator } from './worker/testing/navigator';
import { CONTENT_CONTEXTS, MENUS, createMenus, handleMenuClick, registerMenus } from './menus';

type Tab = { id?: number; windowId?: number };
type ClickListener = (info: { menuItemId: string | number }, tab?: Tab) => void;
type InstalledListener = (details: { reason: string }) => void;

const sideOpen = jest.fn<Promise<void>, [PanelTarget]>();
const chromePanel = createPanel({ sidePanel: { open: sideOpen, setPanelBehavior: jest.fn() } });
const sidebarOpen = jest.fn<Promise<void>, []>();
const firefoxSeam: PanelSeam = { sidebarAction: { open: sidebarOpen, close: jest.fn(), toggle: jest.fn() } };
const firefoxPanel = createPanel(firefoxSeam);

const request = jest.fn<Promise<{ captureId: string }>, [CaptureRequest]>();
const create = jest.fn<void, [object]>();
const removeAll = jest.fn<Promise<void>, []>();
const onClicked = jest.fn<void, [ClickListener]>();
const onInstalled = jest.fn<void, [InstalledListener]>();
const openCard = jest.fn<Promise<boolean>, [number]>();

let routes: Array<PendingRoute | null> = [];
const gestures = (panel = chromePanel): Gestures => {
  const { navigator, store } = sidebarNavigator(panel);
  routes = store.writes;
  return {
    navigate: (t, at) => navigator.navigate(t, at),
    capture: { request },
    activeTabId: async () => 99,
    card: { open: openCard },
  };
};

beforeEach(() => {
  for (const f of [sideOpen, sidebarOpen]) f.mockReset().mockResolvedValue(undefined);
  request.mockReset().mockResolvedValue({ captureId: 'c1' });
  openCard.mockReset().mockResolvedValue(false);
  create.mockReset();
  removeAll.mockReset().mockResolvedValue(undefined);
  onClicked.mockReset();
  onInstalled.mockReset();
  (globalThis as { chrome?: unknown }).chrome = {
    contextMenus: { create, removeAll, onClicked: { addListener: onClicked } },
    runtime: { onInstalled: { addListener: onInstalled } },
  };
});

afterAll(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
});

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('context menus', () => {
  it('declares the menu items, their contexts and sentence-case titles', () => {
    expect(MENUS.map(({ id, contexts }) => [id, contexts])).toEqual([
      ['clip-selection', ['selection']],
      ['clip-page', ['page', 'selection']],
      ['clip-element', [...CONTENT_CONTEXTS]],
      ['open-panel', ['page']],
      ['open-panel-toolbar', ['action']],
    ]);
    for (const { title } of MENUS) expect(title).toMatch(/^[A-Z][^A-Z]*$/);
  });

  // The browser lists an extension's items in the order they were created.
  it.each([
    ['page', ['Capture page to ctxt', 'Capture element to ctxt', 'Open ctxt side panel']],
    ['selection', ['Capture selection to ctxt', 'Capture page to ctxt', 'Capture element to ctxt']],
    ['action', ['Open side panel']],
  ] as const)('right-click on the %s lists the items as drawn', (context, titles) => {
    expect(MENUS.filter((m) => (m.contexts as readonly string[]).includes(context)).map((m) => m.title)).toEqual(titles);
  });

  it('the verb is "capture" everywhere and there is no quick note', () => {
    for (const { title } of MENUS) expect(title).not.toMatch(/\b(clip|note)\b/i);
  });

  it('creates every item once, after clearing the old ones', async () => {
    await createMenus();
    expect(removeAll).toHaveBeenCalledTimes(1);
    expect(create.mock.calls.map(([item]) => item)).toEqual(
      MENUS.map(({ id, title, contexts }) => ({ id, title, contexts: [...contexts] })),
    );
    expect(removeAll.mock.invocationCallOrder[0]).toBeLessThan(create.mock.invocationCallOrder[0]);
  });

  it('creates the menus on install and update only, never on a plain worker start', async () => {
    registerMenus(gestures());
    expect(create).not.toHaveBeenCalled();
    const installed = onInstalled.mock.calls[0][0];
    installed({ reason: 'install' });
    await flush();
    expect(create).toHaveBeenCalledTimes(MENUS.length);
    installed({ reason: 'update' });
    await flush();
    expect(create).toHaveBeenCalledTimes(2 * MENUS.length);
  });

  it.each([
    ['chrome', chromePanel, () => expect(sideOpen).toHaveBeenCalledWith({ tabId: 4, windowId: 2 })],
    ['firefox', firefoxPanel, () => expect(sidebarOpen).toHaveBeenCalledTimes(1)],
  ] as const)('%s: open-panel navigates to the capture form for the clicked tab', async (_, panel, opened) => {
    await handleMenuClick('open-panel', { id: 4, windowId: 2 }, gestures(panel));
    opened();
    expect(routes).toEqual([{ path: '/', windowId: 2 }]);
    expect(request).not.toHaveBeenCalled();
  });

  it('open-panel-toolbar opens the panel for the clicked tab', async () => {
    await handleMenuClick('open-panel-toolbar', { id: 4 }, gestures());
    expect(sideOpen).toHaveBeenCalledWith({ tabId: 4 });
    expect(routes).toEqual([{ path: '/' }]);
    expect(request).not.toHaveBeenCalled();
  });

  it('an item no longer declared (the old quick note) does nothing', async () => {
    await handleMenuClick('note', { id: 4 }, gestures());
    expect(sideOpen).not.toHaveBeenCalled();
    expect(request).not.toHaveBeenCalled();
  });

  it.each([
    ['clip-page', 'page'],
    ['clip-selection', 'selection'],
    ['clip-element', 'element'],
  ] as const)('%s opens the panel and requests a %s capture of the clicked tab', async (id, kind) => {
    await handleMenuClick(id, { id: 4 }, gestures());
    expect(sideOpen).toHaveBeenCalledWith({ tabId: 4 });
    expect(routes).toEqual([{ path: '/' }]);
    expect(request).toHaveBeenCalledWith({ kind, tabId: 4, meta: {} });
  });

  // A click from a context with no tab (a devtools page, the browser's own
  // UI) carries tabs.TAB_ID_NONE and windows.WINDOW_ID_NONE (-1): absent,
  // never passed to navigate(), which refuses -1 as an invalid route.
  it('a click with tab and window id -1 navigates with neither, and captures the active tab', async () => {
    await handleMenuClick('open-panel', { id: -1, windowId: -1 }, gestures(firefoxPanel));
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
    expect(routes).toEqual([{ path: '/' }]);
    await handleMenuClick('clip-page', { id: -1, windowId: 2 }, gestures());
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 2 });
    expect(request).toHaveBeenCalledWith({ kind: 'page', tabId: 99, meta: {} });
  });

  it('clip-selection opens the card in the clicked tab; the card stages, so no request', async () => {
    openCard.mockResolvedValue(true);
    await handleMenuClick('clip-selection', { id: 4 }, gestures());
    expect(sideOpen).toHaveBeenCalledWith({ tabId: 4 });
    expect(openCard).toHaveBeenCalledWith(4);
    expect(request).not.toHaveBeenCalled();
  });

  it.each([['clip-page'], ['clip-element'], ['open-panel'], ['open-panel-toolbar']])('%s never asks for the card', async (id) => {
    openCard.mockResolvedValue(true);
    await handleMenuClick(id, { id: 4 }, gestures());
    expect(openCard).not.toHaveBeenCalled();
  });

  it('opens the panel synchronously, inside the click', () => {
    void handleMenuClick('open-panel', { id: 4 }, gestures(chromePanel));
    void handleMenuClick('open-panel', { id: 4 }, gestures(firefoxPanel));
    void handleMenuClick('clip-page', { id: 4 }, gestures(chromePanel));
    expect(sideOpen).toHaveBeenCalledTimes(2);
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('ignores an unknown item', async () => {
    await handleMenuClick('nope', { id: 4 }, gestures());
    expect(sideOpen).not.toHaveBeenCalled();
    expect(request).not.toHaveBeenCalled();
  });

  it('dispatches clicks from one listener and reports a failed open', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    registerMenus(gestures());
    expect(onClicked).toHaveBeenCalledTimes(1);
    const click = onClicked.mock.calls[0][0];
    click({ menuItemId: 'open-panel' }, { id: 8 });
    expect(sideOpen).toHaveBeenCalledWith({ tabId: 8 });
    click({ menuItemId: 'open-panel' }, undefined);
    await flush();
    expect(error).toHaveBeenCalledWith(
      'menus: open-panel:',
      expect.objectContaining({ name: 'PanelTargetError' }),
    );
    error.mockRestore();
  });

  it('a capture that is not built yet is not reported as a failure', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    request.mockRejectedValue(new NotImplemented('capture.request'));
    registerMenus(gestures());
    onClicked.mock.calls[0][0]({ menuItemId: 'clip-page' }, { id: 8 });
    await flush();
    expect(error).not.toHaveBeenCalled();
    error.mockRestore();
  });
});
