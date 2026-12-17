// Where ctxt opens: the browser's side panel (Firefox: sidebar), or the
// same page in a panel-sized popup window. The user picks it in options
// ("Open ctxt in"); the side panel unless they pick the window, in every
// browser. Brave has the side panel API but may resolve sidePanel.open()
// without showing anything, so no fallback can notice: options says so
// beside the choice instead.

/** The "Open ctxt in" setting. */
export type OpenIn = 'panel' | 'window';

export const OPEN_IN_VALUES: readonly OpenIn[] = ['panel', 'window'];

export function isOpenIn(v: unknown): v is OpenIn {
  return OPEN_IN_VALUES.includes(v as OpenIn);
}
