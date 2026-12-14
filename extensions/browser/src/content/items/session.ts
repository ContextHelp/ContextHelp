/**
 * Pick items (FR-24) in the content script: while armed, the user's click
 * inside a list or grid finds its repeating items (./pattern.ts), maps the
 * fields of the clicked one (./fields.ts) and stages it; every sibling is
 * a candidate, and a click on one toggles it (staged, or dropped again).
 * "All on this page" stages every candidate left. More than 50 items at
 * once (all on a page of more than 50, or a field toggle restaging more
 * than 50) asks first, with the count and the server's embedder kind from
 * the last staging answer, and stages nothing until the user says yes
 * (NFR-8). Each staged item is a
 * pending capture of kind `item`, through the page capture service, never
 * sent from here. Only the user's own clicks act (a page script can
 * dispatch events, never trusted ones); the worker's request (the
 * sidebar's "all on this page", an extension page click) is the other way
 * in. Draws nothing itself: capture mode renders the outlines and the bar.
 */
import type { Embedding } from '../../assist/related';
import { CONFIRM_ITEMS_ABOVE, ITEM_FIELDS, itemsOffText, type ItemField } from '../../models/item-draft';
import type { PageCaptureService } from '../../services/page-capture';
import type { Stance } from '../../ui/stance';
import { refusalText } from '../refusal';
import type { ItemsScope } from '../protocol';
import { fieldMapFrom, itemDraft, mappedFields, type FieldMap } from './fields';
import { detectPattern, type ItemPattern } from './pattern';

/** Shown when a click finds no repeating items around it. */
export const NO_LIST_TEXT = 'No list here. Click an item in a list or grid.';

/** A click found no list: shown as `NO_LIST_TEXT`. */
class NoList extends Error {
  override readonly name = 'NoList';
}

export interface ItemPickerDeps {
  service: Pick<PageCaptureService, 'stageItems' | 'unstageItems'>;
  doc: Document;
  /** The toolbar's stance, read at each stage. */
  stance: () => Stance | null;
  /** Capture mode's own UI: never an item, never swallowed. */
  exclude: () => readonly Element[];
  /** Something to draw changed: the selection, the fields, an error, the page scrolled. */
  onChange: () => void;
  /** Whether an event came from the user; the browser's `isTrusted` by default. */
  isTrusted?: (e: Event) => boolean;
}

/** One candidate as drawn: its element and whether it is selected. */
export interface Candidate {
  element: Element;
  selected: boolean;
}

/** The question before a large batch: how many items at once, and the server's embedder kind. */
export interface ItemsConfirmation {
  count: number;
  embedding: Embedding | null;
}

export interface ItemPicker {
  /** Clicks on the page pick items. */
  readonly armed: boolean;
  /** The last refusal, until the next pick. */
  readonly error: string | null;
  /** The list found by the first pick; null before it. */
  readonly pattern: ItemPattern | null;
  /** The candidates, in page order; empty before the first pick. */
  candidates(): Candidate[];
  /** The fields the first pick has, in the bar's order, and those kept. */
  fields(): { mapped: ItemField[]; enabled: ReadonlySet<ItemField> };
  scope(): ItemsScope;
  arm(): void;
  disarm(): void;
  /** A click on `target`: the first finds the list, later ones toggle a candidate. */
  pick(target: Element): Promise<void>;
  /** Keep or drop a field; the selected items are staged again with the fields kept. */
  toggleField(field: ItemField): Promise<void>;
  /**
   * Stage every candidate not selected yet, in one batch (refused whole past
   * the pending cap). A page of more than 50 asks first unless `confirmed`
   * (the user already said yes in the sidebar).
   */
  selectAll(opts?: { confirmed?: boolean }): Promise<ItemsScope>;
  /** The question waiting for the user's answer; null when none. */
  confirmation(): ItemsConfirmation | null;
  /** Yes: run what asked, marked confirmed. */
  confirm(): Promise<void>;
  /** No: nothing is staged or dropped. */
  cancel(): void;
  /** A pending capture left elsewhere (×, Discard all): its item is no longer selected. */
  forget(captureId: string): boolean;
  stop(): void;
}

/** Pointer events swallowed while armed, so a pick never follows a link or presses a button. */
const SWALLOWED = ['pointerdown', 'pointerup', 'mousedown', 'mouseup'] as const;

export function createItemPicker({
  service,
  doc,
  stance,
  exclude,
  onChange,
  isTrusted = (e) => e.isTrusted,
}: ItemPickerDeps): ItemPicker {
  let armed = false;
  let error: string | null = null;
  let pattern: ItemPattern | null = null;
  let map: FieldMap = {};
  let enabled = new Set<ItemField>();
  /** Selected candidates and their pending capture ids. */
  const selected = new Map<Element, string>();
  /** The server's embedder kind from the last staging answer; null until one says. */
  let embedding: Embedding | null = null;
  /** Items the last staging refused for their link, said once the pick is done. */
  let off = 0;
  /** The question waiting for the user, and what a yes runs. */
  let asking: { count: number; run: () => Promise<void> } | null = null;
  /** One stage or drop at a time, in click order. */
  let chain: Promise<unknown> = Promise.resolve();
  const view: EventTarget = doc.defaultView ?? doc;

  const queue = <T>(fn: () => Promise<T>): Promise<T> => {
    const run = chain.then(fn);
    chain = run.catch(() => undefined);
    return run;
  };

  /** Run `fn`; a refusal is shown, never thrown. */
  async function guarded(fn: () => Promise<void>): Promise<void> {
    off = 0;
    try {
      await fn();
      error = off ? itemsOffText(off) : null;
    } catch (e) {
      error = e instanceof NoList ? NO_LIST_TEXT : refusalText(e);
    } finally {
      onChange();
    }
  }

  const outside = (t: EventTarget | null): t is Element =>
    t instanceof Element && t !== doc.documentElement && !exclude().some((x) => x.contains(t));

  async function stage(els: Element[], confirmed = false): Promise<void> {
    if (els.length === 0) return;
    const items = els.map((el) => itemDraft(el, map, enabled));
    const answer = await service.stageItems({ items, stance: stance(), ...(confirmed ? { confirmed } : {}) });
    const { captureIds } = answer;
    embedding = answer.embedding ?? null;
    off += answer.refused?.domain ?? 0;
    els.forEach((el, i) => {
      const id = captureIds[i];
      if (typeof id === 'string') selected.set(el, id);
    });
  }

  async function drop(els: Element[]): Promise<void> {
    const ids = els.map((el) => selected.get(el)).filter((id): id is string => !!id);
    if (ids.length) await service.unstageItems({ captureIds: ids });
    // Gone here either way: an item already sent is no longer pending to drop.
    for (const el of els) selected.delete(el);
  }

  /** Ask before `run` when `count` is more than 50 and not confirmed; else run it now. */
  async function askOr(count: number, confirmed: boolean, run: () => Promise<void>): Promise<void> {
    if (count > CONFIRM_ITEMS_ABOVE && !confirmed) {
      asking = { count, run };
      return;
    }
    await run();
  }

  function pick(target: Element): Promise<void> {
    return queue(() =>
      guarded(async () => {
        asking = null;
        const hit = pattern?.items.find((el) => el.contains(target));
        if (hit) {
          if (selected.has(hit)) await drop([hit]);
          else await stage([hit]);
          return;
        }
        // Outside the list: a new list only while nothing of this one is selected.
        if (selected.size > 0) return;
        const found = detectPattern(target, { exclude: exclude() });
        if (!found) throw new NoList();
        const first = found.items.find((el) => el.contains(target))!;
        pattern = found;
        map = fieldMapFrom(first);
        enabled = new Set(mappedFields(map));
        await stage([first]);
      }),
    );
  }

  const swallow = (e: Event) => {
    if (!isTrusted(e) || !outside(e.target)) return;
    e.preventDefault();
    e.stopPropagation();
    e.stopImmediatePropagation();
  };
  const onClick = (e: Event) => {
    if (!isTrusted(e) || !outside(e.target)) return;
    swallow(e);
    void pick(e.target as Element);
  };
  const onKey = (e: Event) => {
    if (!isTrusted(e) || (e as KeyboardEvent).key !== 'Escape') return;
    // Esc disarms the picker; capture mode stays, as with Pick element.
    e.preventDefault();
    e.stopPropagation();
    picker.disarm();
  };
  let frame = false;
  const onMove = () => {
    if (frame || !pattern) return;
    frame = true;
    setTimeout(() => {
      frame = false;
      onChange();
    }, 16);
  };

  const listeners: Array<[string, EventListener]> = [
    ...SWALLOWED.map((t): [string, EventListener] => [t, swallow]),
    ['click', onClick],
    ['keydown', onKey],
  ];
  view.addEventListener('scroll', onMove, { capture: true, passive: true });
  view.addEventListener('resize', onMove, { passive: true });

  const picker: ItemPicker = {
    get armed() {
      return armed;
    },
    get error() {
      return error;
    },
    get pattern() {
      return pattern;
    },
    candidates: () => (pattern ? pattern.items.map((element) => ({ element, selected: selected.has(element) })) : []),
    fields: () => ({ mapped: mappedFields(map), enabled }),
    scope: () => ({ selected: selected.size, onPage: pattern?.items.length ?? 0 }),

    arm() {
      if (armed) return;
      armed = true;
      // Capture phase on the window, as the element picker: before the page's own listeners.
      for (const [type, fn] of listeners) view.addEventListener(type, fn, true);
      onChange();
    },

    disarm() {
      if (!armed) return;
      armed = false;
      for (const [type, fn] of listeners) view.removeEventListener(type, fn, true);
      onChange();
    },

    pick,

    toggleField(field) {
      return queue(() =>
        guarded(async () => {
          if (!ITEM_FIELDS.includes(field) || map[field] === undefined) return;
          const next = new Set(enabled);
          if (next.has(field)) next.delete(field);
          else next.add(field);
          const els = [...selected.keys()];
          await askOr(els.length, false, async () => {
            enabled = next;
            await drop(els);
            await stage(els, els.length > CONFIRM_ITEMS_ABOVE);
          });
        }),
      );
    },

    selectAll(opts = {}) {
      return queue(async () => {
        await guarded(async () => {
          if (!pattern) return;
          const all = pattern.items;
          const rest = all.filter((el) => !selected.has(el));
          await askOr(all.length, opts.confirmed === true, () => stage(rest, all.length > CONFIRM_ITEMS_ABOVE));
        });
        return picker.scope();
      });
    },

    confirmation: () => (asking ? { count: asking.count, embedding } : null),

    confirm() {
      return queue(() =>
        guarded(async () => {
          const run = asking?.run;
          asking = null;
          if (run) await run();
        }),
      );
    },

    cancel() {
      if (!asking) return;
      asking = null;
      onChange();
    },

    forget(captureId) {
      for (const [el, id] of selected) {
        if (id !== captureId) continue;
        selected.delete(el);
        onChange();
        return true;
      }
      return false;
    },

    stop() {
      picker.disarm();
      view.removeEventListener('scroll', onMove, { capture: true });
      view.removeEventListener('resize', onMove);
    },
  };
  return picker;
}
