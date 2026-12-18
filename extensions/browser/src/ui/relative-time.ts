const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
const MONTH = 30 * DAY;
const YEAR = 365 * DAY;

const unit = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many} ago`;

/**
 * How long ago `iso` was, in one unit rounded down: "just now", "2 min
 * ago", "5 hours ago", "1 day ago", "9 months ago", "3 years ago". A time
 * ahead of `now` (another clock) is "just now"; one that does not parse is ''.
 */
export function relativeTime(iso: string, now: number = Date.now()): string {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return '';
  const ms = now - t;
  if (ms < MIN) return 'just now';
  if (ms < HOUR) return `${Math.floor(ms / MIN)} min ago`;
  if (ms < DAY) return unit(Math.floor(ms / HOUR), 'hour');
  if (ms < MONTH) return unit(Math.floor(ms / DAY), 'day');
  if (ms < YEAR) return unit(Math.floor(ms / MONTH), 'month');
  return unit(Math.floor(ms / YEAR), 'year');
}
