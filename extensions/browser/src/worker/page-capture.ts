import { currentSender } from '@exo/messaging';
import { CaptureRefused } from '../models/outbound';
import type { DefaultsRequest, ItemsDraft, PageCaptureService, StagedItems, UnstageItemsDraft } from '../services/page-capture';
import type { CaptureWorker } from './capture';
import type { ElementDraft, IncludeDraft, NoteDraft, PageDraft, PageSender, SelectionDefaults, SelectionDraft } from './page-staging';
import { CardTooLate, MAX_GESTURE_ID, type CardGestures } from './card-gestures';

/**
 * The in-page card's, the capture-mode toolbar's and the ingest preview's service. Identity is
 * the browser-stamped sender: its tab and document URL, read before the
 * first await. A sender outside a tab's top frame is refused: the card and
 * the toolbar live in the top frame. The draft is
 * passed on as data; any tab or URL in it is never read. A card opened for
 * a gesture claims the gesture through its defaults: once the worker stopped
 * waiting for it (its fallback staged the selection), the claim is refused
 * with `CardTooLate` and that card never opens.
 */
export class PageCaptureWorker implements PageCaptureService {
  constructor(
    private readonly capture: Pick<
      CaptureWorker,
      'stageSelection' | 'stageElement' | 'stagePage' | 'stageNote' | 'include' | 'stageItems' | 'selectionDefaults'
    >,
    private readonly gestures: Pick<CardGestures, 'claim'>,
    /** Drops an item toggled off (`PendingWorker.unstage`); absent, nothing is dropped. */
    private readonly items?: { unstage(from: PageSender, draft: UnstageItemsDraft): Promise<{ removed: number }> },
  ) {}

  async defaults(request: DefaultsRequest = {}): Promise<SelectionDefaults> {
    const from = sender();
    const gesture = gestureOf(request);
    const { stance, owner, stanceStyle, profile, capturedAt } = await this.capture.selectionDefaults(from);
    if (gesture !== undefined && !this.gestures.claim(gesture, from.tabId)) throw new CardTooLate();
    // These alone cross to the page, whatever else the worker knows: the
    // stance, the owner flag, the stance style, the profile name and, when
    // the lookups found the page, when it was first captured.
    return { stance, owner, stanceStyle, profile, ...(capturedAt !== undefined ? { capturedAt } : {}) };
  }

  stageSelection(draft: SelectionDraft): Promise<{ captureId: string }> {
    return fromSender((from) => this.capture.stageSelection(from, draft));
  }

  stageElement(draft: ElementDraft): Promise<{ captureId: string }> {
    return fromSender((from) => this.capture.stageElement(from, draft));
  }

  stagePage(draft: PageDraft): Promise<{ captureId: string }> {
    return fromSender((from) => this.capture.stagePage(from, draft));
  }

  stageNote(draft: NoteDraft): Promise<{ captureId: string }> {
    return fromSender((from) => this.capture.stageNote(from, draft));
  }

  include(draft: IncludeDraft): Promise<{ captureId: string }> {
    return fromSender((from) => this.capture.include(from, draft));
  }

  stageItems(draft: ItemsDraft): Promise<StagedItems> {
    return fromSender((from) => this.capture.stageItems(from, draft));
  }

  unstageItems(draft: UnstageItemsDraft): Promise<{ removed: number }> {
    return fromSender(async (from) => (this.items ? this.items.unstage(from, draft) : { removed: 0 }));

  }
}

/** `run` for the stamped sender, read now (before any await); a refused sender rejects. */
function fromSender<T>(run: (from: PageSender) => Promise<T>): Promise<T> {
  let from: PageSender;
  try {
    from = sender();
  } catch (e) {
    return Promise.reject(e);
  }
  return run(from);
}

/** The gesture a defaults request names, checked: it comes from a script that shares the page's process. */
function gestureOf(request: unknown): string | undefined {
  if (typeof request !== 'object' || request === null) throw new TypeError('capture: invalid defaults request');
  const g = (request as { gesture?: unknown }).gesture;
  if (g === undefined) return undefined;
  if (typeof g !== 'string' || g.length === 0 || g.length > MAX_GESTURE_ID) {
    throw new TypeError('capture: invalid defaults request (gesture)');
  }
  return g;
}

/** The calling content script, if it is a tab's top frame; else `CaptureRefused`. */
function sender(): PageSender {
  const s = currentSender();
  if (s?.kind !== 'content-script' || s.tabId === undefined || s.frameId !== 0 || !s.url) {
    throw new CaptureRefused('scheme');
  }
  return { tabId: s.tabId, url: s.url };
}
