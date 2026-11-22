import { createChromeStorageAdapter, persisted } from '@exo/storage';

const adapter = createChromeStorageAdapter('local');

// Names mirror the Raycast extension preferences.
export const DEFAULT_SERVER_URL = 'http://127.0.0.1:8080';

export const serverUrl = persisted('serverUrl', DEFAULT_SERVER_URL, { adapter });
export const apiToken = persisted('apiToken', '', { adapter });
export const defaultProfile = persisted('defaultProfile', '', { adapter });

export interface Settings {
  serverUrl: string;
  apiToken: string;
  defaultProfile: string;
}
