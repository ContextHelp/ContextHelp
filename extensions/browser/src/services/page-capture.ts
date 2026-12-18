/**
 * The one worker service a content script reaches: the in-page card reads
 * what it opens with and stages a selection with it, and the capture-mode
 * toolbar stages an element, the whole page or a note, and the ingest
 * preview includes a dropped block anyway. Nothing else crosses
 * from a page to the worker (the narrow content-script
 * service).
 */
import { defineService } from '@exo/messaging';
import type { ItemsDraft, StagedItems, UnstageItemsDraft } from '../models/item-draft';
import type { ElementDraft, IncludeDraft, NoteDraft, PageDraft, SelectionDefaults, SelectionDraft } from '../worker/page-staging';

export type {
  ElementDraft,
  IncludeDraft,
  ItemsDraft,
  NoteDraft,
  PageDraft,
  SelectionDefaults,
  SelectionDraft,
  StagedItems,
  UnstageItemsDraft,
};

/**
 * What the card asks its defaults with: the gesture id of the worker's
 * open request when the card opens for one (a command or menu click),
 * nothing for a selection release.
 */
// Type alias, not an interface: it crosses the message bus.
export type DefaultsRequest = { gesture?: string };

export interface PageCaptureService {
  /**
   * What the card opens with: the highlight stance from options,
   * whether the caller is the server owner (for the note notice;
   * false when unknown), the stance style from options, the profile
   * captures go into (empty for the server's default) and, only when the
   * lookups found the tab's page, when it was first captured; no other
   * setting. The sender's page is
   * checked as for `stageSelection`; a refused page gets the refusal
   * (`CaptureRefused`, `CaptureOff`), not the defaults. With a gesture, the
   * card claims it: a gesture the worker no longer waits for, or already
   * claimed, or issued to another tab, is refused (`CardTooLate`).
   */
  defaults(request?: DefaultsRequest): Promise<SelectionDefaults>;
  /**
   * Stage the selection as a pending capture of the sender's tab; nothing
   * is sent until "Capture N". The tab and page URL are the sender's, as
   * the browser stamped the message, never fields of the draft. Refused
   * (`CaptureRefused`, `CaptureOff`, `StagingFull`, `DraftTooLarge`,
   * `TypeError`) before anything is stored.
   */
  stageSelection(draft: SelectionDraft): Promise<{ captureId: string }>;
  /**
   * Capture mode's Pick element: stage the element the selector names in
   * the sender's tab. The worker reads the element from the tab's top frame
   * itself; no element text is a field of the request. The same identity
   * and refusals as `stageSelection` (and `DraftTooLarge` for a selector
   * past `MAX_SELECTOR_BYTES`); nothing is sent until "Capture N".
   */
  stageElement(draft: ElementDraft): Promise<{ captureId: string }>;
  /** Capture mode's Whole page: as `stageElement`, for the readable page. */
  stagePage(draft: PageDraft): Promise<{ captureId: string }>;
  /**
   * Capture mode's Note: stage the typed text as a note of the sender's
   * page (to the inbox at "Capture N"); the title is the tab's. Text past
   * the inbox note limit is `DraftTooLarge`.
   */
  stageNote(draft: NoteDraft): Promise<{ captureId: string }>;
  /**
   * The ingest preview's "include anyway": add the dropped block the
   * selector names to the pending page capture holding the sender's tab's
   * preview. Only the selector crosses: the worker reads the block's
   * markdown from the tab's top frame itself, appends it to the stored body
   * and the selector to the capture's `include[]`. The same identity and
   * refusals as `stageSelection`, plus `NothingToInclude` (no such pending
   * capture) and `DraftTooLarge`; nothing is sent until "Capture N".
   */
  include(draft: IncludeDraft): Promise<{ captureId: string }>;
  /**
   * Capture mode's Pick items: stage each picked item (its text and
   * mapped fields) as a pending capture of kind `item` of the sender's page,
   * all or none; ids in draft order. The list is the sender's page, never a
   * field. The same identity and refusals as `stageSelection`, every item
   * and field checked and bounded; a batch past the pending cap is refused
   * whole (`StagingFull`); more than 50 items without `confirmed` are
   * refused whole (`NeedsConfirmation`). The answer names the server's
   * embedder kind, for the picker's question. Nothing is sent until
   * "Capture N".
   */
  stageItems(draft: ItemsDraft): Promise<StagedItems>;
  /**
   * An item toggled off: drop the named captures, only those still pending,
   * of kind `item`, in the sender tab's open visit of the sender's page;
   * any other id is skipped. Nothing is sent. Answers how many went.
   */
  unstageItems(draft: UnstageItemsDraft): Promise<{ removed: number }>;
}

export const pageCaptureService = defineService<PageCaptureService>('capture.page');
