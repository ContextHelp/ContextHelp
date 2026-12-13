/**
 * The one worker service a content script reaches: the in-page card reads
 * what it opens with and stages a selection with it. Nothing else crosses
 * from a page to the worker (spec, Contexts: the narrow content-script
 * service).
 */
import { defineService } from '@exo/messaging';
import type { SelectionDefaults, SelectionDraft } from '../worker/capture';

export type { SelectionDefaults, SelectionDraft };

export interface PageCaptureService {
  /**
   * What the card opens with: the highlight stance from options, and no
   * other setting. The sender's page is checked as for `stageSelection`;
   * a refused page gets the refusal (`CaptureRefused`, `CaptureOff`), not
   * the defaults.
   */
  defaults(): Promise<SelectionDefaults>;
  /**
   * Stage the selection as a pending capture of the sender's tab; nothing
   * is sent until "Capture N". The tab and page URL are the sender's, as
   * the browser stamped the message, never fields of the draft. Refused
   * (`CaptureRefused`, `CaptureOff`, `StagingFull`, `TypeError`) before
   * anything is stored.
   */
  stageSelection(draft: SelectionDraft): Promise<{ captureId: string }>;
}

export const pageCaptureService = defineService<PageCaptureService>('capture.page');
