import { defineModel } from '@exo/storage';
import type { StandardSchemaV1, StorageAdapter } from '@exo/types';

/** How long a lookup answer is used before the server is asked again. */
export const LOOKUP_TTL_MS = 10 * 60 * 1000;

/**
 * What the server answered for one canonical page URL. Keyed by the URL;
 * the server origin and profile it was asked with are kept beside it, so
 * an answer for another server or profile is a miss, never reused.
 */
export interface LookupEntry {
  urlNormalized: string;
  /** Objects whose source is the URL. */
  total: number;
  /** The first few of them (the lookup asks for 5). */
  objectIds: string[];
  /**
   * The one among them stored under the URL as its source key in
   * `profile`: the page object a page capture to that profile updates.
   * Absent when none is, or `profile` is empty.
   */
  keyedId?: string;
  /** The earliest `created_at` among them; absent when none reads as a date. */
  capturedAt?: string;
  fetchedAt: number;
  serverOrigin: string;
  /** Profile sent with the lookup; empty for none. */
  profile: string;
}

/** The server and profile a lookup is for. */
export interface LookupScope {
  serverOrigin: string;
  profile: string;
}

const str = (v: unknown) => typeof v === 'string';
const num = (v: unknown) => typeof v === 'number' && Number.isFinite(v);

const lookupSchema: StandardSchemaV1<LookupEntry> = {
  '~standard': {
    version: 1,
    vendor: 'ctxt',
    validate(value: unknown) {
      const e = (value ?? {}) as Record<string, unknown>;
      const bad: string[] = [];
      if (!str(e.urlNormalized) || e.urlNormalized === '') bad.push('urlNormalized');
      for (const k of ['serverOrigin', 'profile']) if (!str(e[k])) bad.push(k);
      for (const k of ['total', 'fetchedAt']) if (!num(e[k])) bad.push(k);
      if (!Array.isArray(e.objectIds) || !e.objectIds.every(str)) bad.push('objectIds');
      if (e.keyedId !== undefined && (!str(e.keyedId) || !(e.objectIds as unknown[]).includes(e.keyedId))) bad.push('keyedId');
      if (e.capturedAt !== undefined && !str(e.capturedAt)) bad.push('capturedAt');
      return bad.length
        ? { issues: bad.map((path) => ({ message: `invalid ${path}`, path: [path] })) }
        : { value: value as LookupEntry };
    },
  },
};

export interface LookupStoreOptions {
  /** IndexedDB in the worker; an in-memory adapter in tests. */
  adapter: StorageAdapter;
  now?: () => number;
}

/**
 * The `lookups` cache: one entry per canonical URL, used for ten minutes.
 * A known page (total > 0) is kept in IndexedDB, so a cache hit survives
 * the worker's eviction; an unknown page (total 0) only in memory. Expired
 * entries are deleted on every write and on `prune` (worker start), never
 * only ignored. The worker clears it all when lookups go out of effect.
 */
export function createLookupStore({ adapter, now = Date.now }: LookupStoreOptions) {
  const lookups = defineModel({ name: 'lookups', schema: lookupSchema, adapter, key: (e) => e.urlNormalized });
  const unknown = new Map<string, LookupEntry>();

  const expired = (e: LookupEntry) => {
    const age = now() - e.fetchedAt;
    return !(age >= 0 && age < LOOKUP_TTL_MS);
  };

  async function prune(): Promise<void> {
    for (const [url, e] of unknown) if (expired(e)) unknown.delete(url);
    for (const e of await lookups.all()) if (expired(e)) await lookups.delete(e.urlNormalized);
  }

  return {
    /** The entry for `url` asked of this server with this profile, while fresh; else null. */
    async fresh(url: string, { serverOrigin, profile }: LookupScope): Promise<LookupEntry | null> {
      const e = unknown.get(url) ?? (await lookups.find(url));
      if (!e || e.serverOrigin !== serverOrigin || e.profile !== profile) return null;
      return expired(e) ? null : e;
    },

    /** Store an answer; `fetchedAt` defaults to now. Expired entries go first. */
    async put(entry: Omit<LookupEntry, 'fetchedAt'> & { fetchedAt?: number }): Promise<void> {
      const e: LookupEntry = { ...entry, fetchedAt: entry.fetchedAt ?? now() };
      await prune();
      if (e.total > 0) {
        unknown.delete(e.urlNormalized);
        await lookups.save(e);
        return;
      }
      const checked = await lookupSchema['~standard'].validate(e);
      if (checked.issues) throw new TypeError(`lookups: ${checked.issues.map((i) => i.message).join(', ')}`);
      unknown.set(e.urlNormalized, e);
      if (await lookups.find(e.urlNormalized)) await lookups.delete(e.urlNormalized);
    },

    /** Delete every expired entry (on worker start). */
    prune,

    /** Drop the entry for `url`; resolves whether there was one. */
    async invalidate(url: string): Promise<boolean> {
      const had = unknown.delete(url);
      if (!(await lookups.find(url))) return had;
      await lookups.delete(url);
      return true;
    },

    /** Drop every entry listing the object; resolves the URLs dropped. */
    async invalidateObject(objectId: string): Promise<string[]> {
      const hit = (await lookups.all()).filter((e) => e.objectIds.includes(objectId));
      for (const e of hit) await lookups.delete(e.urlNormalized);
      return hit.map((e) => e.urlNormalized);
    },

    /** Delete every entry, on disk and in memory. */
    async clear(): Promise<void> {
      unknown.clear();
      for (const e of await lookups.all()) await lookups.delete(e.urlNormalized);
    },
  };
}

export type LookupStore = ReturnType<typeof createLookupStore>;
