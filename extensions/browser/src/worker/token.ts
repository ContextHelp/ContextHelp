import { createChromeStorageAdapter, persisted } from '@exo/storage';
import { NO_TOKEN, type BoundToken } from '../server-change';

/**
 * The API token and the server origin it was saved for. Worker only:
 * content scripts and extension pages never import this module
 * (src/token-isolation.test.ts); they reach the server and the settings
 * through worker services (src/services/).
 *
 * Kept in the session storage area, never local or sync: held in memory,
 * cleared when the browser restarts (the user enters it again), and closed
 * to content scripts by default. Nothing calls setAccessLevel on it
 * (src/worker/start.test.ts).
 */
export const apiToken = persisted<BoundToken>('apiToken', NO_TOKEN, { adapter: createChromeStorageAdapter('session') });
