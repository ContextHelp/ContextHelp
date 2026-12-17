import { BUILD } from './env/build.ts';

/** This build's mode (name, default server, whether a custom server is allowed). */
export { BUILD };

// One named instance, like an entry of the CLI's `server.urls`
// ({name, url, token}). Names mirror the Raycast extension preferences.
// The settings themselves live in the worker's own database
// (src/worker/settings-store.ts), the token in the worker's own database
// ctxt-secrets (src/worker/token.ts); pages read both through the settings service.
export const DEFAULT_SERVER_URL = BUILD.serverUrl;
export const DEFAULT_INSTANCE_NAME = BUILD.mode === 'production' ? 'default' : BUILD.badge;
