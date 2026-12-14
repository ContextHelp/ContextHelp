/**
 * Text-quote anchors resolved against the page as it is now (FR-21,
 * ADR-092 rule 19). The page's text is read the way the capture read it
 * (`quoteAnchor`: text nodes in document order, whitespace runs collapsed
 * to one space), then the quote is looked for:
 *
 * - found once: that is it, whatever its context now (text moved or its
 *   surroundings edited);
 * - found more than once: the copy whose surrounding text matches the
 *   anchor's prefix and suffix best, if one matches strictly better than
 *   every other copy;
 * - otherwise (not found, or copies that cannot be told apart): null. The
 *   caller reports it missing; it is never painted on a guess.
 *
 * Text inside scripts, styles, templates and form fields is never matched.
 */
import type { QuoteAnchor } from '../selection';

/** Elements whose text is not shown as page text. */
const HIDDEN = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'TEXTAREA', 'SELECT', 'OPTION']);

/** Copies of a quote looked at; a quote found more often than this is ambiguous. */
const MAX_COPIES = 1000;

const SPACE = /\s/;

interface Segment {
  node: Text;
  /** Where the node's text starts in the collapsed page text. */
  start: number;
  /** How many collapsed characters it adds. */
  length: number;
  /** Whether the collapsed text before it ends in a space (so its leading whitespace adds nothing). */
  afterSpace: boolean;
  hidden: boolean;
}

/** The page's text, collapsed as a capture collapses it, with a way back to the DOM. */
export interface TextIndex {
  text: string;
  segments: Segment[];
  doc: Document;
}

function isHidden(node: Node, root: Node): boolean {
  for (let el = node.parentElement; el && el !== root.parentElement; el = el.parentElement) {
    if (HIDDEN.has(el.tagName)) return true;
  }
  return false;
}

/**
 * Index the text under `root` (the page body). A subtree `skip` names (the
 * extension's own host) is left out.
 */
export function indexText(root: Node, skip: (n: Node) => boolean = () => false): TextIndex {
  const doc = root.ownerDocument ?? (root as Document);
  const walker = doc.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => (skip(n) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT),
  });
  const parts: string[] = [];
  const segments: Segment[] = [];
  let length = 0;
  let afterSpace = false;
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    if (n.nodeType !== Node.TEXT_NODE) continue;
    const node = n as Text;
    const start = length;
    const before = afterSpace;
    let out = '';
    for (const ch of node.data) {
      if (SPACE.test(ch)) {
        if (!afterSpace) out += ' ';
        afterSpace = true;
      } else {
        out += ch;
        afterSpace = false;
      }
    }
    parts.push(out);
    length += out.length;
    segments.push({ node, start, length: out.length, afterSpace: before, hidden: isHidden(node, root) });
  }
  return { text: parts.join(''), segments, doc };
}

/** The segment holding collapsed index `i`. */
function segmentAt(index: TextIndex, i: number): Segment | null {
  const { segments } = index;
  let lo = 0;
  let hi = segments.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    const s = segments[mid];
    if (i < s.start) hi = mid - 1;
    else if (i >= s.start + s.length) lo = mid + 1;
    else return s;
  }
  return null;
}

/** The offset in the node's own text of collapsed index `i` (which falls in `s`). */
function offsetIn(s: Segment, i: number): number {
  let at = s.start;
  let afterSpace = s.afterSpace;
  const data = s.node.data;
  for (let k = 0; k < data.length; k++) {
    const space = SPACE.test(data[k]);
    if (space && afterSpace) continue;
    if (at === i) return k;
    at++;
    afterSpace = space;
  }
  return data.length;
}

/** Characters equal from the end of `a` and `b`. */
function sameTail(a: string, b: string): number {
  let n = 0;
  while (n < a.length && n < b.length && a[a.length - 1 - n] === b[b.length - 1 - n]) n++;
  return n;
}

/** Characters equal from the start of `a` and `b`. */
function sameHead(a: string, b: string): number {
  let n = 0;
  while (n < a.length && n < b.length && a[n] === b[n]) n++;
  return n;
}

/** The range `anchor` names on the indexed page, or null when it does not resolve to one place. */
export function resolveAnchor(index: TextIndex, anchor: QuoteAnchor): Range | null {
  const exact = anchor.exact.replace(/\s+/g, ' ').trim();
  if (!exact) return null;
  const { text } = index;
  const copies: { start: number; score: number }[] = [];
  for (let i = text.indexOf(exact); i >= 0; i = text.indexOf(exact, i + 1)) {
    const first = segmentAt(index, i);
    const last = segmentAt(index, i + exact.length - 1);
    if (!first || !last || first.hidden || last.hidden) continue;
    if (copies.length >= MAX_COPIES) return null;
    const before = text.slice(Math.max(0, i - anchor.prefix.length), i);
    const after = text.slice(i + exact.length, i + exact.length + anchor.suffix.length);
    copies.push({ start: i, score: sameTail(before, anchor.prefix) + sameHead(after, anchor.suffix) });
  }
  if (copies.length === 0) return null;
  copies.sort((a, b) => b.score - a.score);
  if (copies.length > 1 && copies[0].score === copies[1].score) return null;
  const { start } = copies[0];
  const first = segmentAt(index, start)!;
  const last = segmentAt(index, start + exact.length - 1)!;
  const range = index.doc.createRange();
  range.setStart(first.node, offsetIn(first, start));
  range.setEnd(last.node, offsetIn(last, start + exact.length - 1) + 1);
  return range;
}
