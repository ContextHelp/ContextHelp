/**
 * Retry delays for capture submit. The class backoff (exponential from 1 s,
 * ceiling capped at 5 min, full jitter) is drawn by the job runtime above
 * the alarm floor; a server that asks to wait (429 or 503 with Retry-After)
 * sets the next delay itself, and every delay, either way, is held to an
 * hour by the runtime.
 */
import { ALARM_MIN_DELAY_MS, type BackoffPolicy } from '@exo/jobs';

/**
 * Floor of every retry delay: chrome.alarms fires no sooner than 30 s, so
 * the recorded next attempt is when the browser can actually wake.
 */
export const RETRY_MIN_DELAY_MS = ALARM_MIN_DELAY_MS;

/**
 * Hard cap on any one retry delay, policy or Retry-After: 1 h, the cap
 * ADR-092 rule 27 puts on a capture retry. A longer Retry-After is clamped.
 */
export const MAX_RETRY_DELAY_MS = 3_600_000;

/** capture.submit backoff: delay n drawn from [floor, floor + min(1 s·2^(n−1), 5 min)). */
export const CAPTURE_BACKOFF: BackoffPolicy = { strategy: 'exponential', base: '1s', max: '5m', jitter: 'full' };

/** Statuses whose Retry-After asks the client to wait before trying again. */
const WAIT_STATUSES: ReadonlySet<number> = new Set([429, 503]);

// RFC 9110 HTTP-date: IMF-fixdate, plus the obsolete RFC 850 and asctime forms.
const IMF_FIXDATE = /^[A-Z][a-z]{2}, \d{2} [A-Z][a-z]{2} \d{4} \d{2}:\d{2}:\d{2} GMT$/;
const RFC850 = /^[A-Z][a-z]+, \d{2}-[A-Z][a-z]{2}-\d{2} \d{2}:\d{2}:\d{2} GMT$/;
const ASCTIME = /^[A-Z][a-z]{2} [A-Z][a-z]{2} [ \d]\d \d{2}:\d{2}:\d{2} \d{4}$/;

/**
 * A Retry-After value as ms from `now`: delta-seconds, or an HTTP-date (0
 * once it has passed). Anything else, a fraction or a signed number
 * included, is undefined.
 */
export function parseRetryAfter(value: string, now: number): number | undefined {
  const v = value.trim();
  if (/^\d+$/.test(v)) return Number(v) * 1000;
  if (!IMF_FIXDATE.test(v) && !RFC850.test(v) && !ASCTIME.test(v)) return undefined;
  const at = Date.parse(ASCTIME.test(v) ? `${v} GMT` : v);
  if (Number.isNaN(at)) return undefined;
  return Math.max(0, at - now);
}

/**
 * The wait a failed attempt's server asked for: its Retry-After, when the
 * error is a 429 or 503 carrying a readable one; otherwise undefined, and
 * the class backoff applies. Not capped here: the runtime holds it to
 * MAX_RETRY_DELAY_MS and reports the clamp.
 */
export function retryAfterDelay(error: unknown, now: number): number | undefined {
  if (typeof error !== 'object' || error === null) return undefined;
  const { status, retryAfter } = error as { status?: unknown; retryAfter?: unknown };
  if (typeof status !== 'number' || !WAIT_STATUSES.has(status) || typeof retryAfter !== 'string') return undefined;
  return parseRetryAfter(retryAfter, now);
}
