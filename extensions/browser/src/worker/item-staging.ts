/**
 * The item picker's drafts (FR-24), checked by the worker: they come from
 * a script that shares the page's process, so every item and field is
 * checked, bounded and copied, and unknown fields (a url, a source, a
 * list, hints) are dropped. The list is the sender's page, never a field;
 * an item's source is its link, normalized here.
 */
import { isStanceValue } from '../models/captures';
import {
  ITEM_FIELDS,
  MAX_ITEM_CONTENT_BYTES,
  MAX_ITEM_SOURCE_BYTES,
  MAX_ITEMS_PER_STAGE,
  fieldWithin,
  type ItemDraft,
  type ItemFields,
  type ItemsDraft,
  type UnstageItemsDraft,
} from '../models/item-draft';
import { utf8Bytes } from '../models/selection-draft';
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
 * refused by the stage itself (`StagingFull`).
 */
export function checkItemsDraft(d: unknown, max = MAX_ITEMS_PER_STAGE): ItemsDraft & { tooMany: boolean } {
  if (typeof d !== 'object' || d === null) invalid('not an object');
  const v = d as Record<string, unknown>;
  if (v.stance !== null && !isStanceValue(v.stance)) invalid('stance');
  if (!Array.isArray(v.items) || v.items.length === 0) invalid('items');
  // Past the cap: refused whole by the stage, before any item is read.
  if (v.items.length > max) return { items: [], stance: v.stance, tooMany: true };
  return { items: v.items.map(checkItem), stance: v.stance, tooMany: false };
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
