import { ago } from './ago';

/** The fixed wall clock: 2026-12-18 noon UTC. */
const NOW = Date.parse('2026-12-18T12:00:00Z');

describe('ago: how long ago, in one unit', () => {
  it.each([
    ['2026-03-18T12:00:00Z', '9 months ago'],
    ['2026-12-17T12:00:00Z', 'yesterday'],
    ['2026-12-18T11:59:30Z', 'just now'],
    // A server clock ahead of this one, by up to 5 minutes.
    ['2026-12-18T12:05:00Z', 'just now'],
    ['2000-01-01T00:00:00Z', '26 years ago'],
  ])('%s: %s', (at, text) => {
    expect(ago(at, NOW)).toBe(text);
  });

  it.each([
    ['more than 5 minutes ahead', '2026-12-18T12:05:01Z'],
    ['before 2000', '1999-12-31T23:59:59Z'],
    ['not a date', 'last spring'],
  ])('%s: none', (_, at) => {
    expect(ago(at, NOW)).toBeNull();
  });
});
