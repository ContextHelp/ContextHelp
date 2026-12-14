/**
 * List items (FR-24): what the item picker hands the worker for each picked
 * item, and the size limits on it. The worker checks every limit (the draft
 * comes from a script that shares the page's process); the picker keeps
 * within them where it can (it cuts long text) so one long item never costs
 * the user the batch.
 */
import type { Embedding } from '../assist/related';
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

/**
 * Items picked by one gesture (a click, or all on the page), with the
 * toolbar's stance. `confirmed`: the user said yes to staging this many
 * (more than `CONFIRM_ITEMS_ABOVE` needs it).
 */
export type ItemsDraft = { items: ItemDraft[]; stance: Stance | null; confirmed?: boolean };

/**
 * What staging answers: the capture ids in item order, null for an item
 * refused; how many were refused, by reason (`domain`: its link is to a
 * host the domain lists refuse); and the server's embedder kind as the
 * worker knows it (null: not known yet), which the picker shows when it
 * asks before a large batch.
 */
export type StagedItems = { captureIds: (string | null)[]; refused: { domain: number }; embedding: Embedding | null };

/** What the bar says when `n` picked items were refused for their link. */
export function itemsOffText(n: number): string {
  return n === 1
    ? '1 item links to a site capture is off for in Options, so it was not staged.'
    : `${n} items link to sites capture is off for in Options, so they were not staged.`;
}

/**
 * Spend bound (NFR-8, ADR-092 rule 27): each item is its own ingest run,
 * so staging or capturing more than this many items at once asks first,
 * showing the count and the server's embedder kind.
 */
export const CONFIRM_ITEMS_ABOVE = 50;

/**
 * More than `CONFIRM_ITEMS_ABOVE` items staged or sent at once without the
 * user's yes: nothing was staged or sent. Matched by name: it crosses RPC
 * as plain data; the message is fixed.
 */
export class NeedsConfirmation extends Error {
  override readonly name = 'NeedsConfirmation';
  constructor() {
    super(`More than ${CONFIRM_ITEMS_ABOVE} items at once need your yes first. Nothing was staged or sent.`);
  }
}

/** How the question names the server's embedder kind. */
export function embeddingLabel(e: Embedding | null): string {
  return e ?? 'not known';
}

/** The question asked before staging or capturing `count` items at once. */
export function confirmItemsText(action: 'stage' | 'capture', count: number, embedding: Embedding | null): string {
  const verb = action === 'stage' ? 'Select' : 'Capture';
  return `${verb} ${count} items? Each is its own ingest run on the server (embedder: ${embeddingLabel(embedding)}).`;
}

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
