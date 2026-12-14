/**
 * Item pattern detection (FR-24): from the clicked element, walk up to the
 * nearest ancestor whose siblings share its structure: the same tag, a
 * like class set, at least `MIN_ITEMS` of them, and a similar subtree
 * shape. Layout is never read, so a CSS grid is found as a list is. Reads
 * the DOM only; changes nothing.
 */

/** Alike siblings (the clicked item included) that make a list. */
export const MIN_ITEMS = 3;

/** Jaccard similarity two class sets, or two subtree shapes, must reach to be alike. */
export const ALIKE = 0.5;

/** How deep below an item its shape looks. */
const SHAPE_DEPTH = 3;

export interface ItemPattern {
  /** The element the items are children of. */
  container: Element;
  /** The items, in document order; the clicked one among them. */
  items: Element[];
}

export interface DetectOptions {
  /** Elements never taken as an item or container (capture mode's own UI). */
  exclude?: readonly Element[];
}

function jaccard(a: ReadonlySet<string>, b: ReadonlySet<string>): number {
  if (a.size === 0 && b.size === 0) return 1;
  let both = 0;
  for (const x of a) if (b.has(x)) both++;
  return both / (a.size + b.size - both);
}

const classes = (el: Element): Set<string> => new Set(Array.from(el.classList));

/** The tag paths below `el`, `SHAPE_DEPTH` levels deep: its shape, classes aside. */
function shape(el: Element): Set<string> {
  const out = new Set<string>();
  const walk = (node: Element, path: string, depth: number) => {
    if (depth === SHAPE_DEPTH) return;
    for (const child of Array.from(node.children)) {
      const p = path ? `${path}>${child.localName}` : child.localName;
      out.add(p);
      walk(child, p, depth + 1);
    }
  };
  walk(el, '', 0);
  return out;
}

/** Whether `b` repeats `a`: same tag, like classes, like shape. */
function alike(a: Element, aShape: ReadonlySet<string>, b: Element): boolean {
  if (a.localName !== b.localName) return false;
  if (jaccard(classes(a), classes(b)) < ALIKE) return false;
  return jaccard(aShape, shape(b)) >= ALIKE;
}

const STOP = new Set(['html', 'body', 'head']);

/**
 * The repeating items around `target`, or null when no ancestor (the
 * target included) has `MIN_ITEMS` alike siblings below the body.
 */
export function detectPattern(target: Element, { exclude = [] }: DetectOptions = {}): ItemPattern | null {
  const excluded = (el: Element) => exclude.some((x) => x.contains(el));
  let node: Element | null = target;
  while (node && !STOP.has(node.localName) && !excluded(node)) {
    const parent: Element | null = node.parentElement;
    if (!parent || excluded(parent)) return null;
    const own = shape(node);
    const ref: Element = node;
    const items = Array.from(parent.children).filter((s) => s === ref || alike(ref, own, s));
    if (items.length >= MIN_ITEMS) return { container: parent, items };
    node = parent;
  }
  return null;
}
