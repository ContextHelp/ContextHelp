import { createChromeStorageAdapter, persisted } from '@exo/storage';
import { BUILD } from './env/build.ts';

const adapter = createChromeStorageAdapter('local');

/** This build's environment (name, default server, whether a custom server is allowed). */
export { BUILD };

// One named instance, like an entry of the CLI's `server.urls`
// ({name, url, token}). Names mirror the Raycast extension preferences.
export const DEFAULT_SERVER_URL = BUILD.serverUrl;
export const DEFAULT_INSTANCE_NAME = BUILD.env === 'production' ? 'default' : BUILD.badge;

export const instanceName = persisted('instanceName', DEFAULT_INSTANCE_NAME, { adapter });
export const serverUrl = persisted('serverUrl', DEFAULT_SERVER_URL, { adapter });
export const apiToken = persisted('apiToken', '', { adapter });
export const defaultProfile = persisted('defaultProfile', '', { adapter });

export interface Settings {
  instanceName: string;
  serverUrl: string;
  apiToken: string;
  defaultProfile: string;
}
