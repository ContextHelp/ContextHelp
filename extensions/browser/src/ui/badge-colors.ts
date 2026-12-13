// The toolbar badge is painted by the browser from the worker, which reads
// no CSS: its colours are named constants beside tokens.css, the light
// --primary pair (badge-colors.test.ts keeps them equal).

/** --primary: the badge fill. */
export const BADGE_BACKGROUND = '#00d9ff';
/** --primary-foreground: the count on it. */
export const BADGE_TEXT = '#1a2332';
