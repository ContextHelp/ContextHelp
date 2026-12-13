import { persisted } from '@exo/storage';
import type { StorageAdapter } from '@exo/types';

/**
 * ADR-092 rule 27 / NFR-8: submitted captures (every kind) per server per
 * local calendar day. Options may lower it, never raise it.
 */
export const DAILY_CAPTURE_LIMIT = 500;

/** A batch refused whole: it would pass `origin`'s limit; `left` is what remains today. */
export interface DailyLimitRefusal {
  ok: false;
  reason: 'daily-limit';
  origin: string;
  limit: number;
  left: number;
}

export type DailyLimitResult = { ok: true } | DailyLimitRefusal;

/** `YYYY-MM-DD` of the local calendar day `t` falls on. */
export function localDay(t: number): string {
  const d = new Date(t);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** Today's count per server origin; another day's counts are stale. */
interface DayCounts {
  day: string;
  counts: Record<string, number>;
}

export interface DailyLimitOptions {
  /** chrome.storage.local in the worker; an in-memory adapter in tests. */
  adapter: StorageAdapter;
  now?: () => number;
  /** The limit set in options; clamped to 0..DAILY_CAPTURE_LIMIT. */
  limit?: () => number | Promise<number>;
}

/** Refused before the write; carries the refusal out of the storage update. */
class Refused extends Error {
  constructor(readonly refusal: DailyLimitRefusal) {
    super('daily-limit');
  }
}

export function createDailyLimit({ adapter, now = Date.now, limit = () => DAILY_CAPTURE_LIMIT }: DailyLimitOptions) {
  const state = persisted<DayCounts>('captureDailyCounts', { day: '', counts: {} }, { adapter });

  async function effective(): Promise<number> {
    const n = await limit();
    if (!Number.isFinite(n)) return DAILY_CAPTURE_LIMIT;
    return Math.min(DAILY_CAPTURE_LIMIT, Math.max(0, Math.floor(n)));
  }

  const countOn = (s: DayCounts, day: string, origin: string) => (s.day === day ? (s.counts[origin] ?? 0) : 0);

  async function used(origin: string): Promise<number> {
    await state.ready;
    return countOn(state.get(), localDay(now()), origin);
  }

  return {
    effective,
    used,

    /** Captures `origin` may still take today. */
    async left(origin: string): Promise<number> {
      return Math.max(0, (await effective()) - (await used(origin)));
    },

    /**
     * Count a batch, `want[origin]` captures per server, all or nothing:
     * if any server would pass its limit nothing is counted and the
     * refusal names it.
     */
    async take(want: Record<string, number>): Promise<DailyLimitResult> {
      const entries = Object.entries(want).filter(([, n]) => n > 0);
      if (!entries.length) return { ok: true };
      const max = await effective();
      await state.ready;
      try {
        await state.update((s) => {
          const day = localDay(now());
          const counts = s.day === day ? { ...s.counts } : {};
          for (const [origin, n] of entries) {
            const have = counts[origin] ?? 0;
            if (have + n > max)
              throw new Refused({ ok: false, reason: 'daily-limit', origin, limit: max, left: Math.max(0, max - have) });
            counts[origin] = have + n;
          }
          return { day, counts };
        });
      } catch (e) {
        if (e instanceof Refused) return e.refusal;
        throw e;
      }
      return { ok: true };
    },
  };
}

export type DailyLimit = ReturnType<typeof createDailyLimit>;
