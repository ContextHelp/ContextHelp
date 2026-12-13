/**
 * The open-card requests a gesture (command, menu click) has in flight. The
 * worker issues one per request and the card claims it, through its
 * defaults, before it opens; when the wait for the card ends the worker
 * settles it. A claim after that is refused, so once the gesture's fallback
 * staging ran no card opens for it, and a card that claimed in time stops
 * the fallback even if its answer comes late. One stage per gesture.
 */

/** Longest gesture id the content script may hand back; issued ids are UUIDs. */
export const MAX_GESTURE_ID = 64;

/** A gesture's card asked for its defaults after the worker stopped waiting. Matched by name. */
export class CardTooLate extends Error {
  override readonly name = 'CardTooLate';
  constructor() {
    super('The selection was clipped without the card.');
  }
}

export class CardGestures {
  private readonly open = new Map<string, { tabId: number; claimed: boolean }>();

  constructor(private readonly newId: () => string = () => crypto.randomUUID()) {}

  /** A fresh gesture for an open request to `tabId`. */
  issue(tabId: number): string {
    const id = this.newId();
    this.open.set(id, { tabId, claimed: false });
    return id;
  }

  /** The card in `tabId` claims `gesture`: true once, while the worker still waits, for the tab it was issued to. */
  claim(gesture: string, tabId: number): boolean {
    const g = this.open.get(gesture);
    if (!g || g.claimed || g.tabId !== tabId) return false;
    g.claimed = true;
    return true;
  }

  /** The worker stops waiting: forget `gesture`; true when a card claimed it. */
  settle(gesture: string): boolean {
    const g = this.open.get(gesture);
    this.open.delete(gesture);
    return g?.claimed === true;
  }
}
