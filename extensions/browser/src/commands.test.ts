import configFn from '../exo.config.ts';
import type { ExoConfigFn } from '@exo/cli';
import { COMMANDS, handleCommand, registerCommands } from './commands';

const open = jest.fn<Promise<void>, [{ windowId: number }]>();
const addListener = jest.fn();

beforeEach(() => {
  open.mockReset().mockResolvedValue(undefined);
  addListener.mockReset();
  (globalThis as { chrome?: unknown }).chrome = {
    sidePanel: { open },
    commands: { onCommand: { addListener } },
  };
});

afterAll(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
});

describe('commands', () => {
  it('handles exactly the commands the manifest declares', async () => {
    const vars = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' };
    const c = await (configFn as ExoConfigFn)({ mode: 'production', env: vars, publicEnv: vars as never });
    expect(Object.keys(c.manifest?.commands as object).sort()).toEqual([...COMMANDS].sort());
  });

  it.each(COMMANDS)('%s opens the side panel on the window it was pressed in', async (name) => {
    await handleCommand(name, { windowId: 7 });
    expect(open).toHaveBeenCalledWith({ windowId: 7 });
  });

  it('ignores an unknown command', async () => {
    await handleCommand('nope', { windowId: 7 });
    expect(open).not.toHaveBeenCalled();
  });

  it('ignores a command without a window', async () => {
    await handleCommand('clip-page', undefined);
    expect(open).not.toHaveBeenCalled();
  });

  it('opens the panel synchronously, inside the user gesture', () => {
    void handleCommand('clip-page', { windowId: 3 });
    expect(open).toHaveBeenCalledTimes(1);
  });

  it('registers one onCommand listener that dispatches', () => {
    registerCommands();
    expect(addListener).toHaveBeenCalledTimes(1);
    const listener = addListener.mock.calls[0][0] as (c: string, t?: { windowId?: number }) => void;
    listener('clip-selection', { windowId: 9 });
    expect(open).toHaveBeenCalledWith({ windowId: 9 });
  });
});
