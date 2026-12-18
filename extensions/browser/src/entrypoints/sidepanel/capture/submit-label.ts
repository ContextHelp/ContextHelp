import type { PageView } from '../../../services/page';
import { primaryLabel, type FormKind } from './primary';

/** The Element tab's state the primary button reads. */
export interface ElementSubmitState {
  /** Elements in the staged list. */
  staged: number;
  /** A pick is in progress on the page. */
  picking: boolean;
}

/**
 * The capture form's primary button: its words, and whether the kind's own
 * state turns it off (the form's other checks, such as a page that cannot
 * be captured, still apply). The one place the panel footer reads them.
 * Page and Selection: `primaryLabel` for the shown page (`captureUrl`)
 * that `view` describes ("Update", else "Capture page" / "Capture
 * selection"). Element: "Finish picking first" while picking, else
 * "Capture element" or "Capture N elements", off with none staged.
 */
export function submitLabel(
  kind: FormKind,
  element: ElementSubmitState,
  view?: PageView,
  captureUrl?: string,
): { text: string; disabled: boolean } {
  if (kind !== 'element') return { text: primaryLabel(kind, view, captureUrl), disabled: false };
  if (element.picking) return { text: 'Finish picking first', disabled: true };
  if (element.staged === 1) return { text: 'Capture element', disabled: false };
  return { text: `Capture ${element.staged} elements`, disabled: element.staged === 0 };
}
