/**
 * ADR-092 rule 27 / NFR-8: submitted captures (every kind) per server per
 * local calendar day. Options may lower it, never raise it. The counter
 * itself is worker-only (`day-counter.ts`); this module is safe for pages.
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
