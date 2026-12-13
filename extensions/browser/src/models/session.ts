import { createChromeStorageAdapter, persisted } from '@exo/storage';
import type { PickedProfile } from '../server-change';

/**
 * The profile picked in the sidebar for this browser session (FR-22); null
 * while none is picked, so the options default applies. Bound to the server
 * it was picked on (`profileFor`, src/server-change.ts) and dropped when
 * options change the server (src/worker/settings.ts), as the token is: a
 * slug often names a client and never goes to another server. Worker only:
 * pages read and switch it through the session service
 * (src/services/session.ts), content scripts never see it
 * (src/token-isolation.test.ts).
 *
 * Kept in the session storage area: held in memory, kept across worker
 * restarts and sidebar reopening, cleared when the browser restarts, and
 * closed to content scripts by default. Nothing calls setAccessLevel on it
 * (src/worker/start.test.ts).
 */
export const activeProfile = persisted<PickedProfile | null>('activeProfile', null, {
  adapter: createChromeStorageAdapter('session'),
});
