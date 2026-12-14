/**
 * The content script's end of the worker's paint and unpaint requests
 * (FR-21). Kept out of protocol.ts so the request check, and what it
 * imports, ships only with the highlight layer.
 */
import type { MessageBus, Unsubscribe } from '@exo/types';
import type { PageLocation } from '../extract';
import { CONTENT_PAINT, CONTENT_UNPAINT, UntrustedSender, fromWorker, type ContentProtocol } from '../protocol';
import { normalizeUrl } from '../../url/normalize';
import { checkPaintRequest, type PaintRequest, type PaintResult } from './request';

/** Highlights sent for another page than the one the script runs on. */
export class PageMismatch extends Error {
  constructor() {
    super('highlights are for another page');
    this.name = 'PageMismatch';
  }
}

/** The repainted highlights, as the worker's paint requests reach them. */
export interface Painter {
  paint(request: PaintRequest): PaintResult;
  unpaint(): void;
}

/**
 * Answer the worker's paint and unpaint requests on `bus`. A paint request
 * is checked whole before the page is touched, and refused (`PageMismatch`)
 * when its URL is not this page's: the tab may have moved on since the
 * worker looked it up.
 */
export function servePainter(bus: MessageBus<ContentProtocol>, painter: Painter, loc: PageLocation = location): Unsubscribe {
  const offPaint = bus.onMessage(CONTENT_PAINT, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const request = checkPaintRequest(data);
    let here: string;
    try {
      here = normalizeUrl(loc.href);
    } catch {
      throw new PageMismatch();
    }
    if (request.url !== here) throw new PageMismatch();
    return painter.paint(request);
  });
  const offUnpaint = bus.onMessage(CONTENT_UNPAINT, async ({ sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    painter.unpaint();
    return { ok: true as const };
  });
  return () => {
    offPaint();
    offUnpaint();
  };
}
