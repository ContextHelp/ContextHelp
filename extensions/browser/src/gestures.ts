// What a user gesture (a command, a menu click) does in the worker: navigate
// to the capture form (navigate() opens the panel while the gesture holds),
// then ask the capture service for a capture. A selection gesture first asks
// the tab to open the in-page card, which stages the selection itself; only
// when no card opens does the worker capture the selection directly.
//
// Opening the panel needs a live user action, so navigate() is called first
// and synchronously:
// Chrome, https://developer.chrome.com/docs/extensions/reference/api/sidePanel
// (sidePanel.open): "This may only be called in response to a user action."
// The same page lists a context menu among the user interactions.
// Firefox, https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/sidebarAction/open:
// "You can only call this function from inside the handler for a user action."
import { HOME } from './routes/targets';
import { isNotImplemented, type CaptureService, type ExtractKind } from './services/contracts';
import type { NavigateService, Opening } from './services/navigate';

declare const chrome: {
  tabs: { query(q: { active: boolean; lastFocusedWindow: boolean }): Promise<Array<{ id?: number }>> };
};

/** The tab a gesture came from, as the browser passes it. */
export interface Tab {
  id?: number;
  windowId?: number;
}

export interface Gestures {
  /** The worker's navigate service: the one way a gesture opens a view. */
  navigate: NavigateService['navigate'];
  capture: Pick<CaptureService, 'request'>;
  /** The focused window's active tab, for a gesture that came without one. */
  activeTabId(): Promise<number | undefined>;
  /**
   * The in-page card of a tab: asks the tab to open it for its current
   * selection (no data sent); false when no card opened.
   */
  card: { open(tabId: number): Promise<boolean> };
}

/** chrome.tabs.TAB_ID_NONE and chrome.windows.WINDOW_ID_NONE share this value. */
const ID_NONE = -1;

/**
 * The tab as the browser passed it, with "none" ids (-1, sent for a gesture
 * from a context with no tab or window) dropped: navigate() refuses -1, and
 * an absent id falls back as if the browser had passed none.
 */
export function gestureTab(tab: Tab | undefined): Tab | undefined {
  if (!tab) return undefined;
  const known = (id: number | undefined) => (id === undefined || id === ID_NONE ? undefined : id);
  const id = known(tab.id);
  const windowId = known(tab.windowId);
  return { ...(id !== undefined ? { id } : {}), ...(windowId !== undefined ? { windowId } : {}) };
}

/** The focused window's active tab. Needs no permission: only the id is read. */
export async function activeTabId(): Promise<number | undefined> {
  const [tab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
  return tab?.id;
}

/**
 * Open the capture form for `at`, synchronously, then request a `kind` capture
 * of `tab` (the active tab when the gesture carried none). For a selection,
 * the tab's in-page card is asked first; when it opens, the card stages and
 * nothing is requested here. A capture the worker does not do yet is no
 * failure; anything else rejects.
 */
export function openThenCapture(
  at: Opening,
  kind: ExtractKind,
  tab: Tab | undefined,
  g: Gestures,
): Promise<void> {
  const opened = g.navigate(HOME, at);
  const captured = (async () => {
    const tabId = tab?.id ?? (await g.activeTabId());
    if (tabId === undefined) return;
    if (kind === 'selection' && (await g.card.open(tabId))) return;
    try {
      await g.capture.request({ kind, tabId, meta: {} });
    } catch (err) {
      if (!isNotImplemented(err)) throw err;
    }
  })();
  return Promise.all([opened, captured]).then(() => undefined);
}
