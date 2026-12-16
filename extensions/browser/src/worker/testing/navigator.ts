/** A real Navigator over a panel and an in-memory route store, for gesture tests. Test-only. */
import { PanelOpener, type PanelLike } from '../../panel';
import type { HandoffStore, PendingRoute, RouteStore, SwitcherRequest, SwitcherStore } from '../../routes/handoff';
import { Navigator, sidebarSurface } from '../navigate';

function memoryStore<T>(): HandoffStore<T> & { writes: Array<T | null> } {
  let value: T | null = null;
  const subs = new Set<(v: T | null) => void>();
  const writes: Array<T | null> = [];
  return {
    writes,
    ready: Promise.resolve(),
    get: () => value,
    set: async (v) => {
      value = v;
      writes.push(v);
      subs.forEach((s) => s(v));
    },
    subscribe: (fn) => (subs.add(fn), () => void subs.delete(fn)),
  };
}

export function memoryRouteStore(): RouteStore & { writes: Array<PendingRoute | null> } {
  return memoryStore<PendingRoute>();
}

export function memorySwitcherStore(): SwitcherStore & { writes: Array<SwitcherRequest | null> } {
  return memoryStore<SwitcherRequest>();
}

export function sidebarNavigator(panel: PanelLike) {
  const store = memoryRouteStore();
  return { navigator: new Navigator(sidebarSurface(new PanelOpener(panel), store)), store };
}
