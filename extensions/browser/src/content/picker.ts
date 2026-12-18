/**
 * Element picker: hover outlines an element, click picks it, Esc
 * cancels. The outline lives in a closed shadow root on an
 * attribute-free host, so the page sees one bare element and nothing
 * else. Result: a CSS selector that resolves to exactly the picked
 * element, and the element as markdown. The selector is sent to the
 * server, so it holds no page values: standard tag names and positions
 * only. No id, class or attribute of the page is ever in it, and a custom
 * or unknown tag is named by position alone.
 */
import tokensCss from '../ui/tokens.css?inline';
import { capMarkdown, htmlToMarkdown } from '../models/markdown';
import { MAX_ELEMENT_LABEL } from '../models/selection-draft';

export interface PickResult {
  selector: string;
  /** How the side panel names the element (`elementLabel`); shown there, never sent. */
  label: string;
  markdown: string;
  truncated: boolean;
}


/**
 * How the element is named to the user: its tag and its first class, as
 * `figure.chart`. Page words, so for display only (the side panel's staged
 * list, the numbered labels on the page); the selector sent stays
 * positions only.
 */
export function elementLabel(el: Element): string {
  const first = el.classList[0];
  const label = first ? `${el.localName}.${first}` : el.localName;
  const cps = [...label];
  return cps.length > MAX_ELEMENT_LABEL ? `${cps.slice(0, MAX_ELEMENT_LABEL - 1).join('')}…` : label;
}

export class PickerCancelled extends Error {
  constructor() {
    super('element picker cancelled');
    this.name = 'PickerCancelled';
  }
}

export class SelectorNotUnique extends Error {
  constructor() {
    super('no selector names only this element');
    this.name = 'SelectorNotUnique';
  }
}

function unique(doc: Document, selector: string, el: Element): boolean {
  const hits = doc.querySelectorAll(selector);
  return hits.length === 1 && hits[0] === el;
}

const HTML_NS = 'http://www.w3.org/1999/xhtml';
const SVG_NS = 'http://www.w3.org/2000/svg';

/**
 * The tag a selector may name for `el`: a known HTML or SVG element's,
 * else null. A custom element's name (it holds a hyphen), a tag the
 * browser does not know, any MathML name (one interface for known and
 * unknown alike) and any other namespace's name are the page's own words.
 * Fails closed: no window to tell by, no tag.
 */
function standardTag(el: Element): string | null {
  const tag = el.localName;
  if (!/^[a-z][a-z0-9]*$/i.test(tag)) return null;
  const view = el.ownerDocument.defaultView;
  if (!view) return null;
  if (el.namespaceURI === HTML_NS) return el instanceof view.HTMLUnknownElement ? null : tag;
  // An unknown SVG name gets the bare SVGElement interface; a known one, its own.
  if (el.namespaceURI === SVG_NS) return Object.getPrototypeOf(el) === view.SVGElement.prototype ? null : tag;
  return null;
}

/**
 * `el`'s step in a path: `tag`, or `tag:nth-of-type(n)` among same-tag
 * siblings; `*:nth-child(n)` for a tag that is not standard.
 */
function step(el: Element): string {
  const parent = el.parentElement;
  const tag = standardTag(el);
  if (!parent) return tag ?? '*';
  const siblings = Array.from(parent.children);
  if (!tag) return `*:nth-child(${siblings.indexOf(el) + 1})`;
  const same = siblings.filter((c) => c.localName === el.localName);
  return same.length <= 1 ? tag : `${tag}:nth-of-type(${same.indexOf(el) + 1})`;
}

/**
 * Selector for `el`: a `>` path of steps from the element up, cut at the
 * first level that matches exactly one element; the root always does.
 * Throws {@link SelectorNotUnique} when none does (a detached element).
 */
export function buildSelector(el: Element): string {
  const doc = el.ownerDocument;
  const parts: string[] = [];
  for (let node: Element | null = el; node; node = node.parentElement) {
    parts.unshift(step(node));
    const selector = parts.join(' > ');
    if (unique(doc, selector, el)) return selector;
  }
  throw new SelectorNotUnique();
}

// The hovered element: a dashed outline in the theme's ink on a faint
// tint of it, apart from the solid outlines of elements already staged,
// with a halo of the theme's ground so it shows on a light or a dark page.
// The theme's tokens come in with the sheet (this root holds no other);
// under forced colours, the system's text and canvas colours.
const OUTLINE_CSS = `
:host { all: initial; }
div {
  position: fixed; pointer-events: none; z-index: 2147483647; display: none;
  box-sizing: border-box; border: 2px dashed var(--foreground);
  background: color-mix(in srgb, var(--foreground) 5%, transparent);
  box-shadow: 0 0 0 2px var(--background); border-radius: 0;
}
@media (forced-colors: active) {
  div { border-color: CanvasText; box-shadow: 0 0 0 2px Canvas; background: transparent; }
}`;

let active: (() => void) | undefined;

export interface PickerOptions {
  /** Aborting cancels the picker like Esc. */
  signal?: AbortSignal;
  doc?: Document;
  /**
   * Elements the picker leaves alone (capture mode's toolbar): a click or
   * hover on them is neither a pick nor swallowed.
   */
  exclude?: readonly Element[];
}

/**
 * Let the user pick an element. Resolves on click, rejects with
 * {@link PickerCancelled} on Esc, abort, or when another picker starts.
 */
export function startPicker(options: PickerOptions = {}): Promise<PickResult> {
  active?.();
  const doc = options.doc ?? document;
  const host = doc.createElement('div');
  const shadow = host.attachShadow({ mode: 'closed' });
  const style = doc.createElement('style');
  style.textContent = tokensCss + OUTLINE_CSS;
  const outline = doc.createElement('div');
  shadow.append(style, outline);
  doc.documentElement.append(host);

  return new Promise<PickResult>((resolve, reject) => {
    const target = (e: Event): Element | null => {
      const t = e.target;
      if (!(t instanceof Element) || t === host || t === doc.documentElement) return null;
      return options.exclude?.some((x) => x.contains(t)) ? null : t;
    };

    const onOver = (e: Event) => {
      const el = target(e);
      if (!el) return;
      const r = el.getBoundingClientRect();
      Object.assign(outline.style, {
        display: 'block',
        top: `${r.top}px`,
        left: `${r.left}px`,
        width: `${r.width}px`,
        height: `${r.height}px`,
      });
    };

    const swallow = (e: Event) => {
      if (!target(e)) return;
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation();
    };

    const onClick = (e: Event) => {
      const el = target(e);
      if (!el) return;
      swallow(e);
      cleanup();
      try {
        const selector = buildSelector(el);
        resolve({ selector, label: elementLabel(el), ...elementMarkdown(el) });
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
      ['mouseover', userOnly(onOver)],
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
      if (active === cancel) active = undefined;
    }

    if (options.signal?.aborted) return cancel();
    for (const [type, fn] of listeners) view.addEventListener(type, fn as EventListener, true);
    options.signal?.addEventListener('abort', cancel, { once: true });
    active = cancel;
  });
}

/** `el` as markdown, capped: what a pick or a named element yields. */
export function elementMarkdown(el: Element): { markdown: string; truncated: boolean } {
  return capMarkdown(htmlToMarkdown(el.outerHTML).trim());
}
