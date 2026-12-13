import { createChromeStorageAdapter, persisted } from '@exo/storage';
import { BUILD } from './env/build.ts';
import type { Stance } from './models/captures.ts';
import { HIGHLIGHT_STANCE_KEY, SETTINGS_DEFAULTS as D } from './models/settings.ts';

const adapter = createChromeStorageAdapter('local');

/** This build's mode (name, default server, whether a custom server is allowed). */
export { BUILD };

// One named instance, like an entry of the CLI's `server.urls`
// ({name, url, token}). Names mirror the Raycast extension preferences.
// The token is not here: it lives in the worker (src/worker/token.ts).
export const DEFAULT_SERVER_URL = BUILD.serverUrl;
export const DEFAULT_INSTANCE_NAME = BUILD.mode === 'production' ? 'default' : BUILD.badge;

export const instanceName = persisted('instanceName', DEFAULT_INSTANCE_NAME, { adapter });
export const serverUrl = persisted('serverUrl', DEFAULT_SERVER_URL, { adapter });
export const defaultProfile = persisted('defaultProfile', D.defaultProfile, { adapter });
export const defaultPipeline = persisted('defaultPipeline', D.defaultPipeline, { adapter });
export const domainAllow = persisted<string[]>('domainAllow', [...D.domainAllow], { adapter });
export const domainDeny = persisted<string[]>('domainDeny', [...D.domainDeny], { adapter });
export const lookupsEnabled = persisted('lookupsEnabled', D.lookupsEnabled, { adapter });
export const redactEnabled = persisted('redactEnabled', D.redactEnabled, { adapter });
export const redactCustom = persisted<string[]>('redactCustom', [...D.redactCustom], { adapter });
export const defaultHighlightStance = persisted<Stance | null>(HIGHLIGHT_STANCE_KEY, D.defaultHighlightStance, {
  adapter,
});
export const defaultStance = persisted<Stance | null>('defaultStance', D.defaultStance, { adapter });

