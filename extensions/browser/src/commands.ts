// Keyboard commands (declared in exo.config.ts). Until the clip flows land
// in the worker, every command opens the panel, where the capture form
// lives. A command press is a user gesture: the panel must open inside it,
// before any await. Chrome opens the panel on the window the command came
// from; Firefox opens its sidebar in the current window.
import type { PanelLike } from './panel';

declare const chrome: {
  commands: {
    onCommand: { addListener(cb: (command: string, tab?: { windowId?: number }) => void): void };
  };
};

export const COMMANDS = ['clip-page', 'clip-selection'] as const;
export type CommandName = (typeof COMMANDS)[number];

function isCommand(name: string): name is CommandName {
  return (COMMANDS as readonly string[]).includes(name);
}

/**
 * Run one command for the tab it was pressed on. Not async: the panel
 * opens synchronously, while the gesture holds.
 */
export function handleCommand(name: string, tab: { windowId?: number } | undefined, panel: PanelLike): Promise<void> {
  if (!isCommand(name)) return Promise.resolve();
  return panel.open({ windowId: tab?.windowId });
}

/** Register the listener; call at the worker's top level. */
export function registerCommands(panel: PanelLike): void {
  chrome.commands.onCommand.addListener((name, tab) => {
    handleCommand(name, tab, panel).catch((err: unknown) => {
      console.error(`panel: open from command ${name}:`, err);
    });
  });
}
