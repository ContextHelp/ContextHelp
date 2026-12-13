import { defineModel } from '@exo/storage';
import type { StandardSchemaV1, StorageAdapter } from '@exo/types';

/**
 * A sitting: one visit of a page in capture mode (FR-20). Every capture
 * staged on that visit carries its id; "Capture N" sends them as one batch
 * sharing it. Its carry (hints, mentions, target profile) applies to every
 * pending capture of the sitting when they are sent.
 */

/** How long a sitting's pending captures are kept after its tab left the page. */
export const SITTING_RETENTION_MS = 24 * 60 * 60 * 1000;

export interface Carry {
  hints: string[];
  /** `@ns.name` entity mentions. */
  mentions: string[];
  /** The target profile when last read; empty for the server's default. */
  profile: string;
}

export interface Sitting {
  id: string;
  urlNormalized: string;
  /** The tab the visit is in, so leaving the page there ends it. */
  tabId: number;
  startedAt: number;
  /** Set when its tab left the page; pending captures are kept 24 h from then. */
  endedAt?: number;
  carry: Carry;
}

const str = (v: unknown) => typeof v === 'string';
const strList = (v: unknown) => Array.isArray(v) && v.every(str);
const num = (v: unknown) => typeof v === 'number' && Number.isFinite(v);

const sittingSchema: StandardSchemaV1<Sitting> = {
  '~standard': {
    version: 1,
    vendor: 'ctxt',
    validate(value) {
      if (typeof value !== 'object' || value === null) return { issues: [{ message: 'not an object' }] };
      const s = value as Record<string, unknown>;
      const bad: string[] = [];
      if (!str(s.id) || !s.id) bad.push('id');
      if (!str(s.urlNormalized) || !s.urlNormalized) bad.push('urlNormalized');
      if (!num(s.tabId)) bad.push('tabId');
      if (!num(s.startedAt)) bad.push('startedAt');
      if (s.endedAt !== undefined && !num(s.endedAt)) bad.push('endedAt');
      const c = s.carry as Record<string, unknown> | undefined;
      if (typeof c !== 'object' || c === null || !strList(c.hints) || !strList(c.mentions) || !str(c.profile)) {
        bad.push('carry');
      }
      return bad.length
        ? { issues: bad.map((path) => ({ message: `invalid ${path}`, path: [path] })) }
        : { value: value as Sitting };
    },
  },
};

export interface SittingStoreOptions {
  /** IndexedDB in the worker; an in-memory adapter in tests. */
  adapter: StorageAdapter;
  now?: () => number;
  newId?: () => string;
}

function assertValid(s: Sitting): void {
  const r = sittingSchema['~standard'].validate(s);
  if (r instanceof Promise || r.issues) {
    const issues = r instanceof Promise ? [] : (r.issues ?? []);
    throw new Error(`sitting: ${issues.map((i) => i.message).join(', ') || 'invalid'}`);
  }
}

const unique = (xs: readonly string[]): string[] => [...new Set(xs)];

export function createSittingStore({ adapter, now = Date.now, newId = () => crypto.randomUUID() }: SittingStoreOptions) {
  const sittings = defineModel({ name: 'sittings', schema: sittingSchema, adapter });

  async function load(id: string): Promise<Sitting> {
    const s = await sittings.find(id);
    if (!s) throw new Error(`sitting: ${id} not found`);
    return s;
  }

  async function save(s: Sitting): Promise<Sitting> {
    // structured clone (IndexedDB) keeps an explicit undefined; drop it.
    if (s.endedAt === undefined) delete s.endedAt;
    assertValid(s);
    await sittings.save(s);
    return s;
  }

  return {
    /** A new open sitting for the page in `tabId`. */
    create(urlNormalized: string, tabId: number, profile: string): Promise<Sitting> {
      return save({ id: newId(), urlNormalized, tabId, startedAt: now(), carry: { hints: [], mentions: [], profile } });
    },

    get: (id: string): Promise<Sitting | null> => sittings.find(id),

    list: (): Promise<Sitting[]> => sittings.all(),

    /** The page's open sitting, else its most recent ended one. */
    async latest(urlNormalized: string): Promise<Sitting | null> {
      const mine = (await sittings.all()).filter((s) => s.urlNormalized === urlNormalized);
      const open = (s: Sitting) => (s.endedAt === undefined ? 1 : 0);
      return mine.sort((a, b) => open(b) - open(a) || b.startedAt - a.startedAt)[0] ?? null;
    },

    /** Open `id` again for the tab the page is in now. */
    async resume(id: string, tabId: number): Promise<Sitting> {
      const { endedAt: _, ...open } = await load(id);
      return save({ ...open, tabId });
    },

    async setCarry(id: string, carry: Pick<Carry, 'hints' | 'mentions'>): Promise<Sitting> {
      const s = await load(id);
      return save({ ...s, carry: { ...s.carry, hints: unique(carry.hints), mentions: unique(carry.mentions) } });
    },

    async setProfile(id: string, profile: string): Promise<Sitting> {
      const s = await load(id);
      return save({ ...s, carry: { ...s.carry, profile } });
    },

    /** End the sitting now (its tab left the page or is gone). */
    async end(id: string): Promise<Sitting> {
      const s = await load(id);
      return s.endedAt === undefined ? save({ ...s, endedAt: now() }) : s;
    },

    /**
     * Tab `tabId` now shows `urlNormalized` (null: withheld or gone): end its
     * open sittings on any other page. Answers the ids it ended.
     */
    async leave(tabId: number, urlNormalized: string | null): Promise<string[]> {
      const ended: string[] = [];
      for (const s of await sittings.all()) {
        if (s.tabId !== tabId || s.endedAt !== undefined || s.urlNormalized === urlNormalized) continue;
        await save({ ...s, endedAt: now() });
        ended.push(s.id);
      }
      return ended;
    },

    /** Sittings whose tab left the page more than `SITTING_RETENTION_MS` ago. */
    async expired(): Promise<Sitting[]> {
      const t = now();
      return (await sittings.all()).filter((s) => s.endedAt !== undefined && t - s.endedAt > SITTING_RETENTION_MS);
    },

    delete: (id: string): Promise<void> => sittings.delete(id),
  };
}

export type SittingStore = ReturnType<typeof createSittingStore>;
