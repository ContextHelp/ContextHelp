/**
 * What a content script hands the worker to stage from its page, and the
 * checks on it: the in-page card's selection and the capture-mode
 * toolbar's element, whole page and note. Each draft comes from a script
 * that shares the page's process, so every field is checked, bounded and
 * copied, and unknown fields (hints, content, title, url, tab) are dropped.
 * The page itself is never a field: an element or the page is read by the
 * worker through the content extract path, a note's title from the tab.
 */
import { MAX_PREVIEW_SELECTOR } from '../content/protocol';
import { ANCHOR_CONTEXT, type QuoteAnchor } from '../content/selection';
import { isStanceValue, type Stance } from '../models/captures';
import type { StanceStyle } from '../ui/stance';
import { MAX_MARKDOWN_BYTES } from '../models/markdown';
import {
  MAX_ANCHOR_EXACT_BYTES,
  MAX_NOTE_BYTES,
  MAX_SELECTION_BYTES,
  MAX_SELECTOR_BYTES,
  MAX_TITLE_CHARS,
  codePoints,
  isPositionSelector,
  utf8Bytes,
} from '../models/selection-draft';

export { MAX_SELECTOR_BYTES };

/** A note typed on the toolbar, in UTF-8 bytes: the inbox note limit (`InboxWorker`). */
export const MAX_NOTE_TEXT_BYTES = MAX_MARKDOWN_BYTES;

/**
 * Who asked to stage from a page, as the browser stamped the message:
 * the sender's tab and its document URL. Never taken from the message.
 */
export interface PageSender {
  tabId: number;
  url: string;
}

/**
 * What the in-page card opens with: the highlight stance from options,
 * whether the caller is the server owner (which note notice it shows;
 * false when unknown), and the stance style from options (the card and the
 * capture-mode bar it opens draw their pickers in it). Nothing else.
 */
// Type aliases, not interfaces: they cross the message bus.
export type SelectionDefaults = {
  stance: Stance | null;
  owner: boolean;
  stanceStyle: StanceStyle;
  /** The profile captures go into, from the settings; empty for the server's default. */
  profile: string;
  /** When the page was first captured (an ISO date), only when the lookups answer one. */
  capturedAt?: string;
};

/**
 * A selection the in-page card stages. The page URL and the tab are not in
 * it: they come from the sender. `stance` is null when none is picked. No
 * hints: the card has none to give, and a page must not add fields the
 * user never typed. Each field is bounded (`models/selection-draft`).
 */
export type SelectionDraft = {
  selection: string;
  title: string;
  anchor?: QuoteAnchor;
  stance: Stance | null;
  note?: string;
};

/** Pick element: the element by selector; the worker reads it from the page. */
export type ElementDraft = { selector: string; stance: Stance | null; note?: string };

/** Whole page: the worker reads the page. */
export type PageDraft = { stance: Stance | null; note?: string };

/** Note: the typed text; the title is the tab's. */
export type NoteDraft = { text: string; stance: Stance | null };

/**
 * Include anyway: the dropped block by selector; the worker reads
 * its markdown from the page and adds it to the pending page capture.
 */
export type IncludeDraft = { selector: string };

/** A draft field the worker bounds. */
export type DraftField = 'selection' | 'title' | 'note' | 'anchor' | 'selector' | 'text' | 'include' | 'item';

const TOO_LARGE_TEXT: Record<DraftField, string> = {
  selection: 'This selection is too large to capture.',
  title: 'The page title is too long to capture.',
  note: 'The note is too long to capture.',
  anchor: 'This selection is too large to capture.',
  selector: 'This element cannot be captured from here.',
  text: 'The note is too long to capture.',
  include: 'This block does not fit in the capture.',
  item: 'An item is too large to capture.',
};

/**
 * A draft past a size limit (`models/selection-draft`). Nothing was stored.
 * Matched by name: it crosses RPC as plain data; the message is fixed per
 * field and never carries the draft.
 */
export class DraftTooLarge extends Error {
  override readonly name = 'DraftTooLarge';
  constructor(readonly field: DraftField) {
    super(TOO_LARGE_TEXT[field]);
  }
}

const isText = (v: unknown): v is string => typeof v === 'string';

function invalid(what: string): never {
  throw new TypeError(`capture: invalid draft (${what})`);
}

function fieldsOf(d: unknown): Record<string, unknown> {
  if (typeof d !== 'object' || d === null) invalid('not an object');
  return d as Record<string, unknown>;
}

/** The stance and the optional note every draft but a note's carries, checked and bounded. */
function stanceAndNote(v: Record<string, unknown>): { stance: Stance | null; note?: string } {
  if (v.stance !== null && !isStanceValue(v.stance)) invalid('stance');
  if (v.note !== undefined && !isText(v.note)) invalid('note');
  if (v.note !== undefined && utf8Bytes(v.note) > MAX_NOTE_BYTES) throw new DraftTooLarge('note');
  return { stance: v.stance, ...(v.note !== undefined ? { note: v.note } : {}) };
}

/** The in-page card's selection draft; a field past its limit is `DraftTooLarge`. */
export function checkSelectionDraft(d: unknown): SelectionDraft {
  const v = fieldsOf(d);
  if (!isText(v.selection) || !v.selection.trim()) invalid('selection');
  if (!isText(v.title)) invalid('title');
  const common = stanceAndNote(v);
  let anchor: QuoteAnchor | undefined;
  if (v.anchor !== undefined) {
    const a = v.anchor as Record<string, unknown> | null;
    if (typeof a !== 'object' || a === null || !isText(a.exact) || !isText(a.prefix) || !isText(a.suffix)) invalid('anchor');
    if (codePoints(a.prefix) > ANCHOR_CONTEXT || codePoints(a.suffix) > ANCHOR_CONTEXT) invalid('anchor context');
    if (utf8Bytes(a.exact) > MAX_ANCHOR_EXACT_BYTES) throw new DraftTooLarge('anchor');
    anchor = { exact: a.exact, prefix: a.prefix, suffix: a.suffix };
  }
  if (utf8Bytes(v.selection) > MAX_SELECTION_BYTES) throw new DraftTooLarge('selection');
  if (codePoints(v.title) > MAX_TITLE_CHARS) throw new DraftTooLarge('title');
  return { selection: v.selection, title: v.title, ...common, ...(anchor ? { anchor } : {}) };
}

/**
 * Pick element's draft: a selector of the picker's tags-and-positions
 * shape, within `MAX_SELECTOR_BYTES` (else `DraftTooLarge`).
 */
export function checkElementDraft(d: unknown): ElementDraft {
  const v = fieldsOf(d);
  if (!isText(v.selector) || !v.selector.trim()) invalid('selector');
  const common = stanceAndNote(v);
  if (utf8Bytes(v.selector) > MAX_SELECTOR_BYTES) throw new DraftTooLarge('selector');
  if (!isPositionSelector(v.selector)) invalid('selector');
  return { selector: v.selector, ...common };
}

/** Whole page's draft: the stance and the note, nothing of the page. */
export function checkPageDraft(d: unknown): PageDraft {
  return stanceAndNote(fieldsOf(d));
}

/** Note's draft: non-empty text within the inbox note limit, trimmed. */
export function checkNoteDraft(d: unknown): NoteDraft {
  const v = fieldsOf(d);
  if (!isText(v.text) || !v.text.trim()) invalid('text');
  if (v.stance !== null && !isStanceValue(v.stance)) invalid('stance');
  const text = v.text.trim();
  if (utf8Bytes(text) > MAX_NOTE_TEXT_BYTES) throw new DraftTooLarge('text');
  return { text, stance: v.stance };
}

/**
 * Include anyway's draft: a selector the preview can carry back
 * (`MAX_PREVIEW_SELECTOR`), else `DraftTooLarge`.
 */
export function checkIncludeDraft(d: unknown): IncludeDraft {
  const v = fieldsOf(d);
  if (!isText(v.selector) || !v.selector.trim()) invalid('selector');
  if (v.selector.length > MAX_PREVIEW_SELECTOR) throw new DraftTooLarge('include');
  return { selector: v.selector };
}
