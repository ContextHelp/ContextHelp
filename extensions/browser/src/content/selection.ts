/**
 * Selection capture: the text, the heading it sits under and a
 * text-quote anchor (`exact`, `prefix`, `suffix`) for repainting the
 * highlight on revisit (FR-2, FR-21).
 */

/** Context kept on each side of the quote, in characters. */
export const ANCHOR_CONTEXT = 32;

// A type alias, not an interface: it crosses the message bus, whose
// serializable bound needs an implicit index signature.
export type QuoteAnchor = {
  exact: string;
  prefix: string;
  suffix: string;
};

export class NoSelection extends Error {
  constructor() {
    super('no text selected');
    this.name = 'NoSelection';
  }
}

const normalise = (s: string): string => s.replace(/\s+/g, ' ');

/** The current selection's text, trimmed. */
export function selectionText(sel: Selection | null = document.getSelection()): string {
  const text = sel && sel.rangeCount > 0 ? sel.toString().trim() : '';
  if (!text) throw new NoSelection();
  return text;
}

/** The current selection's first range. */
export function selectionRange(sel: Selection | null = document.getSelection()): Range {
  if (!sel || sel.rangeCount === 0 || sel.isCollapsed) throw new NoSelection();
  return sel.getRangeAt(0);
}

/**
 * Text of the closest h1-h6 at or before the selection start in document
 * order; undefined when none precedes it.
 */
export function nearestHeading(range: Range): string | undefined {
  const start = range.startContainer;
  const doc = start.ownerDocument ?? (start as Document);
  let found: Element | undefined;
  for (const h of Array.from(doc.querySelectorAll('h1, h2, h3, h4, h5, h6'))) {
    const before = h.compareDocumentPosition(start) & Node.DOCUMENT_POSITION_FOLLOWING;
    if (!before && !h.contains(start)) break;
    found = h;
  }
  const text = found ? normalise(found.textContent ?? '').trim() : '';
  return text || undefined;
}

/** Last / first `n` code points, so a surrogate pair is never split. */
const tail = (s: string, n: number): string => Array.from(s).slice(-n).join('');
const head = (s: string, n: number): string => Array.from(s).slice(0, n).join('');

/** Document text before (`'before'`) or after (`'after'`) the range. */
function outside(range: Range, side: 'before' | 'after'): string {
  const doc = range.startContainer.ownerDocument ?? (range.startContainer as Document);
  const root = doc.body ?? doc.documentElement;
  if (!root) return '';
  const r = doc.createRange();
  r.selectNodeContents(root);
  if (side === 'before') r.setEnd(range.startContainer, range.startOffset);
  else r.setStart(range.endContainer, range.endOffset);
  return r.toString();
}

/**
 * Whitespace-normalised quote with up to {@link ANCHOR_CONTEXT} characters
 * of context each side. Whitespace at the edges of the selection belongs
 * to the context, so `exact` is trimmed.
 */
export function quoteAnchor(range: Range): QuoteAnchor {
  const raw = range.toString();
  const lead = /^\s*/.exec(raw)![0];
  const trail = /\s*$/.exec(raw)![0];
  return {
    exact: normalise(raw).trim(),
    prefix: tail(normalise(outside(range, 'before') + lead), ANCHOR_CONTEXT),
    suffix: head(normalise(trail + outside(range, 'after')), ANCHOR_CONTEXT),
  };
}
