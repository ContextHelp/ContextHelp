import { persisted } from '@exo/storage';
import type { StorageAdapter } from '@exo/types';

/** ADR-092 rule 27 / NFR-8: captured items per server per local day. Options may lower it, never raise it. */
export const DAILY_CAPTURE_LIMIT = 500;

export class DailyLimitReached extends Error {
  constructor(
    readonly origin: string,
    readonly limit: number,
  ) {
    super(`capture: daily limit of ${limit} captures reached for ${origin}; try again tomorrow`);
    this.name = 'DailyLimitReached';
  }
}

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

export function createDailyLimit({ adapter, now = Date.now, limit = () => DAILY_CAPTURE_LIMIT }: DailyLimitOptions) {
  const state = persisted<DayCounts>('captureDailyCounts', { day: '', counts: {} }, { adapter });

  async function effective(): Promise<number> {
    const n = await limit();
    if (!Number.isFinite(n)) return DAILY_CAPTURE_LIMIT;
    return Math.min(DAILY_CAPTURE_LIMIT, Math.max(0, Math.floor(n)));
  }

  const countOn = (s: DayCounts, day: string, origin: string) => (s.day === day ? (s.counts[origin] ?? 0) : 0);

  return {
    effective,

    /** Items counted today against `origin`. */
    async used(origin: string): Promise<number> {
      await state.ready;
      return countOn(state.get(), localDay(now()), origin);
    },

    /** Count one item against `origin`, or DailyLimitReached with nothing counted. */
    async take(origin: string): Promise<void> {
      const max = await effective();
      await state.ready;
      await state.update((s) => {
        const day = localDay(now());
        const used = countOn(s, day, origin);
        if (used >= max) throw new DailyLimitReached(origin, max);
        const counts = s.day === day ? s.counts : {};
        return { day, counts: { ...counts, [origin]: used + 1 } };
      });
    },
  };
}

export type DailyLimit = ReturnType<typeof createDailyLimit>;
