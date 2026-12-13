import type { MessageBus } from '@exo/types';
import { CONTENT_EXTRACT, CONTENT_OPEN_CARD, type ContentProtocol, type ExtractKind } from '../content/protocol';
import type { ContentClient } from './capture';
import type { CardGestures } from './card-gestures';

/** How long the element picker may wait for the user's click (Esc cancels sooner). */
export const PICK_TIMEOUT_MS = 5 * 60_000;

/** How long a gesture waits for the tab to answer whether the card opened. */
export const OPEN_CARD_TIMEOUT_MS = 2_000;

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
}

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
    async extract(tabId: number, kind: ExtractKind) {
      const r = await bus.send(
        CONTENT_EXTRACT,
        { kind },
        { target: { tabId }, maxReplays: 0, ...(kind === 'element' ? { timeoutMs: PICK_TIMEOUT_MS } : {}) },
      );
      if (r.kind !== kind) throw new Error(`content: asked for ${kind}, got ${String(r.kind)}`);
      return r;
    },
  };
}
