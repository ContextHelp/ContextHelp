// The toolbar badge is painted by the browser from the worker, which reads
// no CSS: its colours are named constants beside tokens.css. Error, count
// and lookups off are the light status tokens; queued is its own amber
// with dark text (badge-colors.test.ts holds every pair, as the design's
// badge sheet draws them).

export interface BadgeColors {
  /** The badge fill. */
  background: string;
  /** The text on it (Chrome 110+ and Firefox; elsewhere the browser picks). */
  color: string;
}

/** Text on the error, count and lookups-off fills: --destructive-foreground. */
export const ON_DARK_FILL = '#ffffff';

/** Needs attention, red "!": --destructive. */
export const BADGE_ERROR: BadgeColors = { background: '#b42318', color: ON_DARK_FILL };
/** Text on the queued amber: dark, 7.51:1 (white would be 2.2:1). */
export const BADGE_QUEUED_INK = '#2b1b00';
/** Captures queued, amber count, dark text. */
export const BADGE_QUEUED: BadgeColors = { background: '#e6a100', color: BADGE_QUEUED_INK };
/** Captured before, green count: --success. */
export const BADGE_COUNT: BadgeColors = { background: '#1b7c4a', color: ON_DARK_FILL };
/** Lookups off, grey dash: --muted-foreground. */
export const BADGE_OFF: BadgeColors = { background: '#566070', color: ON_DARK_FILL };
