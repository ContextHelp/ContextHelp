import type { MessageBus } from '@exo/types';
import { CONTENT_EXTRACT, type ContentProtocol, type ExtractKind } from '../content/protocol';
import type { ContentClient } from './capture';

/** How long the element picker may wait for the user's click (Esc cancels sooner). */
export const PICK_TIMEOUT_MS = 5 * 60_000;

/**
 * The worker's end of the content script protocol. An extract request is
 * never replayed: a replay would start the picker twice. The answer comes
 * from a script that shares the page's process, so its kind is checked.
 */
export function contentClient(bus: MessageBus<ContentProtocol>): ContentClient {
  return {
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
