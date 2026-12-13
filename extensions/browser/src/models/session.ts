import { createChromeStorageAdapter, persisted } from '@exo/storage';

/**
 * The profile picked in the sidebar for this browser session (FR-22); null
 * while none is picked, so the options default applies. Worker only: pages
 * read and switch it through the session service (src/services/session.ts),
 * content scripts never see it (src/token-isolation.test.ts).
 *
 * Kept in the session storage area: held in memory, kept across worker
 * restarts and sidebar reopening, cleared when the browser restarts, and
 * closed to content scripts by default. Nothing calls setAccessLevel on it
 * (src/worker/start.test.ts).
 */
export const activeProfile = persisted<string | null>('activeProfile', null, {
  adapter: createChromeStorageAdapter('session'),
});
