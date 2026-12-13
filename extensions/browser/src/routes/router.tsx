import { createContext, useContext, useSyncExternalStore, type ReactNode } from 'react';
import type { RouteHistory } from './history';
import { parsePath, toPath, type Target } from './targets';

const HistoryContext = createContext<RouteHistory | null>(null);

/** One router for a subtree; the surface chooses the history (memory or hash). */
export function RouterProvider({ history, children }: { history: RouteHistory; children: ReactNode }) {
  return <HistoryContext.Provider value={history}>{children}</HistoryContext.Provider>;
}

export function useHistory(): RouteHistory {
  const h = useContext(HistoryContext);
  if (!h) throw new Error('route hooks must be used inside a RouterProvider');
  return h;
}

/** The current path, re-read on every history change. */
export function useLocation(): string {
  const h = useHistory();
  return useSyncExternalStore(h.subscribe, h.location, h.location);
}

/** The current target; null when the path names no route. */
export function useRoute(): Target | null {
  return parsePath(useLocation());
}

/**
 * Open a target in this surface. Route components use it for links inside
 * the surface; opening a target elsewhere goes through the worker's
 * navigate service.
 */
export function useNavigate(): (target: Target) => void {
  const h = useHistory();
  return (target) => h.push(toPath(target));
}
