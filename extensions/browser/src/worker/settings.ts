import { tokenToSave } from '../server-change';

/** The slice of a `persisted` container the worker services use. */
export interface Store<T> {
  readonly ready: Promise<void>;
  get(): T;
  set(value: T): Promise<void>;
}

/** What pages see of the settings: whether a token is saved, never the token. */
export interface SettingsView {
  instanceName: string;
  serverUrl: string;
  defaultProfile: string;
  hasToken: boolean;
}

/**
 * A settings change from a page. `token` is write-only: absent keeps the
 * saved one (unless the server origin changes), empty removes it.
 */
export interface SettingsPatch {
  instanceName?: string;
  serverUrl?: string;
  defaultProfile?: string;
  token?: string;
}

export interface SettingsUpdate {
  settings: SettingsView;
  /** The server origin changed and the old token was dropped. */
  tokenCleared: boolean;
}

export interface SettingsStores {
  instanceName: Store<string>;
  serverUrl: Store<string>;
  defaultProfile: Store<string>;
  token: Store<string>;
}

/** Served from the worker: the only place the token is read or written. */
export class SettingsService {
  constructor(private readonly stores: SettingsStores) {}

  async get(): Promise<SettingsView> {
    const { instanceName, serverUrl, defaultProfile, token } = this.stores;
    await Promise.all([instanceName.ready, serverUrl.ready, defaultProfile.ready, token.ready]);
    return {
      instanceName: instanceName.get(),
      serverUrl: serverUrl.get(),
      defaultProfile: defaultProfile.get(),
      hasToken: token.get() !== '',
    };
  }

  async update(patch: SettingsPatch): Promise<SettingsUpdate> {
    const { instanceName, serverUrl, defaultProfile, token } = this.stores;
    await Promise.all([serverUrl.ready, token.ready]);
    const saved = { url: serverUrl.get(), token: token.get() };
    const next = tokenToSave(saved, { url: patch.serverUrl ?? saved.url, token: patch.token ?? saved.token });
    if (patch.instanceName !== undefined) await instanceName.set(patch.instanceName);
    if (patch.serverUrl !== undefined) await serverUrl.set(patch.serverUrl);
    if (patch.defaultProfile !== undefined) await defaultProfile.set(patch.defaultProfile);
    await token.set(next.token);
    return { settings: await this.get(), tokenCleared: next.cleared };
  }
}
