import { persisted } from '@exo/storage';
import type { StorageAdapter } from '@exo/types';
import { guarded, type GuardedStore } from '../worker/settings-store';
import { DAILY_CAPTURE_LIMIT, localDay, type DailyLimitRefusal, type DailyLimitResult } from './daily-limit';
import { valueSchema } from './schema';

/**
 * The worker's own database for per-day spend counters (ADR-092 rule 27).
 * Only the worker opens it: a content script's `indexedDB` is the page's.
 * Counters are never kept in `storage.local`, `storage.sync`,
 * `storage.session` or worker memory.
 */
export const DAY_LIMITS_DATABASE = 'ctxt-day-limits';

/** Servers counted per day; a further server is refused like a limit. */
export const MAX_COUNTED_ORIGINS = 64;
export const MAX_ORIGIN_LENGTH = 2048;

/** What a counter does at its limit: `refuse-batch` refuses every batch whole. */
export type AtLimit = 'refuse-batch';

export interface DayCounterRow {
  readonly key: string;
  /** The ceiling: options may lower it, never raise it. */
  readonly limit: number;
  readonly atLimit: AtLimit;
}

/**
 * Every per-day spend counter, one row each, created only through
 * `createDayCounter`. A failed read means "at the limit for this server
 * today"; once seeded, nothing writes a count lower than the stored one for
 * the same day (a reseed after a lost `meta` can: see DayLimits.seed).
 */
export const DAY_COUNTERS = [
  { key: 'captures', limit: DAILY_CAPTURE_LIMIT, atLimit: 'refuse-batch' },
] as const satisfies readonly DayCounterRow[];

export type DayCounterKey = (typeof DAY_COUNTERS)[number]['key'];

/** One local day's counts per server origin; `saturated`: the whole day is at the limit. */
export interface DayRecord {
  day: string;
  counts: Record<string, number>;
  saturated?: true;
}

/** Written once every counter holds a seeded or counted record. */
export interface DayLimitsMeta {
  seeded: true;
}

const DAY = /^\d{4}-\d{2}-\d{2}$/;
const RECORD_FIELDS = new Set(['day', 'counts', 'saturated']);

const isPlainObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);

function validRecord(v: unknown, ceiling: number): boolean {
  if (!isPlainObject(v) || Object.keys(v).some((k) => !RECORD_FIELDS.has(k))) return false;
  if (typeof v.day !== 'string' || (v.day !== '' && !DAY.test(v.day))) return false;
  if ('saturated' in v && v.saturated !== true) return false;
  if (!isPlainObject(v.counts)) return false;
  const entries = Object.entries(v.counts);
  return (
    entries.length <= MAX_COUNTED_ORIGINS &&
    entries.every(([o, n]) => o.length > 0 && o.length <= MAX_ORIGIN_LENGTH && Number.isInteger(n) && (n as number) >= 0 && (n as number) <= ceiling)
  );
}

const metaSchema = valueSchema<DayLimitsMeta>((v) => isPlainObject(v) && v.seeded === true);

export interface DayCounter {
  readonly key: DayCounterKey;
  /** The limit in effect: the option clamped to 0..ceiling. */
  effective(): Promise<number>;
  /** Today's count for `origin`; the ceiling while the count cannot be trusted. */
  used(origin: string): Promise<number>;
  /** What `origin` may still take today. */
  left(origin: string): Promise<number>;
  /**
   * Count a batch, `want[origin]` per server, all or nothing: if any server
   * would pass its limit nothing is counted and the refusal names it.
   */
  take(want: Record<string, number>): Promise<DailyLimitResult>;
  /**
   * Seeding: an absent, invalid or saturated record becomes an empty one; a
   * counted record is kept. Answers false when the store cannot be read.
   */
  seed(): Promise<boolean>;
}

export interface DayCounterOptions {
  key: DayCounterKey;
  /** The day limits database in the worker; an in-memory adapter in tests. */
  adapter: StorageAdapter;
  now?: () => number;
  /** The limit set in options; clamped to 0..the row's ceiling. */
  limit?: () => number | Promise<number>;
  /** How long an unreadable store waits before it is read again. */
  retryMs?: number;
}

export function createDayCounter({ key, adapter, now = Date.now, limit, retryMs }: DayCounterOptions): DayCounter {
  const row = DAY_COUNTERS.find((r) => r.key === key);
  if (!row) throw new Error(`day counter: unknown key ${key}`);
  const ceiling = row.limit;
  const schema = valueSchema<DayRecord>((v) => validRecord(v, ceiling));
  const store: GuardedStore<DayRecord> = guarded(
    // The initial value is never answered: an absent key reads `lost`.
    (onEvent) => persisted<DayRecord>(key, undefined as unknown as DayRecord, { adapter, schema, onEvent }),
    { field: key, retryMs, now, label: 'day limits' },
  );

  // A take reads then writes: one chain per counter keeps it whole.
  let chain: Promise<unknown> = Promise.resolve();
  const serial = <R>(fn: () => Promise<R>): Promise<R> => {
    const run = chain.then(fn);
    chain = run.catch(() => undefined);
    return run;
  };

  async function effective(): Promise<number> {
    const n = limit ? await limit() : ceiling;
    if (!Number.isFinite(n)) return ceiling;
    return Math.min(ceiling, Math.max(0, Math.floor(n)));
  }

  /**
   * Today's counts, or null when at the limit. A record that is corrupt or
   * gone saturates today (a later day starts at zero); an unreadable one is
   * at the limit from memory until the store answers again.
   */
  async function today(): Promise<{ day: string; counts: Record<string, number> } | null> {
    const day = localDay(now());
    const r = await store.read();
    if (!r.ok) {
      if (r.cause !== 'unreadable') await store.set({ day, counts: {}, saturated: true }).catch(() => undefined);
      return null;
    }
    if (r.value.day !== day) return { day, counts: {} };
    return r.value.saturated ? null : { day, counts: r.value.counts };
  }

  const countOf = (counts: Record<string, number>, origin: string) => (Object.hasOwn(counts, origin) ? counts[origin] : 0);

  async function used(origin: string): Promise<number> {
    return serial(async () => {
      const t = await today();
      return t ? countOf(t.counts, origin) : ceiling;
    });
  }

  return {
    key,
    effective,
    used,

    async left(origin) {
      return Math.max(0, (await effective()) - (await used(origin)));
    },

    async take(want) {
      const entries = Object.entries(want).filter(([, n]) => n > 0);
      if (!entries.length) return { ok: true };
      const max = await effective();
      const refuse = (origin: string, left: number): DailyLimitRefusal => ({ ok: false, reason: 'daily-limit', origin, limit: max, left });
      return serial(async () => {
        const t = await today();
        if (!t) return refuse(entries[0][0], 0);
        const counts = { ...t.counts };
        for (const [origin, n] of entries) {
          const known = Object.hasOwn(counts, origin);
          if (origin.length > MAX_ORIGIN_LENGTH || (!known && Object.keys(counts).length >= MAX_COUNTED_ORIGINS)) return refuse(origin, 0);
          const have = countOf(counts, origin);
          if (have + n > max) return refuse(origin, Math.max(0, max - have));
          counts[origin] = have + n;
        }
        await store.set({ day: t.day, counts });
        return { ok: true };
      });
    },

    seed() {
      return serial(async () => {
        const r = await store.read();
        if (!r.ok && r.cause === 'unreadable') return false;
        if (r.ok && !r.value.saturated) return true;
        await store.set({ day: '', counts: {} });
        return true;
      });
    },
  };
}

export interface DayLimits {
  meta: GuardedStore<DayLimitsMeta>;
  counters: Record<DayCounterKey, DayCounter>;
  /**
   * With `meta` absent (a new install, or the first start of a build that
   * keeps counters here), seed every counter, then write `meta`. With
   * `meta` present nothing is written, so no count is lowered. With `meta`
   * evicted or lost, a seed on the same day clears a saturated record, so
   * that day's count starts again (ADR-092 rule 27, residuals). Answers
   * whether `meta` was written now.
   */
  seed(): Promise<boolean>;
}

export interface DayLimitsOptions {
  adapter: StorageAdapter;
  now?: () => number;
  retryMs?: number;
  /** Lowered limits per counter, from options. */
  limits?: Partial<Record<DayCounterKey, () => number | Promise<number>>>;
}

/** Every row of DAY_COUNTERS, and `meta`, on the day limits database. Worker only. */
export function createDayLimits({ adapter, now, retryMs, limits = {} }: DayLimitsOptions): DayLimits {
  const meta = guarded(
    (onEvent) => persisted<DayLimitsMeta>('meta', undefined as unknown as DayLimitsMeta, { adapter, schema: metaSchema, onEvent }),
    { field: 'meta', retryMs, now, log: () => undefined },
  );
  const counters = Object.fromEntries(
    DAY_COUNTERS.map((r) => [r.key, createDayCounter({ key: r.key, adapter, now, retryMs, limit: limits[r.key] })]),
  ) as Record<DayCounterKey, DayCounter>;
  return {
    meta,
    counters,
    async seed() {
      const m = await meta.read();
      // Seeded already, or a meta record that cannot be trusted: keep every count.
      if (m.ok || m.cause !== 'lost') return false;
      for (const c of Object.values(counters)) if (!(await c.seed())) return false;
      await meta.set({ seeded: true });
      return true;
    },
  };
}
