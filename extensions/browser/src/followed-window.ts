// Which browser window the sidebar page acts on. In the side panel
// (Firefox: sidebar) that is the window it sits in, as before. Opened as a
// popup window or a tab instead (src/open-in.ts, or Exo's fallback when the
// native panel fails), its own window holds only itself, so it follows the
// last focused normal window: "this page", the capture form's tab, page
// reads and the routes a gesture hands over are all about that window's
// active tab, and move when the user focuses another normal window. Popup
// windows (ctxt's own included) and private windows are never followed.
import { useSyncExternalStore } from 'react';

/** The id browsers report when no window has focus. */
export const WINDOW_ID_NONE = -1;

/** A window as the browser reports it. */
export interface BrowserWindow {
  id?: number;
  type?: string;
  incognito?: boolean;
}

type Listener<A extends unknown[]> = {
  addListener(cb: (...a: A) => void): void;
  removeListener(cb: (...a: A) => void): void;
};

/** The slices of `windows` and `tabs` the sidebar page reads. */
export interface WindowApis {
  windows: {
    getCurrent(): Promise<BrowserWindow>;
    getLastFocused(q: { windowTypes: ['normal'] }): Promise<BrowserWindow>;
    get(id: number): Promise<BrowserWindow>;
    onFocusChanged: Listener<[number]>;
    onRemoved: Listener<[number]>;
  };
  /** `getCurrent` names a tab only for a page in a tab: a popup window or a tab, never the side panel. */
  tabs: { getCurrent(): Promise<{ id?: number } | undefined> };
}

/** The window the sidebar acts on now; undefined when there is none it may follow. */
export interface FollowedWindow {
  get(): number | undefined;
  /** Calls back when the window changes; returns the unsubscribe. */
  subscribe(onChange: () => void): () => void;
}

/** A window the sidebar may follow: a normal, non-private one. */
const followable = (w: BrowserWindow | undefined): number | undefined =>
  w?.type === 'normal' && !w.incognito && typeof w.id === 'number' && w.id >= 0 ? w.id : undefined;

const lastFocusedNormal = (apis: WindowApis) =>
  apis.windows.getLastFocused({ windowTypes: ['normal'] }).then(followable, () => undefined);

/**
 * The window this page acts on (see the file comment). A side panel's is
 * fixed; a popup window's or tab's follows focus: a focus change is read
 * back from the browser, and when answers cross, the latest focus wins.
 * Closing the followed window falls back to the last focused normal one.
 */
export async function followWindow(apis: WindowApis): Promise<FollowedWindow> {
  const own = await apis.windows.getCurrent().catch((): BrowserWindow => ({}));
  const inTab = (await apis.tabs.getCurrent().catch(() => undefined)) !== undefined;
  if (!inTab) {
    const id = typeof own.id === 'number' ? own.id : undefined;
    return { get: () => id, subscribe: () => () => undefined };
  }

  let current = await lastFocusedNormal(apis);
  const subscribers = new Set<() => void>();
  // Bumped on every focus event and close; an answer older than the
  // newest one applied is dropped.
  let seq = 0;
  let applied = 0;
  const set = (id: number | undefined, at: number) => {
    if (at < applied) return;
    applied = at;
    if (id === current) return;
    current = id;
    subscribers.forEach((fn) => fn());
  };

  apis.windows.onFocusChanged.addListener((id) => {
    if (id === WINDOW_ID_NONE || id === own.id) return;
    const at = ++seq;
    apis.windows.get(id).then(
      (w) => {
        const next = followable(w);
        if (next !== undefined) set(next, at);
      },
      () => undefined,
    );
  });
  apis.windows.onRemoved.addListener((id) => {
    if (id !== current) return;
    const at = ++seq;
    void lastFocusedNormal(apis).then((next) => set(next === id ? undefined : next, at));
  });

  return {
    get: () => current,
    subscribe(onChange) {
      subscribers.add(onChange);
      return () => void subscribers.delete(onChange);
    },
  };
}

/** The followed window's id, re-rendered when it changes. */
export function useFollowedWindow(w: FollowedWindow): number | undefined {
  return useSyncExternalStore(w.subscribe, w.get, w.get);
}
