/**
 * What the worker asks of the content script. The worker reaches the
 * script in a given tab over this protocol (`{ target: { tabId } }`);
 * the script never calls the server and never holds the token.
 */
import type { MessageBus, MessageSender, Unsubscribe } from '@exo/types';
import { MAX_CAPTURE_ELEMENTS, MAX_SELECTOR_BYTES, utf8Bytes } from '../models/selection-draft';
import type { QuoteAnchor } from './selection';
import { extract } from './extract';
import { stopPicking } from './pick/session';
import type { PageLocation } from './extract';
import type { PaintRequest, PaintResult } from './repaint/request';

export { MAX_SELECTOR_BYTES };

export const CONTENT_NAMESPACE = 'ctxt.content';
export const CONTENT_EXTRACT = 'content.extract';
/** The worker asks the tab to open the in-page card for its current selection. */
export const CONTENT_OPEN_CARD = 'content.openCard';
/** The worker asks the tab to show or remove the ingest preview. */
export const CONTENT_PREVIEW = 'content.preview';
/** The worker tells the tab which pending captures left (×, Discard all): their marks go. */
export const CONTENT_UNMARK = 'content.unmark';

/** Longest pipeline name a preview request carries. */
export const MAX_PREVIEW_PIPELINE = 128;
/** Most include selectors a preview request carries. */
export const MAX_PREVIEW_INCLUDE = 32;
/** Longest include selector, in UTF-16 code units. */
export const MAX_PREVIEW_SELECTOR = 512;
/** Longest server label, in UTF-16 code units. */
export const MAX_PREVIEW_LABEL = 512;

/**
 * What the worker asks the preview to show. Labels and selectors only: a
 * page preview is drawn from the page itself, a server-fetched one is a
 * label (the dry run's, when one was sent) and no outline, `none`
 * takes it off. `includable`: a pending page capture holds the page, so
 * dropped blocks offer include anyway; `include` is its `include[]`.
 */
// Type alias, not an interface: it crosses the message bus.
export type PreviewRequest =
  | { show: 'page'; pipeline?: string; include?: string[]; includable?: boolean }
  | { show: 'server'; label: string }
  | { show: 'none' };

/** Whether a preview is on the page now; no page content comes back. */
export type PreviewAnswer = { shown: boolean };

/**
 * The sidebar's Scope block, through the worker: how many items the
 * page's item picker has selected and how many candidates the page shows
 * (`scope`), or select every candidate on the page (`all`; `confirmed`:
 * the user already said yes to more than 50 in the sidebar). Counts only
 * come back; the picker stages through the page capture service as for a
 * click.
 */
export const CONTENT_ITEMS = 'content.items';

/** What the worker asks of the item picker. */
// Type aliases, not interfaces: they cross the message bus.
export type ItemsRequest = { op: 'scope' | 'all'; confirmed?: boolean };

/** The item picker's counts: selected items and candidates on the page; both 0 with no list picked. */
export type ItemsScope = { selected: number; onPage: number };

/** The worker hands the tab its page's highlights to repaint. */
export const CONTENT_PAINT = 'content.paint';
/** The side panel's Selection tab, through the worker: a bounded preview of the selection. */
export const CONTENT_SELECTION = 'content.selection';
/** Longest preview a selection read answers, in characters; `length` counts the whole selection. */
export const MAX_SELECTION_PREVIEW = 1_000;
/** The selection's start (at most `MAX_SELECTION_PREVIEW` characters) and its full length; '' and 0 for none. */
export type SelectionPeek = { text: string; length: number };
/** The worker clears every repainted highlight from the tab. */
export const CONTENT_UNPAINT = 'content.unpaint';

export type ExtractKind = 'page' | 'selection' | 'element';

// Type alias for the bus's serializable bound (see QuoteAnchor).
export type ExtractResult = {
  kind: ExtractKind;
  /** normalizeUrl(location.href). */
  url: string;
  title: string;
  /** Page or element markdown, capped. */
  content?: string;
  truncated?: boolean;
  selection?: string;
  heading?: string;
  anchor?: QuoteAnchor;
  /** Element only: resolves to exactly the picked element. */
  selector?: string;
  /** Element picked for the side panel only: how the panel names it (tag and first class). Shown, never sent. */
  label?: string;
  /** Element picked for the side panel only: the place in its staged list of the element clicked, when it was staged. */
  stagedIndex?: number;
};

/**
 * What the worker asks to extract. `selector` (element only) names the
 * element capture mode already picked: it is read without the picker.
 * `dropped` (with `selector`) asks for a block the readable page drops,
 * as include anyway adds it.
 */
// Type alias for the bus's serializable bound.
export type ExtractRequest = { kind: ExtractKind; selector?: string; dropped?: boolean; staged?: string[] };

/**
 * The side panel's Done picking, through the worker: the picking round in
 * progress ends as Done on the bar does. No page data either way.
 */
export const CONTENT_PICK_STOP = 'content.pick.stop';

export interface ContentProtocol {
  [CONTENT_EXTRACT]: (request: ExtractRequest) => ExtractResult;
  /**
   * No page data either way: the worker sends a gesture id for the card to
   * claim, the script answers whether a card opened; it reads its own selection.
   */
  [CONTENT_OPEN_CARD]: (request: { gesture: string }) => { opened: boolean };
  [CONTENT_PREVIEW]: (request: PreviewRequest) => PreviewAnswer;
  /** No page data back: how many of the named captures had a mark here. */
  [CONTENT_UNMARK]: (request: { captureIds: string[] }) => { removed: number };
  /**
   * The page's highlights, bounded (see repaint/request.ts); the script
   * resolves their anchors on its own page and answers ids only.
   */
  [CONTENT_PAINT]: (request: PaintRequest) => PaintResult;
  [CONTENT_UNPAINT]: (request: Record<string, never>) => { ok: true };
  [CONTENT_ITEMS]: (request: ItemsRequest) => ItemsScope;
  /** Page text back, bounded: the start of the selection and how long it is. Nothing is sent to a server. */
  [CONTENT_SELECTION]: (request: Record<string, never>) => SelectionPeek;
  [CONTENT_PICK_STOP]: (request: Record<string, never>) => { ok: true };
}

export class UntrustedSender extends Error {
  constructor() {
    super('content requests are served to the extension worker only');
    this.name = 'UntrustedSender';
  }
}

/**
 * Only the worker may ask: the sender is this extension (`trusted`) and
 * not another tab's content script (those carry a `tabId`).
 */
export const fromWorker = (sender: MessageSender): boolean => sender.trusted && sender.tabId === undefined;

/** The selector of an extract request, checked: absent, or text within `MAX_SELECTOR_BYTES`. */
function selectorOf(data: unknown): string | undefined {
  const v = (data as { selector?: unknown } | undefined)?.selector;
  if (v === undefined) return undefined;
  if (typeof v !== 'string' || utf8Bytes(v) > MAX_SELECTOR_BYTES) throw new TypeError('content: invalid selector');
  return v;
}

/** Answer extract requests on `bus`. */
/**
 * The staged list of a pick for the side panel, checked: absent, or at
 * most `MAX_CAPTURE_ELEMENTS` selectors, each text within
 * `MAX_SELECTOR_BYTES`. Only on a pick: never with a selector.
 */
function stagedOf(data: unknown, selector: string | undefined): string[] | undefined {
  const v = (data as { staged?: unknown } | undefined)?.staged;
  if (v === undefined) return undefined;
  if (
    selector !== undefined ||
    !Array.isArray(v) ||
    v.length > MAX_CAPTURE_ELEMENTS ||
    !v.every((s) => typeof s === 'string' && utf8Bytes(s) <= MAX_SELECTOR_BYTES)
  )
    throw new TypeError('content: invalid staged list');
  return v as string[];
}

/**
 * Answer the worker's extract requests on `bus`. `css` styles the picker
 * bar a pick for the side panel draws (`staged`).
 */
export function serveContent(bus: MessageBus<ContentProtocol>, loc?: PageLocation, css = ''): Unsubscribe {
  return bus.onMessage(CONTENT_EXTRACT, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const selector = selectorOf(data);
    const staged = stagedOf(data, selector);
    const dropped = (data as { dropped?: unknown } | undefined)?.dropped === true;
    if (staged !== undefined) return extract(data.kind, loc, { staged, css });
    return extract(data.kind, loc, selector !== undefined ? { selector, ...(dropped ? { dropped } : {}) } : {});
  });
}

/** Answer the worker's stop of the side panel's picking on `bus`. */
export function servePickStop(bus: MessageBus<ContentProtocol>): Unsubscribe {
  return bus.onMessage(CONTENT_PICK_STOP, async ({ sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    stopPicking();
    return { ok: true as const };
  });
}

/** The page's marks of pending captures, as unmark reaches them. */
export interface MarkTarget {
  /** Clear the capture's mark; false when it had none here. */
  remove(captureId: string): boolean;
}

/** Most ids one unmark request clears: the pending cap. */
const MAX_UNMARK = 500;

/**
 * Answer the worker's unmark request on `bus`: the marks of exactly the
 * named captures go. A request that is not a list of ids clears nothing.
 */
export function serveUnmark(bus: MessageBus<ContentProtocol>, marks: MarkTarget): Unsubscribe {
  return bus.onMessage(CONTENT_UNMARK, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const ids = (data as { captureIds?: unknown } | undefined)?.captureIds;
    if (!Array.isArray(ids) || ids.length > MAX_UNMARK || !ids.every((id) => typeof id === 'string')) return { removed: 0 };
    let removed = 0;
    for (const id of ids as string[]) if (marks.remove(id)) removed++;
    return { removed };
  });
}

/** Longest gesture id passed on; the worker issues UUIDs. */
const MAX_GESTURE = 64;

/** The in-page card, as the worker's open request reaches it. */
export interface CardOpener {
  /** Open the card for the current selection and the worker's gesture; false when there is none. */
  open(request: { gesture: string }): Promise<boolean>;
}

/**
 * Answer the worker's open-card request on `bus` (a command or menu click
 * on this tab). Only the gesture id is passed on; a request without a
 * well-formed one opens nothing. A card that fails to open answers false.
 */
export function serveCardOpener(bus: MessageBus<ContentProtocol>, card: CardOpener): Unsubscribe {
  return bus.onMessage(CONTENT_OPEN_CARD, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const gesture = (data as { gesture?: unknown } | undefined)?.gesture;
    if (typeof gesture !== 'string' || gesture.length === 0 || gesture.length > MAX_GESTURE) return { opened: false };
    const opened = await card.open({ gesture }).catch(() => false);
    return { opened };
  });
}

/** The item picker, as the worker's items request reaches it. */
export interface ItemsTarget {
  scope(): ItemsScope;
  /**
   * Select every candidate on the page (the sidebar's "all on this page");
   * the counts after. More than 50 not confirmed asks on the page first.
   */
  selectAll(opts?: { confirmed?: boolean }): Promise<ItemsScope>;
}

/**
 * Answer the worker's items request on `bus`. Only `scope` and `all` are
 * understood; anything else answers the counts and does nothing.
 */
export function serveItems(bus: MessageBus<ContentProtocol>, items: ItemsTarget): Unsubscribe {
  return bus.onMessage(CONTENT_ITEMS, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const { op, confirmed } = (data ?? {}) as { op?: unknown; confirmed?: unknown };
    return op === 'all' ? items.selectAll({ confirmed: confirmed === true }) : items.scope();
  });
}

/**
 * Answer the worker's selection read on `bus` with what `read` gives (the
 * selected text, '' for none): its first `MAX_SELECTION_PREVIEW`
 * characters, never splitting a surrogate pair, and its length in
 * characters. Only the worker is answered.
 */
export function serveSelection(bus: MessageBus<ContentProtocol>, read: () => string): Unsubscribe {
  return bus.onMessage(CONTENT_SELECTION, async ({ sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const chars = Array.from(read());
    return { text: chars.slice(0, MAX_SELECTION_PREVIEW).join(''), length: chars.length };
  });
}
