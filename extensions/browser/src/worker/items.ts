/**
 * Item captures in the worker (FR-24). The item picker's drafts are
 * checked here: they come from a script that shares the page's process, so
 * every item and field is checked, bounded and copied, and unknown fields
 * (a url, a source, a list, hints) are dropped. The list is the sender's
 * page, never a field; an item's source is its link, normalized here.
 * Admission, stamping and the batch stage are the capture worker's
 * (`CaptureWorker.stageItems`).
 */
import { isStanceValue, type NewCapture } from '../models/captures';
import {
  CONFIRM_ITEMS_ABOVE,
  ITEM_FIELDS,
  NeedsConfirmation,
  cutChars,
  MAX_ITEM_CONTENT_BYTES,
  MAX_ITEM_SOURCE_BYTES,
  MAX_ITEMS_PER_STAGE,
  fieldWithin,
  type ItemDraft,
  type ItemFields,
  type ItemsDraft,
  type UnstageItemsDraft,
} from '../models/item-draft';
import { linkAllowed, type OutboundRules } from '../models/outbound';
import { utf8Bytes } from '../models/selection-draft';
import { detectedQuery } from '../url/list-query';
import { isCapturable, normalizeUrl } from '../url/normalize';
import { DraftTooLarge } from './page-staging';

function invalid(what: string): never {
  throw new TypeError(`capture: invalid item draft (${what})`);
}

const isText = (v: unknown): v is string => typeof v === 'string';

function checkFields(v: unknown): ItemFields {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) invalid('fields');
  const f = v as Record<string, unknown>;
  const out: ItemFields = {};
  for (const name of ITEM_FIELDS) {
    const x = f[name];
    if (x === undefined) continue;
    if (!isText(x)) invalid(`fields.${name}`);
    if (!fieldWithin(name, x)) throw new DraftTooLarge('item');
    const t = x.trim();
    if (t) out[name] = t;
  }
  return out;
}

function checkItem(v: unknown): ItemDraft {
  if (typeof v !== 'object' || v === null) invalid('item');
  const i = v as Record<string, unknown>;
  if (!isText(i.content) || !i.content.trim()) invalid('content');
  if (utf8Bytes(i.content) > MAX_ITEM_CONTENT_BYTES) throw new DraftTooLarge('item');
  return { content: i.content.trim(), fields: checkFields(i.fields) };
}

/**
 * Items picked by one gesture: 1 to `MAX_ITEMS_PER_STAGE` items, each with
 * non-empty text within its limit and only the known fields, each a string
 * within its limit; a stance or null. Anything else is a `TypeError`, a
 * value past a limit `DraftTooLarge`; a batch past the pending cap is
 * refused by the stage itself (`StagingFull`). `confirmed`, when present,
 * is a boolean.
 */
export function checkItemsDraft(d: unknown, max = MAX_ITEMS_PER_STAGE): Required<ItemsDraft> & { tooMany: boolean } {
  if (typeof d !== 'object' || d === null) invalid('not an object');
  const v = d as Record<string, unknown>;
  if (v.stance !== null && !isStanceValue(v.stance)) invalid('stance');
  if (v.confirmed !== undefined && typeof v.confirmed !== 'boolean') invalid('confirmed');
  if (!Array.isArray(v.items) || v.items.length === 0) invalid('items');
  const confirmed = v.confirmed === true;
  // Past the cap: refused whole by the stage, before any item is read.
  if (v.items.length > max) return { items: [], stance: v.stance, confirmed, tooMany: true };
  return { items: v.items.map(checkItem), stance: v.stance, confirmed, tooMany: false };
}

/**
 * The spend bound (NFR-8): more than `CONFIRM_ITEMS_ABOVE` items at once
 * without the user's yes are refused whole, before anything is staged or
 * sent.
 */
export function checkConfirmed(count: number, confirmed: boolean): void {
  if (count > CONFIRM_ITEMS_ABOVE && !confirmed) throw new NeedsConfirmation();
}

/** Most ids one unstage names: the pending cap. */
export function checkUnstageDraft(d: unknown): UnstageItemsDraft {
  if (typeof d !== 'object' || d === null) invalid('not an object');
  const ids = (d as Record<string, unknown>).captureIds;
  if (!Array.isArray(ids) || ids.length > MAX_ITEMS_PER_STAGE || !ids.every((id) => isText(id) && id.length > 0 && id.length <= 64))
    invalid('captureIds');
  return { captureIds: [...(ids as string[])] };
}

/**
 * An item's source: its link, normalized (no credentials, fragment or
 * tracking parameters), when it is http(s) and the result fits the
 * server's key limit; else none, and the server keys the item on the list
 * and its content. A normalized link has no fragment, so it is never of the
 * reserved list-key form (`#list…`).
 */
export function itemSource(link: string | undefined): string | undefined {
  if (!link || !isCapturable(link)) return undefined;
  try {
    const n = normalizeUrl(link);
    return utf8Bytes(n) <= MAX_ITEM_SOURCE_BYTES ? n : undefined;
  } catch {
    return undefined;
  }
}

/** An item with no title is listed by this much of its text. */
export const ITEM_TITLE_FALLBACK_CHARS = 120;

/** What every item of a gesture carries besides its own content: the capture worker's stamp. */
export type ItemCommon = Omit<NewCapture, 'kind' | 'url' | 'title' | 'sourceKey' | 'fingerprint' | 'fields' | 'listRef' | 'linkHost'>;

/**
 * One capture input and body per checked item, picked on the page at
 * `url`, not fingerprinted yet; null for an item whose link is to a host
 * the domain lists refuse (`linkAllowed`): it is never staged or sent. The
 * list is that page (normalized URL, the query detected from it,
 * `detectedQuery`); each item's source is its link, normalized
 * (`itemSource`), or, for an http(s) link too long to be one, only its
 * host (`linkHost`, re-checked at send, never sent); an item with no title
 * is listed by the start of its text. The list is stored as picked; its
 * search text is redacted on the way out (`outboundCapture`).
 */
export function itemInputs(
  items: ItemDraft[],
  url: string,
  common: ItemCommon,
  rules: OutboundRules,
): ({ input: NewCapture; body: string } | null)[] {
  const list = normalizeUrl(url);
  const query = detectedQuery(list);
  return items.map((item) => {
    if (item.fields.link && !linkAllowed(item.fields.link, rules)) return null;
    const source = itemSource(item.fields.link);
    const { link: _, ...rest } = item.fields;
    const fields = source ? { ...rest, link: source } : rest;
    // An http(s) link too long to send still names a host: kept so the send re-checks the domain lists.
    const linkHost = !source && item.fields.link && isCapturable(item.fields.link) ? new URL(item.fields.link).hostname : '';
    const input: NewCapture = {
      ...common,
      kind: 'item',
      url,
      title: fields.title ?? cutChars(item.content, ITEM_TITLE_FALLBACK_CHARS),
      sourceKey: source ?? '',
      fingerprint: '',
      fields,
      listRef: { url: list, ...(query ? { query } : {}), pages: [list] },
      ...(linkHost ? { linkHost } : {}),
    };
    return { input, body: item.content };
  });
}
