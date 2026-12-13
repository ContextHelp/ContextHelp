import { createChromeStorageAdapter, persisted } from '@exo/storage';
import type { PendingRoute, RouteStore, SwitcherRequest, SwitcherStore } from './handoff';

/**
 * The route the worker leaves for the sidebar (src/routes/handoff.ts):
 * session storage, so it never touches disk and content scripts cannot
 * read it.
 */
export const pendingRoute: RouteStore = persisted<PendingRoute | null>('sidebarRoute', null, {
  adapter: createChromeStorageAdapter('session'),
});

/** The worker's request to open the profile list (switch-profile command), handed over the same way. */
export const pendingSwitcher: SwitcherStore = persisted<SwitcherRequest | null>('sidebarSwitcher', null, {
  adapter: createChromeStorageAdapter('session'),
});
