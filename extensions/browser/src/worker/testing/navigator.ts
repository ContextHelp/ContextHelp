/** A real Navigator over a panel and an in-memory route store, for gesture tests. Test-only. */
import type { PanelLike } from '../../panel';
import type { PendingRoute, RouteStore } from '../../routes/handoff';
import { Navigator, sidebarSurface } from '../navigate';

export function memoryRouteStore(): RouteStore & { writes: Array<PendingRoute | null> } {
  let value: PendingRoute | null = null;
  const subs = new Set<(v: PendingRoute | null) => void>();
  const writes: Array<PendingRoute | null> = [];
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

export function sidebarNavigator(panel: PanelLike) {
  const store = memoryRouteStore();
  return { navigator: new Navigator(sidebarSurface(panel, store)), store };
}
