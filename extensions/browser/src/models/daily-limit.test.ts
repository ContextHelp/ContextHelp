import { localDay } from './daily-limit';

describe('localDay', () => {
  it('is the local calendar date', () => {
    expect(localDay(new Date(2026, 0, 5, 0, 0).getTime())).toBe('2026-01-05');
    expect(localDay(new Date(2026, 0, 5, 23, 59).getTime())).toBe('2026-01-05');
  });

  // jest.config.cjs pins TZ to America/Los_Angeles.
  it('follows the local zone, not UTC', () => {
    // 07:59 UTC on the 13th is 23:59 on the 12th in Los Angeles.
    expect(localDay(Date.UTC(2026, 11, 13, 7, 59))).toBe('2026-12-12');
    expect(localDay(Date.UTC(2026, 11, 13, 8, 1))).toBe('2026-12-13');
  });
});
