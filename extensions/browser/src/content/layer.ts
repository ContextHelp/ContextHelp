/**
 * Above page content: the largest z-index, for the in-page card, the
 * ingest preview and the highlight layer. A literal with no theme token
 * (stacking against the page, not a design value).
 */
export const TOP_Z = '2147483647';

/**
 * Events that stop at the host of each in-page layer the user can act on
 * (card, capture mode, ingest preview), so they never reach the page's
 * bubbling handlers. Page listeners in the capture phase on `window` or
 * `document` run before the host and still see these events, keys typed in
 * the card's note included: a closed shadow root hides the layer's DOM, not
 * its input.
 */
export const CONTAINED = ['keydown', 'keyup', 'keypress', 'mousedown', 'mouseup', 'pointerdown', 'pointerup', 'click', 'input'];
