import { currentSender } from '@exo/messaging';
import { CaptureRefused } from '../models/outbound';
import type { PageCaptureService } from '../services/page-capture';
import type { CaptureWorker, SelectionDraft } from './capture';

/**
 * The in-page card's staging service. Identity is the browser-stamped
 * sender: its tab and document URL, read before the first await. A sender
 * outside a tab's top frame is refused: the card lives in the top frame.
 * The draft is passed on as data; any tab or URL in it is never read.
 */
export class PageCaptureWorker implements PageCaptureService {
  constructor(private readonly capture: Pick<CaptureWorker, 'stageSelection'>) {}

  stageSelection(draft: SelectionDraft): Promise<{ captureId: string }> {
    const s = currentSender();
    if (s?.kind !== 'content-script' || s.tabId === undefined || s.frameId !== 0 || !s.url) {
      return Promise.reject(new CaptureRefused('scheme'));
    }
    return this.capture.stageSelection({ tabId: s.tabId, url: s.url }, draft);
  }
}
