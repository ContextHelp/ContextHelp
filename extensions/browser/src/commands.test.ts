import configFn from '../exo.config.ts';
import type { ExoConfigFn } from '@exo/cli';
import { createPanel, type PanelSeam, type PanelTarget } from '@exo/cli/panel';
import { COMMANDS, handleCommand, registerCommands } from './commands';

type Tab = { windowId?: number };
type CommandListener = (c: string, t?: Tab) => void;

// Chrome-shaped panel: sidePanel.open needs a window or tab.
const sideOpen = jest.fn<Promise<void>, [PanelTarget]>();
const chromePanel = createPanel({ sidePanel: { open: sideOpen, setPanelBehavior: jest.fn() } });

// Firefox-shaped panel: sidebarAction.open opens in the current window.
const sidebarOpen = jest.fn<Promise<void>, []>();
const firefoxSeam: PanelSeam = { sidebarAction: { open: sidebarOpen, close: jest.fn(), toggle: jest.fn() } };
const firefoxPanel = createPanel(firefoxSeam);

const addListener = jest.fn<void, [CommandListener]>();

beforeEach(() => {
  sideOpen.mockReset().mockResolvedValue(undefined);
  sidebarOpen.mockReset().mockResolvedValue(undefined);
  addListener.mockReset();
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

  it.each(COMMANDS)('chrome: %s opens the side panel on the window it was pressed in', async (name) => {
    await handleCommand(name, { windowId: 7 }, chromePanel);
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 7 });
  });

  it.each(COMMANDS)('firefox: %s opens the sidebar', async (name) => {
    await handleCommand(name, { windowId: 7 }, firefoxPanel);
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('firefox: opens the sidebar even when no tab came with the command', async () => {
    await handleCommand('clip-page', undefined, firefoxPanel);
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('ignores an unknown command', async () => {
    await handleCommand('nope', { windowId: 7 }, chromePanel);
    await handleCommand('nope', { windowId: 7 }, firefoxPanel);
    expect(sideOpen).not.toHaveBeenCalled();
    expect(sidebarOpen).not.toHaveBeenCalled();
  });

  it('chrome: rejects a command without a window, opening nothing', async () => {
    await expect(handleCommand('clip-page', undefined, chromePanel)).rejects.toMatchObject({ name: 'PanelTargetError' });
    expect(sideOpen).not.toHaveBeenCalled();
  });

  it('opens the panel synchronously, inside the user gesture', () => {
    void handleCommand('clip-page', { windowId: 3 }, chromePanel);
    void handleCommand('clip-page', { windowId: 3 }, firefoxPanel);
    expect(sideOpen).toHaveBeenCalledTimes(1);
    expect(sidebarOpen).toHaveBeenCalledTimes(1);
  });

  it('registers one onCommand listener that dispatches to the panel', () => {
    registerCommands(chromePanel);
    expect(addListener).toHaveBeenCalledTimes(1);
    listener()('clip-selection', { windowId: 9 });
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 9 });
  });

  it('reports a failed open from the listener instead of leaking the rejection', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    registerCommands(chromePanel);
    listener()('clip-page', undefined);
    await new Promise((r) => setTimeout(r, 0));
    expect(error).toHaveBeenCalledWith('panel: open from command clip-page:', expect.objectContaining({ name: 'PanelTargetError' }));
    error.mockRestore();
  });
});
