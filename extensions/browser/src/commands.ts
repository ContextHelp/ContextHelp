// Keyboard commands (declared in exo.config.ts). A clip command opens the
// panel and asks the capture service for a capture of the tab it was
// pressed on; switch-profile opens the panel on its profile list (FR-22).
// A command press is a user gesture: navigate() must open the panel inside
// it, before any await. Chrome opens the panel on the window the command came from;
// Firefox opens its sidebar in the current window.
import { gestureTab, openThenCapture, type Gestures, type Tab } from './gestures';
import type { ExtractKind } from './services/contracts';
import type { Opening } from './services/navigate';

declare const chrome: {
  commands: {
    onCommand: { addListener(cb: (command: string, tab?: Tab) => void): void };
  };
};

export const CLIP_COMMANDS = ['clip-page', 'clip-selection'] as const;
export const SWITCH_PROFILE = 'switch-profile';
export const COMMANDS = [...CLIP_COMMANDS, SWITCH_PROFILE] as const;
type ClipCommand = (typeof CLIP_COMMANDS)[number];

const KIND: Record<ClipCommand, ExtractKind> = { 'clip-page': 'page', 'clip-selection': 'selection' };

function isClip(name: string): name is ClipCommand {
  return (CLIP_COMMANDS as readonly string[]).includes(name);
}

/** What commands need from the worker besides the gestures menus share. */
export interface CommandGestures extends Gestures {
  /** Open the panel at `at`, synchronously, then ask it to open its profile list. */
  openSwitcher(at: Opening): Promise<void>;
}

/**
 * Run one command for the tab it was pressed on. Not async: the panel
 * opens synchronously, while the gesture holds.
 */
export function handleCommand(name: string, pressed: Tab | undefined, g: CommandGestures): Promise<void> {
  const tab = gestureTab(pressed);
  if (name === SWITCH_PROFILE) return g.openSwitcher({ windowId: tab?.windowId });
  if (!isClip(name)) return Promise.resolve();
  return openThenCapture({ windowId: tab?.windowId }, KIND[name], tab, g);
}

/** Register the listener; call at the worker's top level. */
export function registerCommands(g: CommandGestures): void {
  chrome.commands.onCommand.addListener((name, tab) => {
    handleCommand(name, tab, g).catch((err: unknown) => {
      console.error(`commands: ${name}:`, err);
    });
  });
}
