import { isCapturable, normalizeUrl } from './url/normalize';

// Minimal typing for the one extension API used here.
declare const chrome: {
  tabs: {
    query(q: { active: boolean; currentWindow: boolean }): Promise<Array<{ url?: string; title?: string }>>;
  };
};

export interface Page {
  title: string;
  /** Raw tab URL, shown as-is. */
  url: string;
  /** Sent to the server; undefined when the page cannot be captured. */
  captureUrl?: string;
}

/** The active tab. `url`/`title` need the derived `activeTab` grant. */
export async function activePage(): Promise<Page> {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  const url = tab?.url ?? '';
  return {
    title: tab?.title ?? '',
    url,
    captureUrl: isCapturable(url) ? normalizeUrl(url) : undefined,
  };
}
