import { boundedDate } from '../../models/captured-at';

/**
 * How long ago `at` was, in one unit ("9 months ago", "yesterday", "just
 * now"), against the wall clock `now`; null for text no `Date` reads or a
 * date out of bounds (before 2000, more than 5 minutes ahead of `now`). A
 * time just ahead of `now` (a server clock ahead of this one) reads "just now".
 */
const UNITS: Array<[Intl.RelativeTimeFormatUnit, number]> = [
  ['year', 365 * 24 * 3600_000],
  ['month', 30 * 24 * 3600_000],
  ['week', 7 * 24 * 3600_000],
  ['day', 24 * 3600_000],
  ['hour', 3600_000],
  ['minute', 60_000],
];

const FORMAT = new Intl.RelativeTimeFormat('en', { numeric: 'auto' });

export function ago(at: string, now: number): string | null {
  const t = boundedDate(at, now);
  if (t === null) return null;
  const elapsed = now - t;
  for (const [unit, ms] of UNITS) {
    if (elapsed >= ms) return FORMAT.format(-Math.floor(elapsed / ms), unit);
  }
  return 'just now';
}
