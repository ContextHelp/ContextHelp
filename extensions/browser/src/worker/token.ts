import { createChromeStorageAdapter, persisted } from '@exo/storage';

/**
 * The API token. Worker only: content scripts and extension pages never
 * import this module (src/token-isolation.test.ts). On Firefox any
 * extension context can read storage.local, so the boundary is that no
 * page or content-script code path reads it; pages reach the server and
 * the settings through worker services (src/services/).
 */
export const apiToken = persisted('apiToken', '', { adapter: createChromeStorageAdapter('local') });
