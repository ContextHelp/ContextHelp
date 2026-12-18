import type { PageView } from '../../../services/page';

/** The kind tabs the capture form shows, in order. */
export type FormKind = 'page' | 'selection' | 'element';

const CAPTURE: Record<FormKind, string> = {
  page: 'Capture page',
  selection: 'Capture selection',
  element: 'Capture element',
};

/**
 * `view` when it is about the page at `captureUrl` (the shown page's
 * canonical URL); undefined when it answers for another page, as after a
 * tab switch while the read for the new tab is in flight or has failed. A
 * reason nothing was looked up names no page and is kept.
 */
export function viewOfPage(view: PageView | undefined, captureUrl: string | undefined): PageView | undefined {
  if (!view || view.blocked) return view;
  return captureUrl !== undefined && view.url === captureUrl ? view : undefined;
}

/**
 * Whether a capture of `kind` updates an earlier one instead of adding
 * another: a page capture, when the page's lookup found the page object
 * stored under the page's URL as its source key in the active profile
 * (`view.keyed`), and the lookup was for the shown page (`captureUrl`).
 * The server then updates that object in place, however long ago it was
 * captured. Selections and elements are keyed by their text and
 * selector, which the form does not look up: never.
 */
export function updatesCapture(kind: FormKind, view: PageView | undefined, captureUrl: string | undefined): boolean {
  const v = viewOfPage(view, captureUrl);
  return kind === 'page' && !!v && !v.blocked && v.keyed === true;
}

/**
 * The primary button's label for `kind` on the shown page (`captureUrl`)
 * that `view` describes: "Update", else "Capture page" and so on.
 */
export function primaryLabel(kind: FormKind, view: PageView | undefined, captureUrl: string | undefined): string {
  return updatesCapture(kind, view, captureUrl) ? 'Update' : CAPTURE[kind];
}
