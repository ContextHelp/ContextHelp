import type { Capture, CaptureState } from '../models/captures';
import { BADGE_COUNT, BADGE_ERROR, BADGE_OFF, BADGE_QUEUED, type BadgeColors } from '../ui/badge-colors';

/** The toolbar button's title when the badge has no tooltip of its own (the manifest's default_title). */
export const BADGE_TITLE = 'ctxt';

/** The badge while page lookups are off: no count can be known. */
export const LOOKUPS_OFF_TEXT = '–';

/** Waiting to send: queued, held for another server, or parked on a rejected token. */
const WAITING: readonly CaptureState[] = ['queued', 'held', 'unauthorized'];
/** Needs attention: failed, refused by the server, or a rejected token. */
const ERROR: readonly CaptureState[] = ['failed', 'rejected', 'unauthorized'];

/** What every tab's badge shows whatever its page: from the captures, not the page. */
export interface BadgeStatus {
  /** Captures waiting to send, by the origin of the server each is bound to. */
  queued: Readonly<Record<string, number>>;
  error: boolean;
}

export const NO_STATUS: BadgeStatus = { queued: {}, error: false };

export function badgeStatus(captures: readonly Pick<Capture, 'state' | 'serverOrigin'>[]): BadgeStatus {
  const queued: Record<string, number> = {};
  let error = false;
  for (const c of captures) {
    if (WAITING.includes(c.state)) queued[c.serverOrigin] = (queued[c.serverOrigin] ?? 0) + 1;
    if (ERROR.includes(c.state)) error = true;
  }
  return { queued, error };
}

/** Captures waiting to send, across all servers. */
export function queuedTotal(status: BadgeStatus): number {
  return Object.values(status.queued).reduce((n, k) => n + k, 0);
}

export interface BadgeView extends Partial<BadgeColors> {
  text: string;
  title: string;
}

const plural = (n: number, one: string, many: string) => (n === 1 ? one : many);

/** The most a badge shows as a number; above, `999+` (the tooltip keeps the number). */
const BADGE_MAX = 999;
const badgeNumber = (n: number) => (n > BADGE_MAX ? `${BADGE_MAX}+` : String(n));

/**
 * One state at a time, highest first: error ("!"), captures queued
 * (amber count), this page captured before (green count), lookups off
 * (grey dash), else nothing.
 */
export function badgeView({
  status,
  count,
  lookupsOff,
}: {
  status: BadgeStatus;
  /** Captures of the tab's page; 0 when unknown. */
  count: number;
  lookupsOff: boolean;
}): BadgeView {
  if (status.error) return { text: '!', ...BADGE_ERROR, title: BADGE_TITLE };
  const queued = queuedTotal(status);
  if (queued > 0) {
    return { text: badgeNumber(queued), ...BADGE_QUEUED, title: `${queued} ${plural(queued, 'capture', 'captures')} queued` };
  }
  if (!lookupsOff && count > 0) {
    return { text: badgeNumber(count), ...BADGE_COUNT, title: `Captured ${count} ${plural(count, 'time', 'times')}` };
  }
  if (lookupsOff) return { text: LOOKUPS_OFF_TEXT, ...BADGE_OFF, title: BADGE_TITLE };
  return { text: '', title: BADGE_TITLE };
}
