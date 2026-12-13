/**
 * What the worker asks of the content script. The worker reaches the
 * script in a given tab over this protocol (`{ target: { tabId } }`);
 * the script never calls the server and never holds the token.
 */
import type { MessageBus, MessageSender, Unsubscribe } from '@exo/types';
import type { QuoteAnchor } from './selection';
import { extract } from './extract';
import type { PageLocation } from './extract';

export const CONTENT_NAMESPACE = 'ctxt.content';
export const CONTENT_EXTRACT = 'content.extract';

export type ExtractKind = 'page' | 'selection' | 'element';

// Type alias for the bus's serializable bound (see QuoteAnchor).
export type ExtractResult = {
  kind: ExtractKind;
  /** normalizeUrl(location.href). */
  url: string;
  title: string;
  /** Page or element markdown, capped (NFR-4). */
  content?: string;
  truncated?: boolean;
  selection?: string;
  heading?: string;
  anchor?: QuoteAnchor;
  /** Element only: resolves to exactly the picked element. */
  selector?: string;
};

export interface ContentProtocol {
  [CONTENT_EXTRACT]: (request: { kind: ExtractKind }) => ExtractResult;
}

export class UntrustedSender extends Error {
  constructor() {
    super('extract requests are served to the extension worker only');
    this.name = 'UntrustedSender';
  }
}

/**
 * Only the worker may ask: the sender is this extension (`trusted`) and
 * not another tab's content script (those carry a `tabId`).
 */
const fromWorker = (sender: MessageSender): boolean => sender.trusted && sender.tabId === undefined;

/** Answer extract requests on `bus`. */
export function serveContent(bus: MessageBus<ContentProtocol>, loc?: PageLocation): Unsubscribe {
  return bus.onMessage(CONTENT_EXTRACT, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    return extract(data.kind, loc);
  });
}
