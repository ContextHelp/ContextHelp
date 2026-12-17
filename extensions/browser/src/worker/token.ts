import { createIndexedDbAdapter, persisted } from '@exo/storage';
import { NO_TOKEN, type BoundToken } from '../server-change';

/** The worker's own database for the API token: nothing else is kept in it. */
export const SECRETS_DATABASE = 'ctxt-secrets';

/**
 * The API token and the server origin it was saved for. Worker only:
 * content scripts and extension pages never import this module
 * (src/token-isolation.test.ts); they reach the server and the settings
 * through worker services (src/services/).
 *
 * Kept in the worker's own IndexedDB database ctxt-secrets, never in a
 * storage area: content scripts get the page's indexedDB, so they cannot
 * open it. On disk, unencrypted, in the browser profile; kept across worker
 * restarts, extension reload and update, and browser restart. Cleared when
 * the server origin changes (before the new server is written) and by
 * Forget token, which is not secure erasure (ADR-092 rule 10).
 */
export const apiToken = persisted<BoundToken>('apiToken', NO_TOKEN, {
  adapter: createIndexedDbAdapter({ database: SECRETS_DATABASE }),
});
