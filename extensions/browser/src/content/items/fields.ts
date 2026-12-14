/**
 * The field map (FR-24): built once from the first picked item (title =
 * the most prominent heading, else the longest link; link = its href;
 * authors = a byline; date = a time; summary = a summary-like block, else
 * the longest paragraph) and reused for every other item of the list. Each
 * field is a path from the item down to an element; an item without that
 * element just lacks the field. Reads the DOM only.
 */
import {
  ITEM_FIELDS,
  MAX_ITEM_CONTENT_BYTES,
  MAX_ITEM_LINE_CHARS,
  MAX_ITEM_SUMMARY_BYTES,
  cutBytes,
  cutChars,
  type ItemDraft,
  type ItemField,
  type ItemFields,
} from '../../models/item-draft';
import { cssEscape } from '../picker';

/** Where each mapped field sits below an item: a `>` path of `tag.class` steps. */
export type FieldMap = Partial<Record<ItemField, string>>;

const AUTHORS = /author|byline|creator|contributor/i;
const DATE = /date|published|posted/i;
const SUMMARY = /summary|abstract|snippet|desc|excerpt|teaser|blurb/i;

/** Collapsed text, as a person reads it. */
const textOf = (el: Element): string => (el.textContent ?? '').replace(/\s+/g, ' ').trim();

const hintOf = (el: Element): string =>
  [el.getAttribute('class'), el.getAttribute('itemprop'), el.getAttribute('rel')].filter(Boolean).join(' ');

/** The `tag.class` steps from `root` (exclusive) down to `el`. */
function pathTo(el: Element, root: Element): string {
  const steps: string[] = [];
  for (let n: Element | null = el; n && n !== root; n = n.parentElement) {
    steps.unshift(n.localName + Array.from(n.classList, (c) => `.${cssEscape(c)}`).join(''));
  }
  return steps.join(' > ');
}

/** `path` below `item`: as mapped, else by tags alone (an item whose classes differ a little). */
function find(item: Element, path: string): Element | null {
  try {
    return (
      item.querySelector(`:scope > ${path}`) ??
      item.querySelector(`:scope > ${path.replace(/\.[^\s>]+/g, '')}`)
    );
  } catch {
    return null;
  }
}

const isLink = (el: Element): el is HTMLAnchorElement => el.localName === 'a' && el.hasAttribute('href');

function titleOf(item: Element): Element | null {
  for (let level = 1; level <= 6; level++) {
    const h = Array.from(item.querySelectorAll(`h${level}`)).find((x) => textOf(x));
    if (h) return h;
  }
  const links = Array.from(item.querySelectorAll('a[href]')).filter((a) => textOf(a));
  return links.sort((a, b) => textOf(b).length - textOf(a).length)[0] ?? null;
}

function linkOf(item: Element, title: Element | null): Element | null {
  if (title) {
    if (isLink(title)) return title;
    const inner = title.querySelector('a[href]');
    if (inner) return inner;
    const outer = title.closest('a[href]');
    if (outer && item.contains(outer) && outer !== item) return outer;
  }
  return item.querySelector('a[href]');
}

function summaryOf(item: Element, taken: readonly (Element | null)[]): Element | null {
  const free = (el: Element) => !taken.some((t) => t && (t === el || el.contains(t) || t.contains(el)));
  const all = Array.from(item.querySelectorAll('*')).filter(free);
  const hinted = all.find((el) => SUMMARY.test(hintOf(el)) && textOf(el));
  if (hinted) return hinted;
  const paras = all.filter((el) => el.localName === 'p' && textOf(el));
  return paras.sort((a, b) => textOf(b).length - textOf(a).length)[0] ?? null;
}

/** The field map of `item`, the first pick: only the fields found in it. */
export function fieldMapFrom(item: Element): FieldMap {
  const all = Array.from(item.querySelectorAll('*'));
  const title = titleOf(item);
  const link = linkOf(item, title);
  const authors = all.find((el) => AUTHORS.test(hintOf(el)) && textOf(el)) ?? null;
  const date = all.find((el) => el.localName === 'time') ?? all.find((el) => DATE.test(hintOf(el)) && textOf(el)) ?? null;
  const summary = summaryOf(item, [title, link, authors, date]);
  const found: Record<ItemField, Element | null> = { title, link, authors, date, summary };
  const map: FieldMap = {};
  for (const f of ITEM_FIELDS) {
    const el = found[f];
    if (el && el !== item) map[f] = pathTo(el, item);
  }
  return map;
}

/** The fields a map has, in the bar's order. */
export const mappedFields = (map: FieldMap): ItemField[] => ITEM_FIELDS.filter((f) => map[f] !== undefined);

/** An http(s) link, absolute; anything else (a script link, a mail address) is none. */
function hrefOf(el: Element): string | undefined {
  const a = isLink(el) ? el : el.querySelector('a[href]');
  if (!a) return undefined;
  try {
    const url = new URL(a.getAttribute('href') ?? '', el.ownerDocument.baseURI);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : undefined;
  } catch {
    return undefined;
  }
}

function valueOf(field: ItemField, el: Element): string | undefined {
  switch (field) {
    case 'link':
      return hrefOf(el);
    case 'date':
      return cutChars((el.getAttribute('datetime') ?? '').trim() || textOf(el), MAX_ITEM_LINE_CHARS) || undefined;
    case 'summary':
      return cutBytes(textOf(el), MAX_ITEM_SUMMARY_BYTES) || undefined;
    default:
      return cutChars(textOf(el), MAX_ITEM_LINE_CHARS) || undefined;
  }
}

/**
 * What is staged for `item`: its text (cut to the limit) and each field of
 * `map` that `enabled` keeps and the item has.
 */
export function itemDraft(item: Element, map: FieldMap, enabled: ReadonlySet<ItemField>): ItemDraft {
  const fields: ItemFields = {};
  for (const f of ITEM_FIELDS) {
    const path = map[f];
    if (path === undefined || !enabled.has(f)) continue;
    const el = find(item, path);
    const v = el ? valueOf(f, el) : undefined;
    if (v) fields[f] = v;
  }
  return { content: cutBytes(textOf(item), MAX_ITEM_CONTENT_BYTES), fields };
}
