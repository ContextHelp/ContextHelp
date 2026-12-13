// What a user gesture (a command, a menu click) does in the worker: open the
// panel while the gesture holds, then ask the capture service for a capture.
//
// Opening the panel needs a live user action, so it is called first and
// synchronously:
// Chrome, https://developer.chrome.com/docs/extensions/reference/api/sidePanel
// (sidePanel.open): "This may only be called in response to a user action."
// The same page lists a context menu among the user interactions.
// Firefox, https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/sidebarAction/open:
// "You can only call this function from inside the handler for a user action."
import type { PanelLike } from './panel';
import { isNotImplemented, type CaptureService, type ExtractKind } from './services/contracts';

declare const chrome: {
  tabs: { query(q: { active: boolean; lastFocusedWindow: boolean }): Promise<Array<{ id?: number }>> };
};

/** The tab a gesture came from, as the browser passes it. */
export interface Tab {
  id?: number;
  windowId?: number;
}

export interface Gestures {
  panel: PanelLike;
  capture: Pick<CaptureService, 'request'>;
  /** The focused window's active tab, for a gesture that came without one. */
  activeTabId(): Promise<number | undefined>;
}

/** The focused window's active tab. Needs no permission: only the id is read. */
export async function activeTabId(): Promise<number | undefined> {
  const [tab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
  return tab?.id;
}

/**
 * Open the panel at `target`, synchronously, then request a `kind` capture
 * of `tab` (the active tab when the gesture carried none). A capture the
 * worker does not do yet is no failure; anything else rejects.
 */
export function openThenCapture(
  target: { tabId?: number; windowId?: number },
  kind: ExtractKind,
  tab: Tab | undefined,
  g: Gestures,
): Promise<void> {
  const opened = g.panel.open(target);
  const captured = (async () => {
    const tabId = tab?.id ?? (await g.activeTabId());
    if (tabId === undefined) return;
    try {
      await g.capture.request({ kind, tabId, meta: {} });
    } catch (err) {
      if (!isNotImplemented(err)) throw err;
    }
  })();
  return Promise.all([opened, captured]).then(() => undefined);
}
