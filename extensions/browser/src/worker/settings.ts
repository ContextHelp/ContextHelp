import type { Health, Profile } from '../api/types';
import {
  SETTINGS_DEFAULTS,
  SETTING_FIELDS,
  checkSettingsPatch,
  lookupsAllowed,
  type FieldView,
  type StoredSettings,
} from '../models/settings';
import { NO_TOKEN, bindToken, profileFor, tokenFor, type BoundToken, type PickedProfile } from '../server-change';
import { stampMeta, type Read, type SettingsStoreSet, type StanceStyleStore } from './settings-store';
import { STANCE_STYLE_DEFAULT, isStanceStyle, type StanceStyle } from '../ui/stance';

/** The slice of a `persisted` container the worker services use (the token and the session pick). */
export interface Store<T> {
  readonly ready: Promise<void>;
  get(): T;
  set(value: T): Promise<void>;
}

/**
 * What pages see of the settings: each field's value only when the worker
 * could read it (no default for a failed one, so a page has nothing to
 * write back), and whether a token is saved for the configured server,
 * never the token.
 */
export type SettingsView = { [K in keyof StoredSettings]: FieldView<StoredSettings[K]> } & {
  /** In effect: ok and on only when saved on and the server is local; failed when either failed. */
  lookupsEnabled: FieldView<boolean>;
  /** False while the server setting has failed. */
  hasToken: boolean;
  /** How stance pickers draw each stance; never failed (`readStanceStyle`). */
  stanceStyle: StanceStyle;
};

/**
 * A settings change from a page. Only the fields present are written.
 * `token` is write-only and bound to the server origin it is saved with:
 * absent keeps the saved one while the origin stays (a server change
 * clears it), empty removes it.
 */
export interface SettingsPatch extends Partial<StoredSettings> {
  token?: string;
  stanceStyle?: StanceStyle;
}

export interface SettingsUpdate {
  settings: SettingsView;
  /** The server origin changed and the old token was dropped. */
  tokenCleared: boolean;
}

export interface SettingsServiceStores {
  /** The settings in the worker's own database (src/worker/settings-store.ts). */
  settings: SettingsStoreSet;
  /** Kept in the worker's own database ctxt-secrets (src/worker/token.ts). */
  token: Store<BoundToken>;
  /** The session's picked profile (src/models/session.ts), dropped with a server change. */
  activeProfile: Store<PickedProfile | null>;
}

/**
 * What "Test connection" found: `unreachable` no answer; `no-access` no
 * answer and no host permission for the server; `unauthorized` the token
 * rejected; `error` any other failure (an error status, an answer that is
 * not a ctxt server's).
 */
export type ConnectionState = 'connected' | 'unreachable' | 'no-access' | 'unauthorized' | 'error';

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
  /** The server or the token was written: an open event stream starts over. */
  onServerChanged?: () => void;
  /** After every settings write: tell extension pages to read the settings again. */
  onChanged?: () => void;
  /**
   * After every settings write, with the fields written (a field cleared by
   * a server-origin change included), whether or not the value changed.
   * The worker's own reactions to settings hang here: the settings live in
   * a store only this service writes.
   */
  onWritten?: (written: ReadonlySet<keyof StoredSettings>) => void;
  /** Whether the extension holds the host permission for `serverUrl`. */
  serverAccess?: (serverUrl: string) => Promise<boolean>;
}

/** The message for a token saved while the server setting cannot be read. */
export const SAVE_SERVER_FIRST = 'Save the server address first.';

/** Scheme, host and port of `url`; empty if it does not parse. */
function originOf(url: string): string {
  try {
    const { origin } = new URL(url);
    return origin === 'null' ? '' : origin;
  } catch {
    return '';
  }
}

const sameToken = (a: BoundToken, b: BoundToken) => a.origin === b.origin && a.token === b.token;

const view = <T>(r: Read<T>): FieldView<T> => (r.ok ? { status: 'ok', value: r.value } : { status: r.cause });

/**
 * The stance style the worker answers pages and the in-page card with: the
 * stored one when it is offered, else the default. A style that cannot be
 * read is not a setting to re-enter: it reads as the default too.
 */
export async function readStanceStyle(store: StanceStyleStore): Promise<StanceStyle> {
  await store.ready;
  const style = store.get();
  return isStanceStyle(style) ? style : STANCE_STYLE_DEFAULT;
}

/** A rejected token (401), or one without the scope to list profiles (403). */
function isAuthFailure(e: unknown): boolean {
  const { kind, status } = (e ?? {}) as { kind?: unknown; status?: unknown };
  return kind === 'unauthorized' || (kind === 'rejected' && status === 403);
}

/** Served from the worker: the only place the token and the settings are read or written. */
export class SettingsService {
  constructor(
    private readonly stores: SettingsServiceStores,
    private readonly deps: SettingsDeps = {},
  ) {}

  async get(): Promise<SettingsView> {
    const { stores } = this.stores.settings;
    const { token } = this.stores;
    const reads = {} as { [K in keyof StoredSettings]: Read<StoredSettings[K]> };
    for (const f of SETTING_FIELDS) (reads as Record<string, Read<unknown>>)[f] = await stores[f].read();
    await token.ready;
    const server = reads.serverUrl;
    const lookups = reads.lookupsEnabled;
    const fields = Object.fromEntries(SETTING_FIELDS.map((f) => [f, view(reads[f] as Read<unknown>)]));
    const openIn = reads.openIn;
    return {
      ...(fields as unknown as SettingsView),
      // A stored choice that fails the check reads as the default: a choice
      // nobody can make again is not a setting to re-enter.
      ...(!openIn.ok && openIn.cause === 'invalid' ? { openIn: { status: 'ok', value: SETTINGS_DEFAULTS.openIn } as const } : {}),
      lookupsEnabled: !lookups.ok
        ? { status: lookups.cause }
        : !server.ok
          ? { status: server.cause }
          : { status: 'ok', value: lookupsAllowed({ lookupsEnabled: lookups.value, serverUrl: server.value }) },
      hasToken: server.ok && tokenFor(token.get(), server.value) !== '',
      stanceStyle: await readStanceStyle(this.stores.settings.stanceStyle),
    };
  }

  /**
   * Refuses an invalid patch whole, before anything is written. Writes only
   * the fields present. A token entered while the server setting cannot be
   * read is refused (it would bind to an unknown origin); removing the token
   * is always allowed. On a server-origin change (the stored server's
   * origin differs, or is unknown) the session pick, the default profile,
   * the default pipeline and the token are cleared first, then the server
   * is written, then a token entered in the same save: a failed clear
   * leaves the old server in place, a worker stopped between the writes
   * leaves no token (never the old token beside the new server), and no
   * reader sees the new server with the old profile or pipeline. A profile
   * or pipeline in the same patch is written after the server.
   */
  async update(patch: SettingsPatch): Promise<SettingsUpdate> {
    const checked = checkSettingsPatch(patch);
    if (!checked.ok) throw new Error(`settings: ${checked.field}: ${checked.reason}`);
    const valid = checked.patch;
    const { stores } = this.stores.settings;
    const { token, activeProfile } = this.stores;
    await Promise.all([token.ready, activeProfile.ready]);

    const server = await stores.serverUrl.read();
    const target = valid.serverUrl ?? (server.ok ? server.value : undefined);
    if (target === undefined && valid.token !== undefined && valid.token !== '') throw new Error(SAVE_SERVER_FIRST);
    const next =
      target !== undefined
        ? bindToken(token.get(), target, valid.token)
        : valid.token === ''
          ? { bound: NO_TOKEN, cleared: false }
          : undefined;
    const originChanged =
      valid.serverUrl !== undefined && (!server.ok || originOf(server.value) !== originOf(valid.serverUrl));

    // Cleared before the server is written (nothing picked or saved
    // for one server goes to another).
    const tokenBefore = token.get();
    const picked = activeProfile.get();
    if (picked && valid.serverUrl !== undefined && (originChanged || profileFor(picked, valid.serverUrl) === null)) {
      await activeProfile.set(null);
    }
    if (originChanged) {
      await stores.defaultProfile.set('');
      await stores.defaultPipeline.set('');
      if (tokenBefore.token !== '' || tokenBefore.origin !== '') await token.set(NO_TOKEN);
    }
    if (valid.serverUrl !== undefined) await stores.serverUrl.set(valid.serverUrl);
    for (const f of SETTING_FIELDS) {
      const v = valid[f];
      if (f === 'serverUrl' || v === undefined) continue;
      await (stores[f] as { set(v: unknown): Promise<void> }).set(v);
    }
    if (next && !sameToken(next.bound, token.get())) await token.set(next.bound);
    if (valid.stanceStyle !== undefined) await this.stores.settings.stanceStyle.set(valid.stanceStyle);

    await stampMeta(this.stores.settings);
    if (valid.serverUrl !== undefined || (next && !sameToken(next.bound, tokenBefore))) this.deps.onServerChanged?.();
    this.deps.onChanged?.();
    const written = new Set(SETTING_FIELDS.filter((f) => valid[f] !== undefined));
    if (originChanged) for (const f of ['defaultProfile', 'defaultPipeline'] as const) written.add(f);
    this.deps.onWritten?.(written);
    if (next && next.bound.token !== '' && valid.token) await this.deps.onTokenSaved?.();
    return { settings: await this.get(), tokenCleared: next?.cleared ?? false };
  }

  /**
   * Reach the saved server (`/healthz`), then check the token by listing
   * profiles. Every failure maps to a state: auth failures to
   * `unauthorized`; no answer to `unreachable`, or `no-access` when the
   * extension lacks the host permission for the server (the browser
   * blocks the request); anything else to `error`.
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
      if (isAuthFailure(e)) return 'unauthorized';
      if ((e as { kind?: unknown } | null)?.kind !== 'unreachable') return 'error';
      return (await this.hasServerAccess()) ? 'unreachable' : 'no-access';
    }
  }

  /** Whether the host permission for the saved server is held; true when it cannot be told. */
  private async hasServerAccess(): Promise<boolean> {
    const { serverAccess } = this.deps;
    const server = await this.stores.settings.stores.serverUrl.read();
    if (!serverAccess || !server.ok) return true;
    return serverAccess(server.value).catch(() => true);
  }
}
