// Keyboard commands (declared in exo.config.ts). Until the clip flows land
// in the worker, every command opens the side panel, where the capture form
// lives. A command press is a user gesture: `sidePanel.open` must run inside
// it, before any await.

declare const chrome: {
  sidePanel: { open(options: { windowId: number }): Promise<void> };
  commands: {
    onCommand: { addListener(cb: (command: string, tab?: { windowId?: number }) => void): void };
  };
};

export const COMMANDS = ['clip-page', 'clip-selection'] as const;
export type CommandName = (typeof COMMANDS)[number];

function isCommand(name: string): name is CommandName {
  return (COMMANDS as readonly string[]).includes(name);
}

/** Run one command for the tab it was pressed on. */
export async function handleCommand(name: string, tab?: { windowId?: number }): Promise<void> {
  if (!isCommand(name) || tab?.windowId === undefined) return;
  await chrome.sidePanel.open({ windowId: tab.windowId });
}

/** Register the listener; call at the service worker's top level. */
export function registerCommands(): void {
  chrome.commands.onCommand.addListener((name, tab) => {
    void handleCommand(name, tab);
  });
}
