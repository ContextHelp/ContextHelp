/**
 * Size limits on a selection the in-page card stages. The worker checks
 * them (the draft comes from a script that shares the page's process); the
 * card keeps within them where it can (title, anchor) so a long page title
 * or quote never costs the user the capture.
 */
import { MAX_MARKDOWN_BYTES } from './markdown';

/** The selection text, in UTF-8 bytes: the page payload cap. */
export const MAX_SELECTION_BYTES = MAX_MARKDOWN_BYTES;

/** The note, in UTF-8 bytes: the server's note limit on a capture (`MaxAnalyzeNoteBytes`). */
export const MAX_NOTE_BYTES = 2 * 1024 * 1024;

/** The quote an anchor keeps, in UTF-8 bytes: the server's stored anchor limit (`MaxAnchorExactBytes`). */
export const MAX_ANCHOR_EXACT_BYTES = 16 * 1024;

/** The page title, in characters (code points). No server limit to mirror; a title is a line, not a document. */
export const MAX_TITLE_CHARS = 1024;

/**
 * An element's selector, in UTF-8 bytes. No server limit to mirror; a
 * selector climbs only until it names one element, so a real one is far
 * shorter, and anything longer is not one the picker made.
 */
export const MAX_SELECTOR_BYTES = 4 * 1024;

/** One step of an element selector: a tag name with its place among same-tag siblings, or a place among all. */
const STEP = String.raw`(?:[a-z][a-z0-9]*(?::nth-of-type\([1-9][0-9]*\))?|\*(?::nth-child\([1-9][0-9]*\))?)`;
const POSITION_SELECTOR = new RegExp(`^${STEP}(?: > ${STEP})*$`, 'i');

/**
 * Whether `s` has the shape the element picker makes: steps of tag names
 * and positions joined by " > ", within `MAX_SELECTOR_BYTES`. No id,
 * class or attribute fits, so a selector of this shape carries no page
 * value; the worker holds element selectors to it before storing or
 * sending one.
 */
export function isPositionSelector(s: unknown): s is string {
  return typeof s === 'string' && utf8Bytes(s) <= MAX_SELECTOR_BYTES && POSITION_SELECTOR.test(s);
}
/** Most elements one element capture holds (the server's limit). */
export const MAX_CAPTURE_ELEMENTS = 50;
/** Longest label a picked element is shown with in the side panel, ellipsis included. */
export const MAX_ELEMENT_LABEL = 40;

/** The UTF-8 length of `s` (a lone surrogate counts as the 3-byte replacement character). */
export function utf8Bytes(s: string): number {
  let n = 0;
  for (const ch of s) {
    const cp = ch.codePointAt(0)!;
    n += cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
  }
  return n;
}

/** The length of `s` in code points, as a person counts characters. */
export const codePoints = (s: string): number => Array.from(s).length;
