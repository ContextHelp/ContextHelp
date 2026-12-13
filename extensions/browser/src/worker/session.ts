import type { SessionService, SessionView } from '../services/session';
import type { Store } from './settings';

/** Longest profile slug kept; the server's slugs are far shorter. */
const MAX_SLUG = 200;

export interface SessionStores {
  /** The session area's active profile (src/models/session.ts). */
  activeProfile: Store<string | null>;
  defaultProfile: Store<string>;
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

/** Served from the worker: the only reader and writer of the session's profile. */
export class SessionWorker implements SessionService {
  constructor(private readonly stores: SessionStores) {}

  async get(): Promise<SessionView> {
    const { activeProfile, defaultProfile } = this.stores;
    await Promise.all([activeProfile.ready, defaultProfile.ready]);
    const fallback = defaultProfile.get().trim() || null;
    return { activeProfile: activeProfile.get() || fallback, defaultProfile: fallback };
  }

  async setActiveProfile(slug: string | null): Promise<SessionView> {
    const checked = checkSlug(slug);
    await this.stores.activeProfile.ready;
    await this.stores.activeProfile.set(checked);
    return this.get();
  }
}
