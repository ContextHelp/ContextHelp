/**
 * List items (FR-24): what the item picker hands the worker for each picked
 * item, and the size limits on it. The worker checks every limit (the draft
 * comes from a script that shares the page's process); the picker keeps
 * within them where it can (it cuts long text) so one long item never costs
 * the user the batch.
 */
import type { Stance } from './captures';
import { codePoints, utf8Bytes } from './selection-draft';

/** The fields an item may carry, in the order the bar offers them (docs/api/api-rest.md, `POST /capture/item`). */
export const ITEM_FIELDS = ['title', 'link', 'authors', 'date', 'summary'] as const;

export type ItemField = (typeof ITEM_FIELDS)[number];

/** What the picker mapped out of one item; each field optional. */
// Type aliases, not interfaces: they cross the message bus.
export type ItemFields = Partial<Record<ItemField, string>>;

/** One picked item: its text and its fields. Its source is derived by the worker from `fields.link`. */
export type ItemDraft = { content: string; fields: ItemFields };

/** Items picked by one gesture (a click, or all on the page), with the toolbar's stance. */
export type ItemsDraft = { items: ItemDraft[]; stance: Stance | null };

/** Items the picker asks to drop again (a toggle off): pending item captures of the sender's visit. */
export type UnstageItemsDraft = { captureIds: string[] };

/**
 * Items one gesture stages at most: the pending cap (`PENDING_CAPTURE_LIMIT`,
 * the daily limit; test-pinned equal), so a batch past it is refused whole.
 * A literal: the content script does not load the day-limit store.
 */
export const MAX_ITEMS_PER_STAGE = 500;

/** An item's text, in UTF-8 bytes. An item is a card or a result, not a page. */
export const MAX_ITEM_CONTENT_BYTES = 16 * 1024;

/** `summary`, in UTF-8 bytes. */
export const MAX_ITEM_SUMMARY_BYTES = 4 * 1024;

/** `title`, `authors` and `date`, in code points: one line each. */
export const MAX_ITEM_LINE_CHARS = 1024;

/** `link` as the page gave it, in UTF-8 bytes; the normalized link the server keys on is held to 512. */
export const MAX_ITEM_LINK_BYTES = 2 * 1024;

/** The server's limit on an item's `source` (its key), in UTF-8 bytes. */
export const MAX_ITEM_SOURCE_BYTES = 512;

/** Whether a field's value is within its limit. */
export function fieldWithin(name: ItemField, v: string): boolean {
  switch (name) {
    case 'summary':
      return utf8Bytes(v) <= MAX_ITEM_SUMMARY_BYTES;
    case 'link':
      return utf8Bytes(v) <= MAX_ITEM_LINK_BYTES;
    default:
      return codePoints(v) <= MAX_ITEM_LINE_CHARS;
  }
}

/** `s` cut to at most `max` UTF-8 bytes, on a code point boundary. */
export function cutBytes(s: string, max: number): string {
  if (utf8Bytes(s) <= max) return s;
  let out = '';
  let n = 0;
  for (const ch of s) {
    const b = utf8Bytes(ch);
    if (n + b > max) break;
    out += ch;
    n += b;
  }
  return out;
}

/** `s` cut to at most `max` code points. */
export function cutChars(s: string, max: number): string {
  return codePoints(s) <= max ? s : Array.from(s).slice(0, max).join('');
}
