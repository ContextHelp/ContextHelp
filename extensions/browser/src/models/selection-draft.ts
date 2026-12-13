/**
 * Size limits on a selection the in-page card stages. The worker checks
 * them (the draft comes from a script that shares the page's process); the
 * card keeps within them where it can (title, anchor) so a long page title
 * or quote never costs the user the capture.
 */
import { MAX_MARKDOWN_BYTES } from './markdown';

/** The selection text, in UTF-8 bytes: the page payload cap (NFR-4). */
export const MAX_SELECTION_BYTES = MAX_MARKDOWN_BYTES;

/** The note, in UTF-8 bytes: the server's note limit on a capture (`MaxAnalyzeNoteBytes`). */
export const MAX_NOTE_BYTES = 2 * 1024 * 1024;

/** The quote an anchor keeps, in UTF-8 bytes: the server's stored anchor limit (`MaxAnchorExactBytes`). */
export const MAX_ANCHOR_EXACT_BYTES = 16 * 1024;

/** The page title, in characters (code points). No server limit to mirror; a title is a line, not a document. */
export const MAX_TITLE_CHARS = 1024;

/**
 * An element's selector, in UTF-8 bytes. No server limit to mirror; the
 * picker's selectors climb at most a few ancestors, so a real one is far
 * shorter, and anything longer is not one the picker made.
 */
export const MAX_SELECTOR_BYTES = 4 * 1024;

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
