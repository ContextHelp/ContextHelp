// The toolbar badge is painted by the browser from the worker, which reads
// no CSS: its colours are named constants beside tokens.css, the light
// status tokens (badge-colors.test.ts keeps them equal).

export interface BadgeColors {
  /** The badge fill. */
  background: string;
  /** The text on it (Chrome 110+ and Firefox; elsewhere the browser picks). */
  color: string;
}

/** Text on every status fill: --destructive-foreground. */
export const ON_DARK_FILL = '#ffffff';

/** Needs attention, red "!": --destructive. */
export const BADGE_ERROR: BadgeColors = { background: '#b42318', color: ON_DARK_FILL };
/** Captures queued, amber count: --warning. */
export const BADGE_QUEUED: BadgeColors = { background: '#9a5b00', color: ON_DARK_FILL };
/** Captured before, green count: --success. */
export const BADGE_COUNT: BadgeColors = { background: '#1b7c4a', color: ON_DARK_FILL };
/** Lookups off, grey dash: --muted-foreground. */
export const BADGE_OFF: BadgeColors = { background: '#5b6470', color: ON_DARK_FILL };
