import { relativeTime } from './relative-time';

const NOW = Date.parse('2026-12-18T12:00:00Z');
const ago = (ms: number) => new Date(NOW - ms).toISOString();
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

describe('relativeTime: one unit, rounded down', () => {
  it.each<[string, string, string]>([
    ['under a minute', ago(30_000), 'just now'],
    ['a time ahead of the clock', ago(-5 * MIN), 'just now'],
    ['minutes', ago(2 * MIN + 30_000), '2 min ago'],
    ['one hour', ago(HOUR), '1 hour ago'],
    ['hours', ago(5 * HOUR), '5 hours ago'],
    ['one day', ago(DAY + HOUR), '1 day ago'],
    ['days', ago(29 * DAY), '29 days ago'],
    ['one month', ago(31 * DAY), '1 month ago'],
    ['months', ago(9 * 30 * DAY + DAY), '9 months ago'],
    ['one year', ago(366 * DAY), '1 year ago'],
    ['years', ago(3 * 366 * DAY), '3 years ago'],
  ])('%s', (_, iso, text) => {
    expect(relativeTime(iso, NOW)).toBe(text);
  });

  it('a time that does not parse: empty', () => {
    expect(relativeTime('yesterday', NOW)).toBe('');
  });
});
