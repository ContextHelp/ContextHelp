/** Longest date text passed on: an ISO date with offset and fraction fits. */
export const MAX_DATE_CHARS = 40;

/** How far ahead of this clock a date may be: a server clock a little ahead. */
export const MAX_AHEAD_MS = 5 * 60_000;

/** The earliest date shown: nothing was captured before 2000-01-01. */
export const EARLIEST_DATE_MS = Date.UTC(2000, 0, 1);

/**
 * The time of a "captured before" date, in ms, against the wall clock
 * `now`: bounded text one `Date` reads, from 2000-01-01 to 5 minutes past
 * `now`; else null.
 */
export function boundedDate(v: unknown, now: number): number | null {
  if (typeof v !== 'string' || v === '' || v.length > MAX_DATE_CHARS) return null;
  const t = Date.parse(v);
  return Number.isFinite(t) && t >= EARLIEST_DATE_MS && t <= now + MAX_AHEAD_MS ? t : null;
}
