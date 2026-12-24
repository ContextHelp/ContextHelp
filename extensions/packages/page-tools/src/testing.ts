/**
 * Dispatch an event the way the browser does for real user input:
 * `isTrusted === true`. `dispatchEvent` always yields an untrusted event
 * (that is what page scripts get), so this reaches into jsdom's event
 * implementation, the same path jsdom uses for its own trusted events.
 * Test-only; throws if jsdom's internals change rather than silently
 * dispatching an untrusted event.
 */
type Impl = { isTrusted: boolean; _dispatch(event: Impl): boolean };

function implOf(wrapper: object): Impl {
  const sym = Object.getOwnPropertySymbols(wrapper).find((s) => s.description === 'impl');
  const impl = sym && (wrapper as Record<symbol, Impl | undefined>)[sym];
  if (!impl) throw new Error('user-event: jsdom implementation not found');
  return impl;
}

export function userDispatch(target: EventTarget, event: Event): boolean {
  const ev = implOf(event);
  ev.isTrusted = true;
  const t = implOf(target);
  if (typeof t._dispatch !== 'function') throw new Error('user-event: jsdom _dispatch not found');
  const notCancelled = t._dispatch(ev);
  if (!event.isTrusted) throw new Error('user-event: event was not dispatched as trusted');
  return notCancelled;
}

export const userClick = (el: Element): boolean =>
  userDispatch(el, new MouseEvent('click', { bubbles: true, cancelable: true, composed: true }));

export const userKey = (target: EventTarget, key: string): boolean =>
  userDispatch(target, new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
