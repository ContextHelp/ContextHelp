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
  /** The window the route is for; absent: whichever sidebar takes it first. */
  windowId?: number;
}

/** The slice of an Exo persisted value the handoff uses. */
export interface RouteStore {
  readonly ready: Promise<void>;
  get(): PendingRoute | null;
  set(value: PendingRoute | null): Promise<void>;
  subscribe(fn: (value: PendingRoute | null) => void): () => void;
}

/**
 * Open each route handed to this sidebar (in `windowId`; undefined when
 * the window is unknown) with `open`, and clear it.
 */
export function followHandoff(
  store: RouteStore,
  windowId: number | undefined,
  open: (path: string) => void,
): () => void {
  let live = true;
  const take = (v: PendingRoute | null) => {
    if (!live || !v) return;
    if (v.windowId !== undefined && windowId !== undefined && v.windowId !== windowId) return;
    if (parsePath(v.path)) open(v.path);
    void store.set(null);
  };
  void store.ready.then(() => take(store.get()));
  const off = store.subscribe(take);
  return () => {
    live = false;
    off();
  };
}
