/**
 * CSS selectors that name exactly one element.
 *
 * By default a selector holds no page values: standard tag names and
 * positions only. No id, class or attribute of the page is ever in it, and
 * a custom or unknown tag is named by position alone. `names` lets the
 * names people chose in, for a reader who has to find the element in the
 * page's source.
 */

export class SelectorNotUnique extends Error {
  constructor() {
    super('no selector names only this element');
    this.name = 'SelectorNotUnique';
  }
}

export interface SelectorOptions {
  /**
   * Use the ids and class names people chose (`section.plans`, `#prices`),
   * and custom tag names. They can carry details about the page or its
   * user, so the selector is no longer free of page values. Names that look
   * generated, or that come and go with the state of the page, stay out.
   * @default false
   */
  names?: boolean;
  /**
   * Keep the whole path from `body` (or from a chosen id with `names`)
   * instead of the shortest one that is unique now. Longer, but it keeps
   * naming the same element when the page around it changes.
   * @default false
   */
  anchored?: boolean;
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

/** Lowercase words joined by `-` or `_`: how people write names, and generators rarely do. */
const CHOSEN = /^[a-z]{2,}(?:(?:--?|__?)[a-z]{2,})*$/;
/** Classes that come and go while a page is used. */
const STATE =
  /^(?:is|has|js)-|(?:^|-)(?:active|open|opened|closed|hover|focus|focused|selected|current|visible|hidden|show|shown|loading|loaded|disabled|expanded|collapsed)$/;
const MAX_NAME = 32;

const isChosen = (name: string): boolean => name.length <= MAX_NAME && CHOSEN.test(name) && !STATE.test(name);

/**
 * `el`'s step in a path: `tag`, or `tag:nth-of-type(n)` among same-tag
 * siblings; `*:nth-child(n)` for a tag that is not standard. With `names`,
 * the tag's first chosen class follows it, and a custom tag is named.
 */
function step(el: Element, names: boolean): string {
  const parent = el.parentElement;
  const tag = standardTag(el) ?? (names && /^[a-z][a-z0-9-]*$/.test(el.localName) ? el.localName : null);
  if (!parent) return tag ?? '*';
  const siblings = Array.from(parent.children);
  if (!tag) return `*:nth-child(${siblings.indexOf(el) + 1})`;
  const chosen = names ? Array.from(el.classList).find(isChosen) : undefined;
  const same = siblings.filter((c) => c.localName === el.localName);
  const at = same.length <= 1 ? '' : `:nth-of-type(${same.indexOf(el) + 1})`;
  return `${tag}${chosen ? `.${chosen}` : ''}${at}`;
}

/**
 * Selector for `el`: a `>` path of steps from the element up, cut at the
 * first level that matches exactly one element; the root always does.
 * Throws {@link SelectorNotUnique} when none does (a detached element).
 */
export function buildSelector(el: Element, { names = false, anchored = false }: SelectorOptions = {}): string {
  const doc = el.ownerDocument;
  const parts: string[] = [];
  for (let node: Element | null = el; node; node = node.parentElement) {
    const byId = names && isChosen(node.id) && unique(doc, `#${node.id}`, node);
    parts.unshift(byId ? `#${node.id}` : step(node, names));
    if (anchored && !byId && node.parentElement && node !== doc.body) continue;
    const selector = parts.join(' > ');
    if (unique(doc, selector, el)) return selector;
  }
  throw new SelectorNotUnique();
}

/** The one element `selector` names; null when it is gone, there are several, or it is not a selector. */
export function findBySelector(selector: string, doc: Document = document): Element | null {
  try {
    const hits = doc.querySelectorAll(selector);
    return hits.length === 1 ? hits[0] : null;
  } catch {
    return null;
  }
}
