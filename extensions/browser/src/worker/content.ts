import type { MessageBus } from '@exo/types';
import { CONTENT_EXTRACT, CONTENT_OPEN_CARD, type ContentProtocol, type ExtractKind } from '../content/protocol';
import type { ContentClient } from './capture';

/** How long the element picker may wait for the user's click (Esc cancels sooner). */
export const PICK_TIMEOUT_MS = 5 * 60_000;

/** How long a gesture waits for the tab to answer whether the card opened. */
export const OPEN_CARD_TIMEOUT_MS = 2_000;

/** The worker's end of the content script protocol, per tab. */
export interface ContentTabs extends ContentClient {
  /**
   * Ask the tab's top frame to open the in-page card for its own selection.
   * Sends no page data. False when no card opened: no selection, no
   * content script in the tab, or no answer in time.
   */
  openCard(tabId: number): Promise<boolean>;
}

/**
 * The worker's end of the content script protocol. An extract request is
 * never replayed: a replay would start the picker twice. The answer comes
 * from a script that shares the page's process, so its kind is checked.
 */
export function contentClient(bus: MessageBus<ContentProtocol>): ContentTabs {
  return {
    async openCard(tabId: number) {
      try {
        const r = await bus.send(
          CONTENT_OPEN_CARD,
          {},
          { target: { tabId, frameId: 0 }, maxReplays: 0, timeoutMs: OPEN_CARD_TIMEOUT_MS },
        );
        return r?.opened === true;
      } catch {
        return false;
      }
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
