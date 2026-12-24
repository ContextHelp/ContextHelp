/**
 * Above page content: the largest z-index, for anything drawn on top of a
 * page. A literal, not a design value: it only stacks against the page.
 */
export const TOP_Z = '2147483647';

/**
 * Events that stop at the host of an in-page layer the user can act on, so
 * they never reach the page's bubbling handlers. Page listeners in the
 * capture phase on `window` or `document` run before the host and still see
 * these events, keys typed in the layer included: a closed shadow root
 * hides the layer's DOM, not its input.
 */
export const CONTAINED = ['keydown', 'keyup', 'keypress', 'mousedown', 'mouseup', 'pointerdown', 'pointerup', 'click', 'input'];

/** Stop every {@link CONTAINED} event at `host`. */
export function containEvents(host: EventTarget): void {
  for (const type of CONTAINED) host.addEventListener(type, (e) => e.stopPropagation());
}
