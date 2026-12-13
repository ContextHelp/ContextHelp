/** extract(kind): the content script's answer for each capture kind. */
import { normalizeUrl } from '../url/normalize';
import { readablePage } from '../models/readable-page';
import { startPicker } from './picker';
import type { ExtractKind, ExtractResult } from './protocol';
import { nearestHeading, quoteAnchor, selectionRange, selectionText } from './selection';

export interface PageLocation {
  href: string;
}

export async function extract(kind: ExtractKind, loc: PageLocation = location): Promise<ExtractResult> {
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
      const { selector, markdown, truncated } = await startPicker();
      return { ...base, selector, content: markdown, truncated };
    }
    default:
      throw new Error(`unknown extract kind: ${String(kind)}`);
  }
}
