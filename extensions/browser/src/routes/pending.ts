import { createChromeStorageAdapter, persisted } from '@exo/storage';
import type { PendingRoute, RouteStore } from './handoff';

/**
 * The route the worker leaves for the sidebar (src/routes/handoff.ts):
 * session storage, so it never touches disk and content scripts cannot
 * read it.
 */
export const pendingRoute: RouteStore = persisted<PendingRoute | null>('sidebarRoute', null, {
  adapter: createChromeStorageAdapter('session'),
});
