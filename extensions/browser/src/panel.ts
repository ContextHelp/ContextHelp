// Toolbar behaviour: there is no popup, so a click on the toolbar button
// opens the side panel. Chrome keeps the setting, but it is applied again on
// install and on every browser start so a reset profile or an update never
// leaves the button doing nothing.

declare const chrome: {
  sidePanel: { setPanelBehavior(behavior: { openPanelOnActionClick?: boolean }): Promise<void> };
  runtime: {
    onInstalled: { addListener(cb: () => void): void };
    onStartup: { addListener(cb: () => void): void };
  };
};

/** Make the toolbar click open the side panel. */
export function openPanelOnActionClick(): Promise<void> {
  return chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true });
}

function apply(): void {
  openPanelOnActionClick().catch((err: unknown) => {
    console.error('side panel: set action-click behaviour:', err);
  });
}

/** Register the install and startup listeners; call at the worker's top level. */
export function registerPanelBehavior(): void {
  chrome.runtime.onInstalled.addListener(apply);
  chrome.runtime.onStartup.addListener(apply);
}
