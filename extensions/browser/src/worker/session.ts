import { effectiveServer } from '../env/server-url';
import { pickOn, profileFor, type PickedProfile } from '../server-change';
import type { SessionService, SessionView } from '../services/session';
import type { Store } from './settings';

/** Longest profile slug kept: a bound on what RPC callers can store. */
const MAX_SLUG = 200;

export interface SessionStores {
  /** The session area's active profile (src/models/session.ts). */
  activeProfile: Store<PickedProfile | null>;
  defaultProfile: Store<string>;
  serverUrl: Store<string>;
  /** Used when the saved server URL does not pass the check. */
  defaultServerUrl: string;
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
 * profile. A pick is kept with the server in effect and read only on that
 * server; on any other the options default applies.
 */
export class SessionWorker implements SessionService {
  constructor(private readonly stores: SessionStores) {}

  private async server(): Promise<string> {
    await this.stores.serverUrl.ready;
    return effectiveServer(this.stores.serverUrl.get(), this.stores.defaultServerUrl);
  }

  async get(): Promise<SessionView> {
    const { activeProfile, defaultProfile } = this.stores;
    await Promise.all([activeProfile.ready, defaultProfile.ready]);
    const fallback = defaultProfile.get().trim() || null;
    return { activeProfile: profileFor(activeProfile.get(), await this.server()) ?? fallback, defaultProfile: fallback };
  }

  async setActiveProfile(slug: string | null): Promise<SessionView> {
    const checked = checkSlug(slug);
    await this.stores.activeProfile.ready;
    await this.stores.activeProfile.set(checked === null ? null : pickOn(checked, await this.server()));
    return this.get();
  }
}
