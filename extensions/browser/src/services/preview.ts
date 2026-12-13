/**
 * The ingest preview (FR-23) for the tab the capture form shows. The side
 * panel holds tabs over a port of its own: the form holds the tab while it
 * would capture the page and releases it on submit, another kind or another
 * tab; the worker shows the preview on the page while any holder keeps it.
 * The port is the holder: when it closes (the panel closed, even without
 * running its cleanup) the worker lets go of every tab it held. Nothing
 * about the page comes back.
 */

/** Port name the side panel opens to hold the ingest preview; extension pages only. */
export const PREVIEW_PORT = 'ctxt-ingest-preview';

/** What the panel posts on {@link PREVIEW_PORT}: hold or release one tab. */
export type HoldMessage = { hold: number } | { release: number };

const isTabId = (v: unknown): v is number => typeof v === 'number' && Number.isInteger(v) && v >= 0;

/** A hold message and nothing else: one key, a tab id. */
export function isHoldMessage(m: unknown): m is HoldMessage {
  if (typeof m !== 'object' || m === null) return false;
  const keys = Object.keys(m);
  if (keys.length !== 1 || (keys[0] !== 'hold' && keys[0] !== 'release')) return false;
  return isTabId((m as Record<string, unknown>)[keys[0]]);
}

/** The form's side: hold the tab it shows, release it when it no longer would capture it. */
export interface FormPreview {
  hold(tabId: number): void;
  release(tabId: number): void;
}
