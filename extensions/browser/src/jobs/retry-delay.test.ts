/** @jest-environment node */

import { ALARM_MIN_DELAY_MS, computeBackoffDelay, type BackoffPolicy } from '@exo/jobs';
import { ServerError } from '../api/errors';
import { CaptureSubmit } from './capture-submit';
import { MAX_RETRY_DELAY_MS, parseRetryAfter, retryAfterDelay } from './retry-delay';
import { DEFAULT_BASE_NS, DEFAULT_MAX_NS, JITTER_BOUNDS } from './testdata/retry-v1/jitter-bounds';

const NOW = Date.UTC(2026, 11, 17, 9, 0, 0);

describe('parseRetryAfter', () => {
  it.each([
    ['120', 120_000],
    [' 7 ', 7_000],
    ['0', 0],
  ])('delta-seconds %p -> %p ms', (value, ms) => {
    expect(parseRetryAfter(value, NOW)).toBe(ms);
  });

  it('an HTTP date: the time from now until it', () => {
    expect(parseRetryAfter(new Date(NOW + 90_000).toUTCString(), NOW)).toBe(90_000);
    expect(parseRetryAfter('Thu, 17 Dec 2026 09:05:00 GMT', NOW)).toBe(300_000);
  });

  it('an HTTP date already past: no wait', () => {
    expect(parseRetryAfter('Thu, 17 Dec 2026 08:00:00 GMT', NOW)).toBe(0);
  });

  it.each(['', 'soon', '-5', '1.5', '120s', '1e3', '2026-12-17', 'Thu, 99 Foo 2026 GMT'])('unreadable %p: none', (value) => {
    expect(parseRetryAfter(value, NOW)).toBeUndefined();
  });
});

describe('retryAfterDelay', () => {
  const err = (status: number, retryAfter?: string) => new ServerError(status, {}, retryAfter);

  it('a 503 or 429 carrying Retry-After: its wait, unclamped (the runtime caps it)', () => {
    expect(retryAfterDelay(err(503, '120'), NOW)).toBe(120_000);
    expect(retryAfterDelay({ status: 429, retryAfter: '7' }, NOW)).toBe(7_000);
    expect(retryAfterDelay(err(503, '7200'), NOW)).toBe(7_200_000);
  });

  it('any other failure, or no readable header: none, so the policy applies', () => {
    expect(retryAfterDelay(err(500, '120'), NOW)).toBeUndefined();
    expect(retryAfterDelay(err(503), NOW)).toBeUndefined();
    expect(retryAfterDelay(err(503, 'soon'), NOW)).toBeUndefined();
    expect(retryAfterDelay(new TypeError('Failed to fetch'), NOW)).toBeUndefined();
    expect(retryAfterDelay(null, NOW)).toBeUndefined();
  });

  it('the hard cap is an hour', () => {
    expect(MAX_RETRY_DELAY_MS).toBe(3_600_000);
  });
});

describe('capture backoff policy', () => {
  const policy = CaptureSubmit.backoff;
  const opts = (r: number) => ({ random: () => r, minDelayMs: ALARM_MIN_DELAY_MS });

  it('the ceiling stops at 5 min: past it, the top draw is floor + 5 min', () => {
    expect(Math.round(computeBackoffDelay(policy, 20, opts(1)))).toBe(ALARM_MIN_DELAY_MS + 300_000);
    expect(computeBackoffDelay(policy, 20, opts(0))).toBe(ALARM_MIN_DELAY_MS);
  });

  it('within 8 tries the ceiling is 64 s at most: every delay under 94 s', () => {
    const top = Array.from({ length: CaptureSubmit.tries - 1 }, (_, i) => computeBackoffDelay(policy, i + 1, opts(1)));
    expect(Math.max(...top)).toBeLessThan(ALARM_MIN_DELAY_MS + 64_000);
  });
});

/** Nanoseconds as an Exo duration string (milliseconds, fractions allowed). */
const ms = (ns: number) => `${ns / 1e6}ms`;

/** A small deterministic [0, 1) source. */
function seeded(seed: number) {
  let s = seed >>> 0;
  return () => {
    s = (Math.imul(s, 1664525) + 1013904223) >>> 0;
    return s / 2 ** 32;
  };
}

describe('kit retry-v1 jitter_bounds through the runtime backoff', () => {
  it.each(JITTER_BOUNDS.map((v) => [v.name, v] as const))('%s', (_name, v) => {
    const policy: BackoffPolicy = {
      strategy: 'exponential',
      base: ms(v.config.base_ns ?? DEFAULT_BASE_NS),
      max: ms(v.config.max_ns ?? DEFAULT_MAX_NS),
      jitter: 'full',
    };
    const failures = v.attempt + 1;
    const top = v.max_ns / 1e6;
    expect(computeBackoffDelay(policy, failures, { random: () => 0 })).toBe(0);
    expect(computeBackoffDelay(policy, failures, { random: () => 1 })).toBeCloseTo(top, 9);
    expect(computeBackoffDelay({ ...policy, jitter: 'none' }, failures)).toBe(top);
    const rand = seeded(v.attempt + 1);
    for (let i = 0; i < 1000; i++) {
      const d = computeBackoffDelay(policy, failures, { random: rand });
      expect(d).toBeGreaterThanOrEqual(0);
      expect(d).toBeLessThanOrEqual(top);
    }
  });
});
