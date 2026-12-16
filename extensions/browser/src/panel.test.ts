import { createPanel, type PanelSeam } from '@exo/cli/panel';
import { PanelOpener, registerToolbar, type ActionClicked } from './panel';

type Listener = (...args: unknown[]) => void;
type Click = (tab?: { id?: number; windowId?: number }) => void;

const PAGE = 'sidepanel.html';
const URL = `chrome-extension://id/${PAGE}`;
const flush = () => new Promise((r) => setTimeout(r, 0));

/** What the fallback needs: the panel page from the manifest, and windows. */
function fallbackSeam(manifest: object) {
  const windowsCreate = jest.fn(async (_: object) => ({}));
  const tabsCreate = jest.fn(async (_: object) => ({}));
  return {
    windowsCreate,
    tabsCreate,
    seam: {
      runtime: { getURL: (p: string) => `chrome-extension://id/${p}`, getManifest: () => manifest },
      windows: { create: windowsCreate },
      tabs: { create: tabsCreate },
      onWarn: () => undefined,
    },
  };
}

// Chrome-shaped seam: chrome.sidePanel, windows and the toolbar action.
function chromeSeam() {
  const setPanelBehavior = jest.fn<Promise<void>, [{ openPanelOnActionClick?: boolean }]>().mockResolvedValue(undefined);
  const open = jest.fn<Promise<void>, [object]>().mockResolvedValue(undefined);
  const f = fallbackSeam({ side_panel: { default_path: PAGE } });
  const seam: PanelSeam = { ...f.seam, sidePanel: { open, setPanelBehavior } };
  return { seam, setPanelBehavior, open, windowsCreate: f.windowsCreate, tabsCreate: f.tabsCreate };
}

// Firefox-shaped seam: browser.sidebarAction and the toolbar action, no sidePanel.
function firefoxSeam() {
  const clicked: Listener[] = [];
  const toggle = jest.fn<Promise<void>, []>().mockResolvedValue(undefined);
  const open = jest.fn<Promise<void>, []>().mockResolvedValue(undefined);
  const f = fallbackSeam({ sidebar_action: { default_panel: PAGE } });
  const seam: PanelSeam = {
    ...f.seam,
    sidebarAction: { open, close: jest.fn(), toggle },
    action: {
      onClicked: {
        addListener: (cb: Listener) => clicked.push(cb),
        removeListener: (cb: Listener) => clicked.splice(clicked.indexOf(cb), 1),
      },
    },
  };
  return { seam, clicked, toggle, open, windowsCreate: f.windowsCreate };
}

/** The toolbar action's onClicked as the app registers on it. */
function actionClicked(): ActionClicked & { fire: Click; fns: Click[] } {
  const fns: Click[] = [];
  return { fns, addListener: (fn) => void fns.push(fn), fire: (tab) => fns.forEach((fn) => fn(tab)) };
}

describe('PanelOpener', () => {
  it('opens the native panel by default, synchronously, and answers panel', async () => {
    const c = chromeSeam();
    const opener = new PanelOpener(createPanel(c.seam));
    const done = opener.open({ windowId: 2 });
    expect(c.open).toHaveBeenCalledWith({ windowId: 2 });
    await expect(done).resolves.toEqual({ mode: 'panel' });
    expect(c.windowsCreate).not.toHaveBeenCalled();
  });

  it('window: opens the panel page in a popup window, synchronously, without the native call', async () => {
    const c = chromeSeam();
    const opener = new PanelOpener(createPanel(c.seam));
    opener.load({ openIn: 'window', brave: false });
    const done = opener.open({ windowId: 2 });
    expect(c.windowsCreate).toHaveBeenCalledWith(expect.objectContaining({ url: URL, type: 'popup', width: 400 }));
    await expect(done).resolves.toEqual({ mode: 'window' });
    expect(c.open).not.toHaveBeenCalled();
  });

  it('automatic: a window in Brave, the native panel elsewhere', async () => {
    const brave = chromeSeam();
    const inBrave = new PanelOpener(createPanel(brave.seam));
    inBrave.load({ openIn: 'auto', brave: true });
    await inBrave.open({ windowId: 2 });
    expect(brave.windowsCreate).toHaveBeenCalledTimes(1);
    expect(brave.open).not.toHaveBeenCalled();

    const chrome = chromeSeam();
    const inChrome = new PanelOpener(createPanel(chrome.seam));
    inChrome.load({ openIn: 'auto', brave: false });
    await inChrome.open({ windowId: 2 });
    expect(chrome.open).toHaveBeenCalledTimes(1);
    expect(chrome.windowsCreate).not.toHaveBeenCalled();
  });

  it('side panel chosen: the native panel even in Brave', async () => {
    const c = chromeSeam();
    const opener = new PanelOpener(createPanel(c.seam));
    opener.load({ openIn: 'panel', brave: true });
    await opener.open({ windowId: 2 });
    expect(c.open).toHaveBeenCalledTimes(1);
    expect(c.windowsCreate).not.toHaveBeenCalled();
  });

  it('before the settings are read: automatic, Brave only from the hint', async () => {
    const c = chromeSeam();
    const hinted = new PanelOpener(createPanel(c.seam), { braveHint: true });
    expect(hinted.known).toBe(false);
    expect(hinted.prefer()).toBe('window');
    expect(new PanelOpener(createPanel(c.seam)).prefer()).toBe('panel');
    // The stored answer wins over the hint once read.
    hinted.load({ openIn: 'auto', brave: false });
    expect(hinted.prefer()).toBe('panel');
  });

  it('a native panel that rejects falls back to a window, and the fallback is reported with its cause', async () => {
    const c = chromeSeam();
    const cause = new Error('may only be called in response to a user gesture');
    c.open.mockRejectedValueOnce(cause);
    const warn = jest.fn();
    const opener = new PanelOpener(createPanel(c.seam), { warn });
    await expect(opener.open({ windowId: 2 })).resolves.toEqual({ mode: 'window', cause });
    expect(warn).toHaveBeenCalledWith('panel: the side panel did not open; opened a window instead:', cause);
  });

  it('no side panel in the browser: the window it opened instead is reported', async () => {
    const f = fallbackSeam({ side_panel: { default_path: PAGE } });
    const warn = jest.fn();
    const opener = new PanelOpener(createPanel(f.seam), { warn });
    await expect(opener.open({ windowId: 2 })).resolves.toEqual({ mode: 'window' });
    expect(warn).toHaveBeenCalledWith('panel: no side panel in this browser; opened a window instead');
  });

  it('no windows API: the tab it opened instead of a window is reported', async () => {
    const f = fallbackSeam({ side_panel: { default_path: PAGE } });
    const warn = jest.fn();
    const opener = new PanelOpener(createPanel({ ...f.seam, windows: undefined }), { warn });
    opener.load({ openIn: 'window' });
    await expect(opener.open({ windowId: 2 })).resolves.toEqual({ mode: 'tab' });
    expect(warn).toHaveBeenCalledWith('panel: no window in this browser; opened a tab instead');
  });

  it('the surface asked for says nothing', async () => {
    const c = chromeSeam();
    const warn = jest.fn();
    const opener = new PanelOpener(createPanel(c.seam), { warn });
    await opener.open({ windowId: 2 });
    opener.load({ openIn: 'window' });
    await opener.open({ windowId: 2 });
    expect(warn).not.toHaveBeenCalled();
  });
});

describe('toolbar button', () => {
  it('chrome, side panel: the click opens the side panel natively; the action listener opens nothing', async () => {
    const c = chromeSeam();
    const clicked = actionClicked();
    const panel = createPanel(c.seam);
    const opener = new PanelOpener(panel);
    registerToolbar(panel, opener, clicked);
    expect(c.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: true });
    opener.load({ openIn: 'panel', brave: false });
    await flush();
    expect(c.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: true });
    clicked.fire({ id: 6, windowId: 2 });
    await flush();
    expect(c.windowsCreate).not.toHaveBeenCalled();
    expect(c.open).not.toHaveBeenCalled();
  });

  it('chrome, window: the native behaviour is off, and the click opens the window', async () => {
    const c = chromeSeam();
    const clicked = actionClicked();
    const panel = createPanel(c.seam);
    const opener = new PanelOpener(panel);
    registerToolbar(panel, opener, clicked);
    opener.load({ openIn: 'window', brave: false });
    await flush();
    expect(c.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: false });
    clicked.fire({ id: 6, windowId: 2 });
    // Synchronously, inside the click.
    expect(c.windowsCreate).toHaveBeenCalledWith(expect.objectContaining({ url: URL, type: 'popup' }));
    expect(c.open).not.toHaveBeenCalled();
  });

  it('chrome, automatic in Brave: the window, as if chosen', async () => {
    const c = chromeSeam();
    const clicked = actionClicked();
    const panel = createPanel(c.seam);
    const opener = new PanelOpener(panel);
    registerToolbar(panel, opener, clicked);
    opener.load({ openIn: 'auto', brave: true });
    await flush();
    expect(c.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: false });
    clicked.fire({ id: 6, windowId: 2 });
    expect(c.windowsCreate).toHaveBeenCalledTimes(1);
  });

  it('a click that woke the worker before the setting was read opens the window once it is', async () => {
    const c = chromeSeam();
    const clicked = actionClicked();
    const panel = createPanel(c.seam);
    const opener = new PanelOpener(panel);
    registerToolbar(panel, opener, clicked);
    clicked.fire({ id: 6, windowId: 2 });
    expect(c.windowsCreate).not.toHaveBeenCalled();
    opener.load({ openIn: 'window', brave: false });
    await flush();
    expect(c.windowsCreate).toHaveBeenCalledTimes(1);
  });

  it('switching back to the side panel turns the native behaviour on again', async () => {
    const c = chromeSeam();
    const panel = createPanel(c.seam);
    const opener = new PanelOpener(panel);
    registerToolbar(panel, opener, actionClicked());
    opener.load({ openIn: 'window', brave: false });
    opener.load({ openIn: 'panel' });
    await flush();
    expect(c.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: true });
  });

  it('firefox, side panel: a toolbar click toggles the sidebar, synchronously inside the click', async () => {
    const f = firefoxSeam();
    const clicked = actionClicked();
    const panel = createPanel(f.seam);
    const opener = new PanelOpener(panel);
    registerToolbar(panel, opener, clicked);
    // Registered at once: the click that woke the background script finds it.
    expect(f.clicked).toHaveLength(1);
    opener.load({ openIn: 'auto', brave: false });
    await flush();
    expect(f.clicked).toHaveLength(1);
    f.clicked[0]();
    clicked.fire({ id: 6, windowId: 2 });
    expect(f.toggle).toHaveBeenCalledTimes(1);
    expect(f.windowsCreate).not.toHaveBeenCalled();
  });

  it('firefox, window: the sidebar toggle is removed, and the click opens the window', async () => {
    const f = firefoxSeam();
    const clicked = actionClicked();
    const panel = createPanel(f.seam);
    const opener = new PanelOpener(panel);
    registerToolbar(panel, opener, clicked);
    opener.load({ openIn: 'window', brave: false });
    await flush();
    expect(f.clicked).toHaveLength(0);
    clicked.fire({ id: 6, windowId: 2 });
    expect(f.windowsCreate).toHaveBeenCalledTimes(1);
    expect(f.toggle).not.toHaveBeenCalled();
    expect(f.open).not.toHaveBeenCalled();
  });

  it('applies the behaviour at once, on every worker start, with no install or startup listener', () => {
    const c = chromeSeam();
    const panel = createPanel(c.seam);
    registerToolbar(panel, new PanelOpener(panel), actionClicked());
    registerToolbar(panel, new PanelOpener(panel), actionClicked());
    expect(c.setPanelBehavior).toHaveBeenCalledTimes(2);
  });

  it('reports a failure instead of throwing', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    const c = chromeSeam();
    c.setPanelBehavior.mockRejectedValueOnce(new Error('boom'));
    const panel = createPanel(c.seam);
    expect(() => registerToolbar(panel, new PanelOpener(panel), actionClicked())).not.toThrow();
    await flush();
    expect(error).toHaveBeenCalledWith('panel: set action-click behaviour:', expect.any(Error));
    error.mockRestore();
  });

  it('reports a browser with no panel surface instead of throwing', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    const panel = createPanel({});
    expect(() => registerToolbar(panel, new PanelOpener(panel), actionClicked())).not.toThrow();
    await flush();
    expect(error).toHaveBeenCalledWith('panel: set action-click behaviour:', expect.objectContaining({ name: 'PanelUnsupportedError' }));
    error.mockRestore();
  });
});
