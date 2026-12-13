/**
 * How the worker hands a route to the sidebar. The panel opens inside the
 * user gesture and cannot carry a path on both browsers, so the worker
 * leaves the route in session storage (memory only, not readable from
 * content scripts) and the sidebar takes it: once on load, then on every
 * change while open. A taken route is cleared, so a later toolbar click
 * opens the start view, not a stale route.
 */
import { parsePath } from './targets';

export interface PendingRoute {
  path: string;
  /** The window the route is for; absent: only a sidebar that does not know its own window takes it. */
  windowId?: number;
}

/** The slice of an Exo persisted value a handoff uses. */
export interface HandoffStore<T> {
  readonly ready: Promise<void>;
  get(): T | null;
  set(value: T | null): Promise<void>;
  subscribe(fn: (value: T | null) => void): () => void;
}

export type RouteStore = HandoffStore<PendingRoute>;

/**
 * The worker asking the sidebar to open its profile list (the
 * switch-profile command, FR-22), handed over like a route.
 */
export interface SwitcherRequest {
  /** The window the request is for; absent: only a sidebar that does not know its own window takes it. */
  windowId?: number;
  /** When it was asked (ms): two presses are two changes of the stored value. */
  at: number;
}

export type SwitcherStore = HandoffStore<SwitcherRequest>;

/**
 * Take each value handed to this sidebar (in `windowId`; undefined when
 * the window is unknown) with `take`, and clear it. A value is taken only
 * where the window ids are equal, both unknown included, so it never
 * crosses windows. A value with no window that reaches a sidebar knowing
 * its window is cleared untaken; another window's value is left for it.
 */
export function followHandoffOf<T extends { windowId?: number }>(
  store: HandoffStore<T>,
  windowId: number | undefined,
  take: (value: T) => void,
): () => void {
  let live = true;
  const onValue = (v: T | null) => {
    if (!live || !v) return;
    if (v.windowId !== windowId) {
      if (v.windowId === undefined) void store.set(null);
      return;
    }
    take(v);
    void store.set(null);
  };
  void store.ready.then(() => onValue(store.get()));
  const off = store.subscribe(onValue);
  return () => {
    live = false;
    off();
  };
}

/** Open each route handed to this sidebar with `open` (see followHandoffOf); an unknown path is dropped. */
export function followHandoff(
  store: RouteStore,
  windowId: number | undefined,
  open: (path: string) => void,
): () => void {
  return followHandoffOf(store, windowId, (v) => {
    if (parsePath(v.path)) open(v.path);
  });
}
