import type { Health, Profile } from '../api/types';
import { checkSettingsPatch, lookupsAllowed, type Settings } from '../models/settings';
import { bindToken, profileFor, tokenFor, type BoundToken, type PickedProfile } from '../server-change';

/** The slice of a `persisted` container the worker services use. */
export interface Store<T> {
  readonly ready: Promise<void>;
  get(): T;
  set(value: T): Promise<void>;
}

/**
 * What pages see of the settings: whether a token is saved for the
 * configured server, never the token.
 */
export interface SettingsView extends Settings {
  instanceName: string;
  serverUrl: string;
  /** In effect: on only when saved on and the server is local. */
  lookupsEnabled: boolean;
  hasToken: boolean;
}

/**
 * A settings change from a page. `token` is write-only and bound to the
 * server origin it is saved with: absent keeps the saved one while the
 * origin stays (a server change clears it), empty removes it.
 */
export interface SettingsPatch extends Partial<Settings> {
  instanceName?: string;
  serverUrl?: string;
  token?: string;
}

export interface SettingsUpdate {
  settings: SettingsView;
  /** The server origin changed and the old token was dropped. */
  tokenCleared: boolean;
}

export type SettingsStores = { [K in keyof Settings]: Store<Settings[K]> } & {
  instanceName: Store<string>;
  serverUrl: Store<string>;
  /** Kept in the session storage area (src/worker/token.ts). */
  token: Store<BoundToken>;
  /** The session's picked profile (src/models/session.ts), dropped with a server change. */
  activeProfile?: Store<PickedProfile | null>;
};

/** FR-15: what "Test connection" found. */
export type ConnectionState = 'connected' | 'unreachable' | 'unauthorized';

/** The server calls the connection test makes, on the saved server with the saved token. */
export interface ConnectionClient {
  health(): Promise<Health>;
  profiles(): Promise<Profile[]>;
}

export interface SettingsDeps {
  /** A client for the saved server and token. */
  connect?: () => Promise<ConnectionClient>;
  /** A new token was saved: retry the captures parked as unauthorized. */
  onTokenSaved?: () => Promise<void>;
}

const FIELDS = [
  'defaultProfile',
  'defaultPipeline',
  'domainAllow',
  'domainDeny',
  'lookupsEnabled',
  'redactEnabled',
  'redactCustom',
  'defaultHighlightStance',
  'defaultStance',
] as const satisfies readonly (keyof Settings)[];

/** A rejected token (401), or one without the scope to list profiles (403). */
function isAuthFailure(e: unknown): boolean {
  const { kind, status } = (e ?? {}) as { kind?: unknown; status?: unknown };
  return kind === 'unauthorized' || (kind === 'rejected' && status === 403);
}

/** Served from the worker: the only place the token is read or written. */
export class SettingsService {
  constructor(
    private readonly stores: SettingsStores,
    private readonly deps: SettingsDeps = {},
  ) {}

  private async ready(): Promise<void> {
    await Promise.all(Object.values(this.stores).map((s: Store<unknown>) => s.ready));
  }

  async get(): Promise<SettingsView> {
    await this.ready();
    const { instanceName, serverUrl, token } = this.stores;
    const fields = Object.fromEntries(FIELDS.map((k) => [k, this.stores[k].get()])) as unknown as Settings;
    return {
      ...fields,
      instanceName: instanceName.get(),
      serverUrl: serverUrl.get(),
      lookupsEnabled: lookupsAllowed({ lookupsEnabled: fields.lookupsEnabled, serverUrl: serverUrl.get() }),
      hasToken: tokenFor(token.get(), serverUrl.get()) !== '',
    };
  }

  /** Refuses an invalid patch whole, before anything is written. */
  async update(patch: SettingsPatch): Promise<SettingsUpdate> {
    const checked = checkSettingsPatch(patch);
    if (!checked.ok) throw new Error(`settings: ${checked.field}: ${checked.reason}`);
    const valid = checked.patch;
    await this.ready();
    const { instanceName, serverUrl, token, activeProfile } = this.stores;
    const next = bindToken(token.get(), valid.serverUrl ?? serverUrl.get(), valid.token);
    // A profile picked on the old server is not carried to the new one (FR-22).
    const picked = activeProfile?.get();
    if (picked && valid.serverUrl !== undefined && profileFor(picked, valid.serverUrl) === null) {
      await activeProfile!.set(null);
    }
    if (valid.instanceName !== undefined) await instanceName.set(valid.instanceName);
    if (valid.serverUrl !== undefined) await serverUrl.set(valid.serverUrl);
    for (const k of FIELDS) {
      if (valid[k] !== undefined) await (this.stores[k] as Store<unknown>).set(valid[k]);
    }
    await token.set(next.bound);
    if (next.bound.token !== '' && valid.token) await this.deps.onTokenSaved?.();
    return { settings: await this.get(), tokenCleared: next.cleared };
  }

  /**
   * Reach the saved server (`/healthz`), then check the token by listing
   * profiles. Every failure maps to a state: auth failures to
   * `unauthorized`, anything else to `unreachable`.
   */
  async testConnection(): Promise<ConnectionState> {
    const { connect } = this.deps;
    if (!connect) throw new Error('settings: no server client');
    const client = await connect();
    try {
      await client.health();
      await client.profiles();
      return 'connected';
    } catch (e) {
      return isAuthFailure(e) ? 'unauthorized' : 'unreachable';
    }
  }
}
