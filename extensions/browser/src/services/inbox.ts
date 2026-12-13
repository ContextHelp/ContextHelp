import { defineService } from '@exo/messaging';
import type { Stance } from '../models/captures';

/**
 * A note for the inbox, as the capture form sends it. No URL and no tab:
 * the worker takes the source from the browser's active tab.
 */
export interface InboxNote {
  /** The text that becomes the inbox object's content. */
  content: string;
  /** The owner's private note on it (`inbox_note`). */
  note?: string;
  hints?: string[];
  /** `@ns.name` entity mentions. */
  mentions?: string[];
  profile?: string;
  /** Only when the user picked one. */
  stance?: Stance;
}

/**
 * Note to inbox (FR-4), served by the worker to extension pages. The
 * worker resolves the active tab, refuses the pages a capture refuses,
 * applies the domain lists and redaction, and counts the note against the
 * daily limit before any server call. Rejects with `CaptureRefused`,
 * `CaptureOff` or `LimitReached`, nothing sent.
 */
export interface InboxService {
  send(input: InboxNote): Promise<{ captureId: string }>;
}

export const inboxService = defineService<InboxService>('inbox');
