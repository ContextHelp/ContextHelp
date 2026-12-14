/**
 * Pending captures of a page visit (capture mode, FR-20), served by the
 * worker to extension pages only. The sidebar lists them, sets the carry
 * and sends or discards them; content scripts never reach this service.
 */
import { defineService } from '@exo/messaging';
import type { Embedding } from '../assist/related';
import type { CaptureKind, Stance } from '../models/captures';

/** A pending capture as the sidebar lists it. */
// Type aliases, not interfaces: they cross the message bus.
export type PendingCapture = {
  id: string;
  kind: CaptureKind;
  title: string;
  /** The quoted passage of a highlight. */
  quote?: string;
  stance?: Stance;
  note?: string;
};

/**
 * The Scope block (FR-24) while list items are pending: how many are
 * selected (the sitting's pending items) and how many candidates the page
 * shows (from the page's item picker; absent when it did not answer).
 */
export type PendingScope = { selected: number; onPage?: number };

/** The user's yes to more than 50 items at once (NFR-8), given after the question. */
export type Confirmed = { confirmed?: boolean };

/** Hints and mentions applied to every pending capture of a sitting. */
export type CarryInput = { hints: string[]; mentions: string[] };

/** The pending captures of the page in a tab, oldest first, with what they will be sent with. */
export type PendingView = {
  sittingId: string;
  /** The target profile they go into; empty for the server's default. */
  profile: string;
  carry: CarryInput;
  captures: PendingCapture[];
  /** The server's embedder kind as the worker knows it (null: not known yet), for the question before more than 50 items. */
  embedding: Embedding | null;
  /** Present while at least one list item is pending. */
  scope?: PendingScope;
};

export interface PendingService {
  /**
   * The pending captures of the page `tabId` shows: of its current visit,
   * or of an earlier visit within the last 24 h (offered on return). Null
   * when there are none or the tab cannot be captured.
   */
  forTab(tabId: number): Promise<PendingView | null>;
  /** Set the sitting's carry; a malformed mention is refused. */
  carry(sittingId: string, carry: CarryInput): Promise<void>;
  /**
   * "Capture N": every pending capture of the sitting, with the carry and
   * the target profile applied, counted against the daily limit and sent
   * as one batch, each its own body sharing the sitting id. Refused whole
   * with `LimitReached`, or with `NeedsConfirmation` when more than 50 of
   * them are items and `confirmed` is not set; the captures stay pending.
   */
  capture(sittingId: string, opts?: Confirmed): Promise<{ count: number }>;
  /**
   * × on one capture: drop it if it is still pending in this sitting, and
   * clear its mark on the page while the sitting's tab still shows it.
   * Nothing is sent.
   */
  remove(sittingId: string, captureId: string): Promise<void>;
  /** Drop every pending capture of the sitting and clear their marks the same way; nothing is sent. */
  discardAll(sittingId: string): Promise<void>;
  /**
   * The Scope block's "all M on this page": ask the item picker in the
   * sitting's tab, while it still shows the sitting's page, to select every
   * candidate; it stages them as a click would. `confirmed`: the user
   * already said yes to more than 50 here, so the page does not ask again.
   * Nothing is sent. Refused with a reason when the sitting ended or the
   * page does not answer.
   */
  selectAllItems(sittingId: string, opts?: Confirmed): Promise<void>;
}

export const pendingService = defineService<PendingService>('capture.pending');
