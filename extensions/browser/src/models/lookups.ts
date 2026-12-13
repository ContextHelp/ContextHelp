import { defineModel } from '@exo/storage';
import type { StandardSchemaV1, StorageAdapter } from '@exo/types';

/** How long a lookup answer is used before the server is asked again (FR-10). */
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

/** The `lookups` cache (IndexedDB): one entry per canonical URL, used for ten minutes. */
export function createLookupStore({ adapter, now = Date.now }: LookupStoreOptions) {
  const lookups = defineModel({ name: 'lookups', schema: lookupSchema, adapter, key: (e) => e.urlNormalized });

  return {
    /** The entry for `url` asked of this server with this profile, while fresh; else null. */
    async fresh(url: string, { serverOrigin, profile }: LookupScope): Promise<LookupEntry | null> {
      const e = await lookups.find(url);
      if (!e || e.serverOrigin !== serverOrigin || e.profile !== profile) return null;
      const age = now() - e.fetchedAt;
      return age >= 0 && age < LOOKUP_TTL_MS ? e : null;
    },

    /** Store an answer; `fetchedAt` defaults to now. */
    async put(entry: Omit<LookupEntry, 'fetchedAt'> & { fetchedAt?: number }): Promise<void> {
      await lookups.save({ ...entry, fetchedAt: entry.fetchedAt ?? now() });
    },

    /** Drop the entry for `url`; resolves whether there was one. */
    async invalidate(url: string): Promise<boolean> {
      if (!(await lookups.find(url))) return false;
      await lookups.delete(url);
      return true;
    },

    /** Drop every entry listing the object; resolves the URLs dropped. */
    async invalidateObject(objectId: string): Promise<string[]> {
      const hit = (await lookups.all()).filter((e) => e.objectIds.includes(objectId));
      for (const e of hit) await lookups.delete(e.urlNormalized);
      return hit.map((e) => e.urlNormalized);
    },

    async clear(): Promise<void> {
      for (const e of await lookups.all()) await lookups.delete(e.urlNormalized);
    },
  };
}

export type LookupStore = ReturnType<typeof createLookupStore>;
