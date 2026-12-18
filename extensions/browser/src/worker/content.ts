import type { MessageBus } from '@exo/types';
import {
  CONTENT_EXTRACT,
  CONTENT_PICK_STOP,
  CONTENT_ITEMS,
  CONTENT_OPEN_CARD,
  CONTENT_PAINT,
  CONTENT_PREVIEW,
  CONTENT_SELECTION,
  CONTENT_UNMARK,
  CONTENT_UNPAINT,
  type ContentProtocol,
  type ExtractKind,
  type ItemsRequest,
  type ItemsScope,
  MAX_SELECTION_PREVIEW,
  type PreviewRequest,
  type SelectionPeek,
} from '../content/protocol';
import type { PaintRequest, PaintResult } from '../content/repaint/request';
import type { ContentClient, ExtractOptions } from './capture';
import type { CardGestures } from './card-gestures';

/** How long the element picker may wait for the user's click (Esc cancels sooner). */
export const PICK_TIMEOUT_MS = 5 * 60_000;

/** How long a gesture waits for the tab to answer whether the card opened. */
export const OPEN_CARD_TIMEOUT_MS = 2_000;

/** How long a preview request waits for the tab's answer. */
export const PREVIEW_TIMEOUT_MS = 2_000;
/** How long a scope read waits for the tab; the sidebar shows the count it has without it. */
export const ITEMS_SCOPE_TIMEOUT_MS = 1_000;
/** How long "all on this page" waits for the tab to stage every candidate. */
export const ITEMS_ALL_TIMEOUT_MS = 30_000;
/** Largest count a tab's answer may give: past it the answer is not believed. */
export const MAX_ITEMS_COUNT = 100_000;

/** How long a selection read waits for the tab; the sidebar shows no preview without it. */
export const SELECTION_TIMEOUT_MS = 1_000;

/** How long an unmark waits for the tab; the captures are gone either way. */
export const UNMARK_TIMEOUT_MS = 2_000;

/** The worker's end of the content script protocol, per tab. */
export interface ContentTabs extends ContentClient {
  /**
   * Ask the tab's top frame to open the in-page card for its own selection.
   * Sends no page data, only a fresh gesture id the card must claim (through
   * its defaults) before it opens. True when a card claimed it while this
   * waited, even if its answer comes later; false when none did: no
   * selection, no content script in the tab, or no claim in time. After
   * false the gesture is settled, so no card opens for it any more.
   */
  openCard(tabId: number): Promise<boolean>;
  /**
   * Ask the tab's top frame to show or remove the ingest preview. Sends
   * labels and selectors only; the answer is reduced to whether a preview
   * is shown, so nothing else the script returns gets past here. False
   * when not shown, removed, or no content script answered.
   */
  preview(tabId: number, request: PreviewRequest): Promise<boolean>;
  /**
   * Tell the tab's top frame that these pending captures left (×, Discard
   * all): their marks go. Sends ids only. Answers how many had a mark; 0
   * when the tab has no content script any more (closed, navigated).
   */
  unmark(tabId: number, captureIds: string[]): Promise<number>;
  /** Hand the tab's top frame its page's highlights to repaint; ids come back, no page text. */
  paint(tabId: number, request: PaintRequest): Promise<PaintResult>;
  /** Clear every repainted highlight in the tab's top frame. */
  unpaint(tabId: number): Promise<void>;
  /**
   * Ask the tab's item picker for its counts (`scope`) or to select every
   * candidate (`all`; `confirmed`: the user said yes to more than 50 in the
   * sidebar). Counts only come back, checked: whole numbers within
   * `MAX_ITEMS_COUNT`, else null; null too when no content script answered.
   */
  items(tabId: number, op: ItemsRequest['op'], opts?: { confirmed?: boolean }): Promise<ItemsScope | null>;
  /**
   * Ask the tab's top frame what text is selected right now: its start (at
   * most `MAX_SELECTION_PREVIEW` characters) and its length, checked; ''
   * and 0 for none. Null when no content script answered or the answer is
   * not believed. The text stays in the extension.
   */
  selection(tabId: number): Promise<SelectionPeek | null>;
}

const isCount = (v: unknown): v is number => typeof v === 'number' && Number.isInteger(v) && v >= 0 && v <= MAX_ITEMS_COUNT;

export interface ContentClientOptions {
  /** `OPEN_CARD_TIMEOUT_MS` unless set (tests). */
  openCardTimeoutMs?: number;
}

/**
 * The worker's end of the content script protocol. An extract request is
 * never replayed: a replay would start the picker twice. The answer comes
 * from a script that shares the page's process, so its kind is checked.
 */
export function contentClient(
  bus: MessageBus<ContentProtocol>,
  gestures: Pick<CardGestures, 'issue' | 'settle'>,
  { openCardTimeoutMs = OPEN_CARD_TIMEOUT_MS }: ContentClientOptions = {},
): ContentTabs {
  return {
    async openCard(tabId: number) {
      const gesture = gestures.issue(tabId);
      try {
        await bus.send(
          CONTENT_OPEN_CARD,
          { gesture },
          { target: { tabId, frameId: 0 }, maxReplays: 0, timeoutMs: openCardTimeoutMs },
        );
      } catch {
        // No answer in time, or no content script: the claim decides.
      }
      // The worker's record decides, not the tab's answer: a card opens only
      // after its claim, and a claim after this is refused.
      return gestures.settle(gesture);
    },
    async preview(tabId: number, request: PreviewRequest) {
      try {
        const r: unknown = await bus.send(CONTENT_PREVIEW, request, {
          target: { tabId, frameId: 0 },
          maxReplays: 0,
          timeoutMs: PREVIEW_TIMEOUT_MS,
        });
        return (r as { shown?: unknown } | null | undefined)?.shown === true;
      } catch {
        return false;
      }
    },
    paint(tabId: number, request: PaintRequest) {
      return bus.send(CONTENT_PAINT, request, { target: { tabId, frameId: 0 }, maxReplays: 0 });
    },
    async unpaint(tabId: number) {
      await bus.send(CONTENT_UNPAINT, {}, { target: { tabId, frameId: 0 }, maxReplays: 0 });
    },
    async extract(tabId: number, kind: ExtractKind, { selector, frameId, dropped, staged }: ExtractOptions = {}) {
      // A named element is read at once; only the picker waits for a click.
      const picks = kind === 'element' && selector === undefined;
      const r = await bus.send(
        CONTENT_EXTRACT,
        {
          kind,
          ...(selector !== undefined ? { selector } : {}),
          ...(dropped ? { dropped } : {}),
          ...(staged !== undefined ? { staged: [...staged] } : {}),
        },
        {
          target: { tabId, ...(frameId !== undefined ? { frameId } : {}) },
          maxReplays: 0,
          ...(picks ? { timeoutMs: PICK_TIMEOUT_MS } : {}),
        },
      );
      if (r.kind !== kind) throw new Error(`content: asked for ${kind}, got ${String(r.kind)}`);
      return r;
    },
    async stopPick(tabId: number) {
      try {
        await bus.send(CONTENT_PICK_STOP, {}, { target: { tabId, frameId: 0 }, maxReplays: 0 });
      } catch {
        // No picker in the tab, or no content script: nothing to stop.
      }
    },
    async items(tabId: number, op: ItemsRequest['op'], opts?: { confirmed?: boolean }) {
      try {
        const r: unknown = await bus.send(
          CONTENT_ITEMS,
          { op, ...(op === 'all' && opts?.confirmed === true ? { confirmed: true } : {}) },
          { target: { tabId, frameId: 0 }, maxReplays: 0, timeoutMs: op === 'all' ? ITEMS_ALL_TIMEOUT_MS : ITEMS_SCOPE_TIMEOUT_MS },
        );
        const { selected, onPage } = (r ?? {}) as { selected?: unknown; onPage?: unknown };
        return isCount(selected) && isCount(onPage) && selected <= onPage ? { selected, onPage } : null;
      } catch {
        return null;
      }
    },
    async selection(tabId: number) {
      try {
        const r: unknown = await bus.send(CONTENT_SELECTION, {}, { target: { tabId, frameId: 0 }, maxReplays: 0, timeoutMs: SELECTION_TIMEOUT_MS });
        const { text, length } = (r ?? {}) as { text?: unknown; length?: unknown };
        if (typeof text !== 'string' || typeof length !== 'number' || !Number.isInteger(length)) return null;
        const chars = Array.from(text).length;
        return chars <= MAX_SELECTION_PREVIEW && length >= chars ? { text, length } : null;
      } catch {
        return null;
      }
    },
    async unmark(tabId: number, captureIds: string[]) {
      try {
        const r = await bus.send(
          CONTENT_UNMARK,
          { captureIds: [...captureIds] },
          { target: { tabId, frameId: 0 }, maxReplays: 0, timeoutMs: UNMARK_TIMEOUT_MS },
        );
        return typeof r?.removed === 'number' ? r.removed : 0;
      } catch {
        return 0;
      }
    },
  };
}
