const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
const MONTH = 30 * DAY;
const YEAR = 365 * DAY;

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many} ago`;

/**
 * How long ago `at` (RFC 3339) was, in its one largest unit, rounded down:
 * "just now", "2 min ago", "3 h ago", "6 days ago", "10 months ago",
 * "2 years ago". A time ahead of `now` (a skewed clock) reads "just now";
 * an unreadable one reads as nothing.
 */
export function relativeTime(at: string, now: Date = new Date()): string {
  const t = Date.parse(at);
  if (Number.isNaN(t)) return '';
  const ms = now.getTime() - t;
  if (ms < MIN) return 'just now';
  if (ms < HOUR) return `${Math.floor(ms / MIN)} min ago`;
  if (ms < DAY) return `${Math.floor(ms / HOUR)} h ago`;
  if (ms < MONTH) return plural(Math.floor(ms / DAY), 'day', 'days');
  if (ms < YEAR) return plural(Math.floor(ms / MONTH), 'month', 'months');
  return plural(Math.floor(ms / YEAR), 'year', 'years');
}
