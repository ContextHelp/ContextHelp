import { relativeTime } from './relative-time';

const NOW = new Date('2026-12-18T12:00:00Z');
const before = (ms: number) => new Date(NOW.getTime() - ms).toISOString();
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

describe('relativeTime: one unit, rounded down', () => {
  it.each([
    [0, 'just now'],
    [59_000, 'just now'],
    [MIN, '1 min ago'],
    [2 * MIN + 59_000, '2 min ago'],
    [59 * MIN, '59 min ago'],
    [HOUR, '1 h ago'],
    [3 * HOUR + 59 * MIN, '3 h ago'],
    [23 * HOUR, '23 h ago'],
    [DAY, '1 day ago'],
    [6 * DAY, '6 days ago'],
    [30 * DAY, '1 month ago'],
    [300 * DAY, '10 months ago'],
    [365 * DAY, '1 year ago'],
    [800 * DAY, '2 years ago'],
  ])('%p ms before reads %p', (ms, text) => {
    expect(relativeTime(before(ms), NOW)).toBe(text);
  });

  it('a time ahead of the clock (a skewed device) reads as just now', () => {
    expect(relativeTime(new Date(NOW.getTime() + 5 * MIN).toISOString(), NOW)).toBe('just now');
  });

  it('an unreadable time reads as nothing', () => {
    expect(relativeTime('not a date', NOW)).toBe('');
  });
});
