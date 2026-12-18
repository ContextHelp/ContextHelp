import configFn from '../exo.config.ts';
import type { ExoConfigFn } from '@exo/cli';
import { createPanel, type PanelSeam, type PanelTarget } from '@exo/cli/panel';
import { CLIP_COMMANDS, COMMANDS, SWITCH_PROFILE, handleCommand, registerCommands, type CommandGestures } from './commands';
import type { Gestures } from './gestures';
import type { PendingRoute } from './routes/handoff';
import { sidebarNavigator, memorySwitcherStore } from './worker/testing/navigator';
import { PanelOpener } from './panel';
import { sidebarSwitcher } from './worker/navigate';
import type { SwitcherRequest } from './routes/handoff';
import { NotImplemented, type CaptureRequest } from './services/contracts';

type Tab = { id?: number; windowId?: number };
type CommandListener = (c: string, t?: Tab) => void;

// Chrome-shaped panel: sidePanel.open needs a window or tab.
const sideOpen = jest.fn<Promise<void>, [PanelTarget]>();
const chromePanel = createPanel({ sidePanel: { open: sideOpen, setPanelBehavior: jest.fn() } });

// Firefox-shaped panel: sidebarAction.open opens in the current window.
const sidebarOpen = jest.fn<Promise<void>, []>();
const firefoxSeam: PanelSeam = { sidebarAction: { open: sidebarOpen, close: jest.fn(), toggle: jest.fn() } };
const firefoxPanel = createPanel(firefoxSeam);

const addListener = jest.fn<void, [CommandListener]>();
const request = jest.fn<Promise<{ captureId: string }>, [CaptureRequest]>();
const activeTabId = jest.fn<Promise<number | undefined>, []>();
const openCard = jest.fn<Promise<boolean>, [number]>();
let routes: Array<PendingRoute | null> = [];
let switcher: Array<SwitcherRequest | null> = [];
const gestures = (panel = chromePanel): CommandGestures => {
  const { navigator, store } = sidebarNavigator(panel);
  routes = store.writes;
  const asks = memorySwitcherStore();
  switcher = asks.writes;
  const g: Gestures = { navigate: (t, at) => navigator.navigate(t, at), capture: { request }, activeTabId, card: { open: openCard } };
  return { ...g, openSwitcher: sidebarSwitcher(new PanelOpener(panel), asks) };
};

beforeEach(() => {
  sideOpen.mockReset().mockResolvedValue(undefined);
  sidebarOpen.mockReset().mockResolvedValue(undefined);
  addListener.mockReset();
  request.mockReset().mockResolvedValue({ captureId: 'c1' });
  activeTabId.mockReset().mockResolvedValue(42);
  openCard.mockReset().mockResolvedValue(false);
  (globalThis as { chrome?: unknown }).chrome = { commands: { onCommand: { addListener } } };
});

afterAll(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
});

function listener(): CommandListener {
  return addListener.mock.calls[0][0];
}

describe('commands', () => {
  it('handles exactly the commands the manifest declares', async () => {
    const vars = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' };
    const c = await (configFn as ExoConfigFn)({ mode: 'production', env: vars, publicEnv: vars as never });
    expect(Object.keys(c.manifest?.commands as object).sort()).toEqual([...COMMANDS].sort());
  });

  it.each(CLIP_COMMANDS)('chrome: %s opens the side panel on the window it was pressed in', async (name) => {
    await handleCommand(name, { windowId: 7 }, gestures());
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 7 });
    expect(routes).toEqual([{ path: '/', windowId: 7 }]);
  });

  it.each(CLIP_COMMANDS)('firefox: %s opens the sidebar', async (name) => {
    await handleCommand(name, { windowId: 7 }, gestures(firefoxPanel));
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('firefox: opens the sidebar even when no tab came with the command', async () => {
    await handleCommand('clip-page', undefined, gestures(firefoxPanel));
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('describes the capture commands with the verb "capture"', async () => {
    const vars = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' };
    const c = await (configFn as ExoConfigFn)({ mode: 'production', env: vars, publicEnv: vars as never });
    const commands = c.manifest?.commands as Record<string, { description: string }>;
    expect(commands['clip-page'].description).toBe('Capture the current page');
    expect(commands['clip-selection'].description).toBe('Capture the selected text');
  });

  it('declares the profile switcher as Alt+Shift+P, within the four suggested keys Chrome allows', async () => {
    const vars = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' };
    const c = await (configFn as ExoConfigFn)({ mode: 'production', env: vars, publicEnv: vars as never });
    const commands = c.manifest?.commands as Record<string, { description: string; suggested_key?: { default: string } }>;
    expect(commands[SWITCH_PROFILE]).toEqual({
      description: 'Switch profile',
      suggested_key: { default: 'Alt+Shift+P' },
    });
    const keys = Object.values(commands).flatMap((x) => (x.suggested_key ? [x.suggested_key.default] : []));
    expect(keys.length).toBeLessThanOrEqual(4);
    expect(new Set(keys).size).toBe(keys.length);
  });

  it('chrome: switch-profile opens the side panel on its window and asks it for the profile list, no route, no capture', async () => {
    await handleCommand(SWITCH_PROFILE, { id: 5, windowId: 7 }, gestures());
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 7 });
    expect(switcher).toEqual([{ windowId: 7, at: expect.any(Number) }]);
    expect(routes).toEqual([]);
    expect(request).not.toHaveBeenCalled();
  });

  it('firefox: switch-profile opens the sidebar, synchronously, then asks for the list', () => {
    void handleCommand(SWITCH_PROFILE, { windowId: 7 }, gestures(firefoxPanel));
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('chrome: switch-profile without a window opens nothing and asks for nothing', async () => {
    await expect(handleCommand(SWITCH_PROFILE, undefined, gestures())).rejects.toMatchObject({ name: 'PanelTargetError' });
    expect(sideOpen).not.toHaveBeenCalled();
    expect(switcher).toEqual([]);
  });

  it('ignores an unknown command', async () => {
    await handleCommand('nope', { windowId: 7 }, gestures());
    await handleCommand('nope', { windowId: 7 }, gestures(firefoxPanel));
    expect(sideOpen).not.toHaveBeenCalled();
    expect(sidebarOpen).not.toHaveBeenCalled();
    expect(request).not.toHaveBeenCalled();
  });

  it.each([
    ['clip-page', 'page'],
    ['clip-selection', 'selection'],
  ] as const)('%s requests a %s capture of the tab it was pressed on', async (name, kind) => {
    await handleCommand(name, { id: 5, windowId: 7 }, gestures());
    expect(request).toHaveBeenCalledWith({ kind, tabId: 5, meta: {} });
    expect(activeTabId).not.toHaveBeenCalled();
  });

  describe('clip-selection: the in-page card first', () => {
    it('asks the tab it was pressed on to open the card; the card stages, so no request', async () => {
      openCard.mockResolvedValue(true);
      await handleCommand('clip-selection', { id: 5, windowId: 7 }, gestures());
      expect(openCard).toHaveBeenCalledWith(5);
      expect(request).not.toHaveBeenCalled();
    });

    it('no card (no selection, no content script): falls back to requesting a selection capture', async () => {
      await handleCommand('clip-selection', { id: 5, windowId: 7 }, gestures());
      expect(openCard).toHaveBeenCalledWith(5);
      expect(request).toHaveBeenCalledWith({ kind: 'selection', tabId: 5, meta: {} });
    });

    it('still opens the panel synchronously, before the tab is asked', async () => {
      openCard.mockResolvedValue(true);
      const done = handleCommand('clip-selection', { id: 5, windowId: 7 }, gestures());
      expect(sideOpen).toHaveBeenCalledWith({ windowId: 7 });
      await done;
      expect(sideOpen.mock.invocationCallOrder[0]).toBeLessThan(openCard.mock.invocationCallOrder[0]);
    });

    it('the active tab when the command came without one', async () => {
      openCard.mockResolvedValue(true);
      await handleCommand('clip-selection', undefined, gestures(firefoxPanel));
      expect(openCard).toHaveBeenCalledWith(42);
      expect(request).not.toHaveBeenCalled();
    });

    it('clip-page never asks for the card', async () => {
      openCard.mockResolvedValue(true);
      await handleCommand('clip-page', { id: 5, windowId: 7 }, gestures());
      expect(openCard).not.toHaveBeenCalled();
      expect(request).toHaveBeenCalledWith({ kind: 'page', tabId: 5, meta: {} });
    });
  });

  it('falls back to the active tab when the command came without one, after opening the panel', async () => {
    await handleCommand('clip-page', undefined, gestures(firefoxPanel));
    expect(request).toHaveBeenCalledWith({ kind: 'page', tabId: 42, meta: {} });
    expect(sidebarOpen.mock.invocationCallOrder[0]).toBeLessThan(activeTabId.mock.invocationCallOrder[0]);
  });

  it('requests nothing when there is no tab at all', async () => {
    activeTabId.mockResolvedValue(undefined);
    await handleCommand('clip-page', undefined, gestures(firefoxPanel));
    expect(request).not.toHaveBeenCalled();
  });

  it('a capture that is not built yet does not fail the command', async () => {
    request.mockRejectedValue(new NotImplemented('capture.request'));
    await expect(handleCommand('clip-page', { id: 5, windowId: 7 }, gestures())).resolves.toBeUndefined();
  });

  it('any other capture failure does', async () => {
    request.mockRejectedValue(new Error('boom'));
    await expect(handleCommand('clip-page', { id: 5, windowId: 7 }, gestures())).rejects.toThrow('boom');
  });

  it('chrome: rejects a command without a window, opening nothing', async () => {
    await expect(handleCommand('clip-page', undefined, gestures())).rejects.toMatchObject({ name: 'PanelTargetError' });
    expect(sideOpen).not.toHaveBeenCalled();
  });

  it('a command with tab and window id -1 (TAB_ID_NONE, WINDOW_ID_NONE) treats both as absent', async () => {
    await handleCommand('clip-page', { id: -1, windowId: -1 }, gestures(firefoxPanel));
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
    expect(routes).toEqual([{ path: '/' }]);
    expect(request).toHaveBeenCalledWith({ kind: 'page', tabId: 42, meta: {} });
    await expect(handleCommand('clip-page', { id: -1, windowId: -1 }, gestures())).rejects.toMatchObject({
      name: 'PanelTargetError',
    });
  });

  it('opens the panel synchronously, inside the user gesture', () => {
    void handleCommand('clip-page', { windowId: 3 }, gestures());
    void handleCommand('clip-page', { windowId: 3 }, gestures(firefoxPanel));
    expect(sideOpen).toHaveBeenCalledTimes(1);
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('registers one onCommand listener that dispatches to the panel', () => {
    registerCommands(gestures());
    expect(addListener).toHaveBeenCalledTimes(1);
    listener()('clip-selection', { windowId: 9 });
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 9 });
  });

  it('reports a failed open from the listener instead of leaking the rejection', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    registerCommands(gestures());
    listener()('clip-page', undefined);
    await new Promise((r) => setTimeout(r, 0));
    expect(error).toHaveBeenCalledWith('commands: clip-page:', expect.objectContaining({ name: 'PanelTargetError' }));
    error.mockRestore();
  });
});
