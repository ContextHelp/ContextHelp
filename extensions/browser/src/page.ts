import type { FollowedWindow } from './followed-window';
import { isCapturable, normalizeUrl } from './url/normalize';

// Minimal typing for the extension APIs used here.
type Listener<A extends unknown[]> = { addListener(cb: (...a: A) => void): void; removeListener(cb: (...a: A) => void): void };
declare const chrome: {
  tabs: {
    query(
      q: { active: true; currentWindow: true } | { active: true; windowId: number },
    ): Promise<Array<{ id?: number; url?: string; title?: string }>>;
    onActivated: Listener<[{ tabId: number; windowId: number }]>;
    onUpdated: Listener<[number, { url?: string; title?: string; status?: string }]>;
  };
};

export interface Page {
  /** The tab, for a capture request; absent when the browser names none. */
  tabId?: number;
  title: string;
  /** Raw tab URL, shown as-is. */
  url: string;
  /** Set only for a page that can be captured. The worker reads the URL it sends from the tab itself. */
  captureUrl?: string;
}

/**
 * The active tab of `windowId`, else of this page's window. `url`/`title`
 * need the derived `activeTab` grant or host access for the site.
 */
export async function activePage(windowId?: number): Promise<Page> {
  const [tab] = await chrome.tabs.query(windowId === undefined ? { active: true, currentWindow: true } : { active: true, windowId });
  const url = tab?.url ?? '';
  return {
    ...(tab?.id !== undefined && tab.id >= 0 ? { tabId: tab.id } : {}),
    title: tab?.title ?? '',
    url,
    captureUrl: isCapturable(url) ? normalizeUrl(url) : undefined,
  };
}

/**
 * Call `onChange` when another tab becomes active or a tab's URL or title
 * changes; the caller reads `activePage()` again. Returns the unsubscribe.
 */
export function watchActivePage(onChange: () => void): () => void {
  const activated = () => onChange();
  const updated = (_: number, info: { url?: string; title?: string }) => {
    if (info.url !== undefined || info.title !== undefined) onChange();
  };
  chrome.tabs.onActivated.addListener(activated);
  chrome.tabs.onUpdated.addListener(updated);
  return () => {
    chrome.tabs.onActivated.removeListener(activated);
    chrome.tabs.onUpdated.removeListener(updated);
  };
}

/**
 * The active page of the window the sidebar follows (src/followed-window.ts):
 * read in that window, and watched for tab changes and for the window
 * itself changing.
 */
export function pageIn(w: Pick<FollowedWindow, 'get' | 'subscribe'>): {
  activePage(): Promise<Page>;
  watchActivePage(onChange: () => void): () => void;
} {
  return {
    activePage: () => activePage(w.get()),
    watchActivePage(onChange) {
      const offTab = watchActivePage(onChange);
      const offWindow = w.subscribe(onChange);
      return () => {
        offTab();
        offWindow();
      };
    },
  };
}
