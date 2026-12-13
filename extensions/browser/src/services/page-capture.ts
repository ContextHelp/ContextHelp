/**
 * The one worker service a content script reaches: the in-page card stages
 * a selection with it. Nothing else crosses from a page to the worker
 * (spec, Contexts: the narrow content-script service).
 */
import { defineService } from '@exo/messaging';
import type { SelectionDraft } from '../worker/capture';

export type { SelectionDraft };

export interface PageCaptureService {
  /**
   * Stage the selection as a pending capture of the sender's tab; nothing
   * is sent until "Capture N". The tab and page URL are the sender's, as
   * the browser stamped the message, never fields of the draft. Refused
   * (`CaptureRefused`, `CaptureOff`, `TypeError`) before anything is stored.
   */
  stageSelection(draft: SelectionDraft): Promise<{ captureId: string }>;
}

export const pageCaptureService = defineService<PageCaptureService>('capture.page');
