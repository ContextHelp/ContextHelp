import { currentSender } from '@exo/messaging';
import { CaptureRefused } from '../models/outbound';
import type { PageCaptureService } from '../services/page-capture';
import type { CaptureWorker, PageSender, SelectionDefaults, SelectionDraft } from './capture';

/**
 * The in-page card's service. Identity is the browser-stamped sender: its
 * tab and document URL, read before the first await. A sender outside a
 * tab's top frame is refused: the card lives in the top frame. The draft is
 * passed on as data; any tab or URL in it is never read.
 */
export class PageCaptureWorker implements PageCaptureService {
  constructor(private readonly capture: Pick<CaptureWorker, 'stageSelection' | 'selectionDefaults'>) {}

  async defaults(): Promise<SelectionDefaults> {
    const { stance } = await this.capture.selectionDefaults(sender());
    // The stance alone crosses to the page, whatever else the worker knows.
    return { stance };
  }

  stageSelection(draft: SelectionDraft): Promise<{ captureId: string }> {
    let from: PageSender;
    try {
      from = sender();
    } catch (e) {
      return Promise.reject(e);
    }
    return this.capture.stageSelection(from, draft);
  }
}

/** The calling content script, if it is a tab's top frame; else `CaptureRefused`. */
function sender(): PageSender {
  const s = currentSender();
  if (s?.kind !== 'content-script' || s.tabId === undefined || s.frameId !== 0 || !s.url) {
    throw new CaptureRefused('scheme');
  }
  return { tabId: s.tabId, url: s.url };
}
