/** extract(kind): the content script's answer for each capture kind. */
import { normalizeUrl } from '../url/normalize';
import { droppedBlockMarkdown, readablePage } from '../models/readable-page';
import { elementMarkdown, startPicker } from './picker';
import { pickStaged } from './pick/session';
import type { ExtractKind, ExtractResult } from './protocol';
import { nearestHeading, quoteAnchor, selectionRange, selectionText } from './selection';

export interface PageLocation {
  href: string;
}

/** The selector names no element, several, or is not a selector. Matched by name. */
export class ElementNotFound extends Error {
  override readonly name = 'ElementNotFound';
  constructor() {
    super('This element is no longer on the page.');
  }
}

/** The one element `selector` names, else `ElementNotFound`. */
function elementBy(selector: string): Element {
  let hits: NodeListOf<Element>;
  try {
    hits = document.querySelectorAll(selector);
  } catch {
    throw new ElementNotFound();
  }
  if (hits.length !== 1) throw new ElementNotFound();
  return hits[0];
}

export interface ExtractOptions {
  /** Element only: read this element instead of starting the picker. */
  selector?: string;
  /**
   * Element with `selector` only: the element must be a block the readable
   * page drops, and the answer is the markdown including it adds (include
   * anyway); any other element is `ElementNotFound`.
   */
  dropped?: boolean;
  /**
   * Element without `selector`: a pick for the side panel's list. The
   * staged selectors are drawn numbered with the picker bar, and the answer
   * carries the element's label.
   */
  staged?: readonly string[];
  /** With `staged`: the in-page stylesheet for the bar. */
  css?: string;
}

export async function extract(kind: ExtractKind, loc: PageLocation = location, opts: ExtractOptions = {}): Promise<ExtractResult> {
  const base = { kind, url: normalizeUrl(loc.href), title: document.title };
  switch (kind) {
    case 'page': {
      const { markdown, truncated } = readablePage(document);
      return { ...base, content: markdown, truncated };
    }
    case 'selection': {
      const selection = selectionText();
      const range = selectionRange();
      const heading = nearestHeading(range);
      return { ...base, selection, ...(heading ? { heading } : {}), anchor: quoteAnchor(range) };
    }
    case 'element': {
      if (opts.selector !== undefined && opts.dropped) {
        const block = droppedBlockMarkdown(document, elementBy(opts.selector));
        if (!block) throw new ElementNotFound();
        return { ...base, selector: opts.selector, content: block.markdown, truncated: block.truncated };
      }
      if (opts.selector !== undefined) {
        const { markdown, truncated } = elementMarkdown(elementBy(opts.selector));
        return { ...base, selector: opts.selector, content: markdown, truncated };
      }
      if (opts.staged !== undefined) {
        const { selector, label, markdown, truncated, stagedIndex } = await pickStaged({ staged: opts.staged, css: opts.css ?? '' });
        return { ...base, selector, label, content: markdown, truncated, ...(stagedIndex !== undefined ? { stagedIndex } : {}) };
      }
      const { selector, markdown, truncated } = await startPicker();
      return { ...base, selector, content: markdown, truncated };
    }
    default:
      throw new Error(`unknown extract kind: ${String(kind)}`);
  }
}
