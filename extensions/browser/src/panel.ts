// Toolbar behaviour: there is no popup, so a click on the toolbar button
// opens the panel. Exo's panel primitive maps this per browser: Chrome keeps
// a side panel behaviour, Firefox needs an action click listener that
// toggles the sidebar. Firefox drops listeners each time its background
// script unloads, so this runs on every worker start, not only on install.

/**
 * The part of Exo's panel primitive the worker uses. The worker
 * entrypoint passes the live one, so app code stays free of CLI imports.
 */
export interface PanelLike {
  /** Chrome needs a window or tab; Firefox opens in the current window. */
  open(target?: { tabId?: number; windowId?: number }): Promise<void>;
  openOnActionClick(enabled?: boolean): Promise<void>;
}

/** Make the toolbar click open the panel; call at the worker's top level. */
export function registerPanelBehavior(panel: PanelLike): void {
  panel.openOnActionClick().catch((err: unknown) => {
    console.error('panel: set action-click behaviour:', err);
  });
}
