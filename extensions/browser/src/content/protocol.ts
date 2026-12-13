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
/** The worker asks the tab to open the in-page card for its current selection. */
export const CONTENT_OPEN_CARD = 'content.openCard';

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
  /** No data either way but whether a card opened: the script reads its own selection. */
  [CONTENT_OPEN_CARD]: (request: Record<string, never>) => { opened: boolean };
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
const fromWorker = (sender: MessageSender): boolean => sender.trusted && sender.tabId === undefined;

/** Answer extract requests on `bus`. */
export function serveContent(bus: MessageBus<ContentProtocol>, loc?: PageLocation): Unsubscribe {
  return bus.onMessage(CONTENT_EXTRACT, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    return extract(data.kind, loc);
  });
}

/** The in-page card, as the worker's open request reaches it. */
export interface CardOpener {
  /** Open the card for the current selection; false when there is none. */
  open(): Promise<boolean>;
}

/**
 * Answer the worker's open-card request on `bus` (a command or menu click
 * on this tab). Whatever the request carries is ignored; a card that fails
 * to open answers false.
 */
export function serveCardOpener(bus: MessageBus<ContentProtocol>, card: CardOpener): Unsubscribe {
  return bus.onMessage(CONTENT_OPEN_CARD, async ({ sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const opened = await card.open().catch(() => false);
    return { opened };
  });
}
