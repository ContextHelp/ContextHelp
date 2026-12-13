// Keyboard commands (declared in exo.config.ts). A command opens the panel
// and asks the capture service for a capture of the tab it was pressed on.
// A command press is a user gesture: navigate() must open the panel inside
// it, before any await. Chrome opens the panel on the window the command came from;
// Firefox opens its sidebar in the current window.
import { gestureTab, openThenCapture, type Gestures, type Tab } from './gestures';
import type { ExtractKind } from './services/contracts';

declare const chrome: {
  commands: {
    onCommand: { addListener(cb: (command: string, tab?: Tab) => void): void };
  };
};

export const COMMANDS = ['clip-page', 'clip-selection'] as const;
export type CommandName = (typeof COMMANDS)[number];

const KIND: Record<CommandName, ExtractKind> = { 'clip-page': 'page', 'clip-selection': 'selection' };

function isCommand(name: string): name is CommandName {
  return (COMMANDS as readonly string[]).includes(name);
}

/**
 * Run one command for the tab it was pressed on. Not async: navigate()
 * opens the panel synchronously, while the gesture holds.
 */
export function handleCommand(name: string, pressed: Tab | undefined, g: Gestures): Promise<void> {
  if (!isCommand(name)) return Promise.resolve();
  const tab = gestureTab(pressed);
  return openThenCapture({ windowId: tab?.windowId }, KIND[name], tab, g);
}

/** Register the listener; call at the worker's top level. */
export function registerCommands(g: Gestures): void {
  chrome.commands.onCommand.addListener((name, tab) => {
    handleCommand(name, tab, g).catch((err: unknown) => {
      console.error(`commands: ${name}:`, err);
    });
  });
}
