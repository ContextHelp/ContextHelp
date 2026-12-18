/**
 * Element picker: hover outlines an element, click picks it, Esc
 * cancels. The outline lives in a closed shadow root on an
 * attribute-free host, so the page sees one bare element and nothing
 * else. Result: a CSS selector that resolves to exactly the picked
 * element, and the element as markdown.
 */
import { capMarkdown, htmlToMarkdown } from '../models/markdown';
import tokensCss from '../ui/tokens.css?inline';

/** Ancestors a selector path may climb above the picked element. */
export const MAX_ANCESTORS = 5;

export interface PickResult {
  selector: string;
  markdown: string;
  truncated: boolean;
}

export class PickerCancelled extends Error {
  constructor() {
    super('element picker cancelled');
    this.name = 'PickerCancelled';
  }
}

export class SelectorNotUnique extends Error {
  constructor() {
    super(`no unique selector within ${MAX_ANCESTORS} ancestors`);
    this.name = 'SelectorNotUnique';
  }
}

/** CSS identifier escape (CSSOM `serialize an identifier`). */
export function cssEscape(value: string): string {
  let out = '';
  for (let i = 0; i < value.length; i++) {
    const ch = value[i];
    const code = value.charCodeAt(i);
    if (code === 0) out += '�';
    else if (
      (code >= 0x1 && code <= 0x1f) ||
      code === 0x7f ||
      (i === 0 && code >= 0x30 && code <= 0x39) ||
      (i === 1 && code >= 0x30 && code <= 0x39 && value.charCodeAt(0) === 0x2d)
    ) {
      out += `\\${code.toString(16)} `;
    } else if (i === 0 && value.length === 1 && code === 0x2d) out += `\\${ch}`;
    else if (code >= 0x80 || ch === '-' || ch === '_' || /[0-9A-Za-z]/.test(ch)) out += ch;
    else out += `\\${ch}`;
  }
  return out;
}

function unique(doc: Document, selector: string, el: Element): boolean {
  const hits = doc.querySelectorAll(selector);
  return hits.length === 1 && hits[0] === el;
}

/** `tag#id` when the id is unique, else `tag.class…` plus `:nth-of-type` among same-tag siblings. */
function segment(el: Element, doc: Document): string {
  const tag = el.localName;
  if (el.id) {
    const byId = `${tag}#${cssEscape(el.id)}`;
    if (unique(doc, byId, el)) return byId;
  }
  const classes = Array.from(el.classList, (c) => `.${cssEscape(c)}`).join('');
  const parent = el.parentElement;
  if (!parent) return tag + classes;
  const same = Array.from(parent.children).filter((c) => c.localName === tag);
  const sameClass = classes ? same.filter((c) => c.matches(tag + classes)) : same;
  if (sameClass.length <= 1) return tag + classes;
  return `${tag}${classes}:nth-of-type(${same.indexOf(el) + 1})`;
}

/**
 * Selector for `el`: a `>` path from the element up through at most
 * {@link MAX_ANCESTORS} ancestors, cut at the first level that matches
 * exactly one element. Throws {@link SelectorNotUnique} otherwise.
 */
export function buildSelector(el: Element): string {
  const doc = el.ownerDocument;
  const parts: string[] = [];
  let node: Element | null = el;
  for (let depth = 0; node && depth <= MAX_ANCESTORS; depth++) {
    const seg = segment(node, doc);
    parts.unshift(seg);
    const selector = parts.join(' > ');
    if (unique(doc, selector, el)) return selector;
    if (node === doc.documentElement) break;
    node = node.parentElement;
  }
  throw new SelectorNotUnique();
}

/** The outline's sheet: the theme tokens, then the outline in --picker-outline. */
export const OUTLINE_CSS = `${tokensCss}
:host { all: initial; }
div {
  position: fixed; pointer-events: none; z-index: 2147483647; display: none;
  box-sizing: border-box; border: 2px solid var(--picker-outline);
  background: color-mix(in srgb, var(--picker-outline) 12%, transparent);
  border-radius: 2px;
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
  style.textContent = OUTLINE_CSS;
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
        resolve({ selector, ...elementMarkdown(el) });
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
