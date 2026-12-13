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
    const { activeProfile, defaultProfile, serverUrl } = this.stores;
    const server = await serverUrl.read();
    const saved = await defaultProfile.read();
    await activeProfile.ready;
    const view: FieldView<string> = saved.ok ? { status: 'ok', value: saved.value.trim() } : { status: saved.cause };
    if (!server.ok) return { activeProfile: null, defaultProfile: view };
    const fallback = saved.ok ? saved.value.trim() || null : null;
    return { activeProfile: profileFor(activeProfile.get(), server.value) ?? fallback, defaultProfile: view };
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
