/**
 * The one worker service a content script reaches: the in-page card reads
 * what it opens with and stages a selection with it. Nothing else crosses
 * from a page to the worker (spec, Contexts: the narrow content-script
 * service).
 */
import { defineService } from '@exo/messaging';
import type { SelectionDefaults, SelectionDraft } from '../worker/capture';

export type { SelectionDefaults, SelectionDraft };

/**
 * What the card asks its defaults with: the gesture id of the worker's
 * open request when the card opens for one (a command or menu click),
 * nothing for a selection release.
 */
// Type alias, not an interface: it crosses the message bus.
export type DefaultsRequest = { gesture?: string };

export interface PageCaptureService {
  /**
   * What the card opens with: the highlight stance from options and
   * whether the caller is the server owner (for the FR-16 note notice;
   * false when unknown), and no other setting. The sender's page is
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
}

export const pageCaptureService = defineService<PageCaptureService>('capture.page');
