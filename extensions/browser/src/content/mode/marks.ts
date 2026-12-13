/**
 * Pending passages painted on the page: the CSS Custom Highlight API under
 * one neutral name, styled by a stylesheet the extension injects (ADR-092
 * rule 15). The name and style say nothing of stance or note; a page script
 * may still enumerate the ranges (accepted residual risk).
 */

/** The one highlight name of every pending passage. */
export const MARK_NAME = 'ctxt-pending';

/** System colours for marked text: no literal, and legible on any page. */
const MARK_CSS = `::highlight(${MARK_NAME}){background-color:Mark;color:MarkText}`;

/** The pending captures' marks on the page, by capture id. */
export interface Marks {
  add(captureId: string, range: Range): void;
  /** False when the capture had no mark here. */
  remove(captureId: string): boolean;
  clear(): void;
}

/** The browser's highlight registry and constructor; null where there are none. */
export interface HighlightApi {
  registry: { set(name: string, highlight: unknown): unknown; delete(name: string): unknown };
  Highlight: new (...ranges: Range[]) => unknown;
}

/** `CSS.highlights` and `Highlight`, where the browser has them. */
export function browserHighlights(): HighlightApi | null {
  const g = globalThis as { CSS?: { highlights?: HighlightApi['registry'] }; Highlight?: HighlightApi['Highlight'] };
  return g.CSS?.highlights && g.Highlight ? { registry: g.CSS.highlights, Highlight: g.Highlight } : null;
}

/** Marks on `doc`; without the highlight API nothing is painted. */
export function createMarks(doc: Document, api: HighlightApi | null = browserHighlights()): Marks {
  const ranges = new Map<string, Range>();
  let styled = false;

  function paint() {
    if (!api) return;
    if (ranges.size === 0) {
      api.registry.delete(MARK_NAME);
      return;
    }
    if (!styled) {
      const style = doc.createElement('style');
      style.textContent = MARK_CSS;
      (doc.head ?? doc.documentElement).append(style);
      styled = true;
    }
    api.registry.set(MARK_NAME, new api.Highlight(...ranges.values()));
  }

  return {
    add(captureId, range) {
      ranges.set(captureId, range);
      paint();
    },
    remove(captureId) {
      if (!ranges.delete(captureId)) return false;
      paint();
      return true;
    },
    clear() {
      ranges.clear();
      paint();
    },
  };
}
