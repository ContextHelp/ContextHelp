/**
 * Element picker: hover outlines an element, click picks it, Esc
 * cancels. The outline lives in a closed shadow root on an
 * attribute-free host, so the page sees one bare element and nothing
 * else.
 */
import { TOP_Z } from './layer';

export class PickerCancelled extends Error {
  constructor() {
    super('element picker cancelled');
    this.name = 'PickerCancelled';
  }
}

/** Where the outline goes and how it stays out of the way; how it looks is the caller's `css`. */
const OUTLINE_CSS = `
:host { all: initial; }
div { position: fixed; pointer-events: none; z-index: ${TOP_Z}; display: none; box-sizing: border-box; }`;

/** The clear sheet of `cover`, under the outline. Shown whatever the page does to its own elements. */
const COVER_CSS = `
:host { display: block !important; }
section { position: fixed; inset: 0; z-index: ${TOP_Z}; cursor: crosshair; }`;

let active: (() => void) | undefined;

export interface PickOptions<T> {
  /**
   * What the pick resolves to. Read in the click itself, before the page
   * can react to it; a throw rejects the pick.
   */
  read(el: Element): T;
  /** The look of the outline: a rule for `div`, and the properties it uses. */
  css: string;
  /** Aborting cancels the picker like Esc. */
  signal?: AbortSignal;
  doc?: Document;
  /**
   * Elements the picker leaves alone (the caller's own tools): a click or
   * hover on them is neither a pick nor swallowed.
   */
  exclude?: readonly Element[];
  /**
   * Lay a clear sheet over the page and find the element through it. That
   * reaches what gets no click of its own (a disabled button, a frame), and
   * the page shows no hover effects. The wheel then scrolls the page, not a
   * box inside it. @default false
   */
  cover?: boolean;
  /**
   * Where the picker's own element goes; the root element by default. While
   * a page shows a modal dialog, only what is inside it can be used.
   */
  parent?: Element;
  /**
   * The element to outline and pick for the one under the pointer, or null
   * for none. By default, that element.
   */
  target?(el: Element): Element | null;
  /**
   * The outlined element, each time it changes; null once there is none.
   * With it, the outline also goes while the pointer is on nothing to pick;
   * without it, it stays on the last element.
   */
  onHover?(el: Element | null): void;
}

/**
 * Let the user pick an element. Resolves on click, rejects with
 * {@link PickerCancelled} on Esc, abort, or when another picker starts.
 */
export function pickElement<T>(options: PickOptions<T>): Promise<T> {
  active?.();
  const doc = options.doc ?? document;
  const host = doc.createElement('div');
  const shadow = host.attachShadow({ mode: 'closed' });
  const style = doc.createElement('style');
  style.textContent = options.css + OUTLINE_CSS + (options.cover ? COVER_CSS : '');
  const outline = doc.createElement('div');
  shadow.append(style);
  if (options.cover) shadow.append(doc.createElement('section'));
  shadow.append(outline);
  (options.parent ?? doc.documentElement).append(host);

  return new Promise<T>((resolve, reject) => {
    /** The page's element under the event; null for our own, the caller's, and the root. */
    const onCover = (e: Event): boolean => options.cover === true && e.target === host;
    const under = (e: Event): Element | null => {
      let t: EventTarget | null | undefined = e.target;
      if (onCover(e)) {
        const { clientX, clientY } = e as MouseEvent;
        t = doc.elementsFromPoint(clientX, clientY).find((x) => x !== host);
      }
      if (!(t instanceof Element) || t === host || t === doc.documentElement) return null;
      return options.exclude?.some((x) => x.contains(t)) ? null : t;
    };
    const target = (e: Event): Element | null => {
      const el = under(e);
      return el && options.target ? options.target(el) : el;
    };

    let hovered: Element | null = null;
    const hover = (el: Element | null) => {
      if (el === hovered) return;
      hovered = el;
      options.onHover?.(el);
    };

    const onOver = (e: Event) => {
      const el = target(e);
      if (!el) {
        if (options.onHover) {
          outline.style.display = 'none';
          hover(null);
        }
        return;
      }
      const r = el.getBoundingClientRect();
      Object.assign(outline.style, {
        display: 'block',
        top: `${r.top}px`,
        left: `${r.left}px`,
        width: `${r.width}px`,
        height: `${r.height}px`,
      });
      hover(el);
    };

    const swallow = (e: Event) => {
      if (!onCover(e) && !under(e)) return;
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation();
    };

    const onClick = (e: Event) => {
      const el = target(e);
      swallow(e);
      if (!el) return;
      cleanup();
      try {
        resolve(options.read(el));
      } catch (err) {
        reject(err);
      }
    };

    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      e.stopPropagation();
      cancel();
    };

    const cancel = () => {
      cleanup();
      reject(new PickerCancelled());
    };

    // Only real user input counts. A page script can find the host and
    // dispatch its own events; those are untrusted, so a page can neither
    // pick an element, move the outline nor cancel the picker.
    const userOnly =
      <E extends Event>(fn: (e: E) => void) =>
      (e: E) => {
        if (e.isTrusted) fn(e);
      };

    const listeners: Array<[string, (e: never) => void]> = [
      // Over the sheet, only the pointer moves: it never enters another element.
      [options.cover ? 'mousemove' : 'mouseover', userOnly(onOver)],
      ['pointerdown', userOnly(swallow)],
      ['pointerup', userOnly(swallow)],
      ['mousedown', userOnly(swallow)],
      ['mouseup', userOnly(swallow)],
      ['click', userOnly(onClick)],
      ['keydown', userOnly(onKey)],
    ];

    // Capture phase on the window: these run before the target's own and
    // bubble listeners. A page capture listener on window added earlier
    // still runs first and can stop the event, so a page can block a pick;
    // it cannot forge one (see userOnly).
    const view: EventTarget = doc.defaultView ?? doc;

    function cleanup() {
      for (const [type, fn] of listeners) view.removeEventListener(type, fn as EventListener, true);
      options.signal?.removeEventListener('abort', cancel);
      host.remove();
      hover(null);
      if (active === cancel) active = undefined;
    }

    if (options.signal?.aborted) return cancel();
    for (const [type, fn] of listeners) view.addEventListener(type, fn as EventListener, true);
    options.signal?.addEventListener('abort', cancel, { once: true });
    active = cancel;
  });
}
