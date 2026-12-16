// Where ctxt opens: the browser's side panel (Firefox: sidebar), or the
// same page in a panel-sized popup window. The user picks it in options
// ("Open ctxt in"); automatic picks the window in Brave, which has the
// side panel API but may resolve sidePanel.open() without showing
// anything, so no fallback can notice. Brave is detected only through its
// documented navigator.brave.isBrave(), never the user agent.

/** The "Open ctxt in" setting. */
export type OpenIn = 'auto' | 'panel' | 'window';

export const OPEN_IN_VALUES: readonly OpenIn[] = ['auto', 'panel', 'window'];

export function isOpenIn(v: unknown): v is OpenIn {
  return OPEN_IN_VALUES.includes(v as OpenIn);
}

/** What a panel open asks for first. */
export type PanelPrefer = 'panel' | 'window';

/** The surface to ask for: an explicit choice as is; automatic, a window in Brave only. */
export function preferFor(openIn: OpenIn, brave: boolean): PanelPrefer {
  if (openIn === 'auto') return brave ? 'window' : 'panel';
  return openIn;
}

/** The slice of `navigator` Brave detection reads. */
export interface BraveNavigator {
  brave?: { isBrave?: () => Promise<boolean> };
}

/** Whether this context has navigator.brave.isBrave (a worker may not). */
export function hasBraveApi(nav: object | undefined): nav is BraveNavigator {
  return typeof (nav as BraveNavigator | undefined)?.brave?.isBrave === 'function';
}

/** What navigator.brave.isBrave() answers; false without the API or when it fails. */
export async function detectBrave(nav: object | undefined): Promise<boolean> {
  if (!hasBraveApi(nav)) return false;
  try {
    return (await nav.brave!.isBrave!()) === true;
  } catch {
    return false;
  }
}

/**
 * Tell the worker what this page's navigator.brave answers: an extension
 * page always has `navigator`, the worker may not. A failure is logged.
 */
export async function reportBrave(nav: object | undefined, note: (brave: boolean) => Promise<void>): Promise<void> {
  try {
    await note(await detectBrave(nav));
  } catch (err) {
    console.warn('panel: report the browser:', err instanceof Error ? err.message : String(err));
  }
}
