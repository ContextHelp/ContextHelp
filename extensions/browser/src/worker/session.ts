import { originOf } from '../models/captures';
import { serverName } from '../models/server-name';
import { SettingsUnavailable, type FieldView } from '../models/settings';
import { pickOn, profileFor, type PickedProfile } from '../server-change';
import type { SessionService, SessionView } from '../services/session';
import type { Store } from './settings';
import type { GuardedStore } from './settings-store';

/** Longest profile slug kept: a bound on what RPC callers can store. */
const MAX_SLUG = 200;

export interface SessionStores {
  /** The session area's active profile (src/models/session.ts). */
  activeProfile: Store<PickedProfile | null>;
  defaultProfile: GuardedStore<string>;
  serverUrl: GuardedStore<string>;
  /** The instance name set on the Servers page: what the panel names the saved server by. */
  instanceName: GuardedStore<string>;
  /** The name that means none is set: the install default, also what a cleared name field saves. */
  unnamed: string;
}

/** The origin of a saved server URL; null for one that does not parse. */
function originOrNull(serverUrl: string): string | null {
  try {
    return originOf(serverUrl);
  } catch {
    return null;
  }
}

/** The slug as given over RPC, checked and trimmed, never coerced. */
function checkSlug(slug: unknown): string | null {
  if (slug === null) return null;
  const s = typeof slug === 'string' ? slug.trim() : '';
  if (s === '' || s.length > MAX_SLUG || /[\u0000-\u001f\u007f]/.test(s)) {
    throw new Error('session: profile must be a non-empty single-line string of at most 200 characters, or null');
  }
  return s;
}

/**
 * Served from the worker: the only reader and writer of the session's
 * profile. A pick is kept with the saved server and read only on that
 * server's origin; on any other the options default applies. While the
 * server setting cannot be read there is no active profile and a pick is
 * refused: it could not be bound to a server.
 */
export class SessionWorker implements SessionService {
  constructor(private readonly stores: SessionStores) {}

  async get(): Promise<SessionView> {
    const { activeProfile, defaultProfile, serverUrl, instanceName } = this.stores;
    const server = await serverUrl.read();
    const named = await instanceName.read();
    const saved = await defaultProfile.read();
    await activeProfile.ready;
    const view: FieldView<string> = saved.ok ? { status: 'ok', value: saved.value.trim() } : { status: saved.cause };
    if (!server.ok) return { activeProfile: null, defaultProfile: view, server: null, serverUnknown: true };
    const fallback = saved.ok ? saved.value.trim() || null : null;
    const name = serverName(server.value, named.ok ? named.value : null, this.stores.unnamed);
    const serverOrigin = originOrNull(server.value);
    return {
      activeProfile: profileFor(activeProfile.get(), server.value) ?? fallback,
      defaultProfile: view,
      server: name,
      // Saved, but nothing left to name it by.
      ...(name === null && server.value.trim() !== '' ? { serverUnknown: true } : {}),
      ...(serverOrigin ? { serverOrigin } : {}),
    };
  }

  async setActiveProfile(slug: string | null): Promise<SessionView> {
    const checked = checkSlug(slug);
    const server = await this.stores.serverUrl.read();
    if (!server.ok) throw new SettingsUnavailable('serverUrl');
    await this.stores.activeProfile.ready;
    await this.stores.activeProfile.set(checked === null ? null : pickOn(checked, server.value));
    return this.get();
  }
}
