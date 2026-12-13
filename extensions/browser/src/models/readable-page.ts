/**
 * Readable-page model: which part of a page is its content, as markdown.
 *
 * Order: the selector fallback chain (a model-data change when a site
 * renames its markup), then Mozilla Readability over a copy of the
 * document, then a text-density heuristic, then `body`. The chosen region
 * is reported for the ingest preview.
 */
import { Extract, Page } from '@exo/splice';
import { Readability, isProbablyReaderable } from '@mozilla/readability';
import { capMarkdown, htmlToMarkdown } from './markdown';

export class ReadablePage extends Page {
  static route = '(.*)';
  static selector = 'body';

  // One field per tier, read in declared order by `container`. Inside one
  // @Extract chain splice ranks selectors by a static score (attribute and
  // class selectors before tags), which would put `.post-content` ahead of
  // `article`; separate fields keep the order. `body` closes the chain:
  // reaching it means the page has no content container.
  @Extract(['article'], { mode: 'element' })
  article!: HTMLElement | undefined;

  @Extract(['main'], { mode: 'element' })
  main!: HTMLElement | undefined;

  @Extract(['[role="main"]'], { mode: 'element' })
  roleMain!: HTMLElement | undefined;

  @Extract(['.post-content'], { mode: 'element' })
  postContent!: HTMLElement | undefined;

  /** First tier that resolved to an element with text; undefined at `body`. */
  get container(): HTMLElement | undefined {
    return [this.article, this.main, this.roleMain, this.postContent].find(
      (el): el is HTMLElement => el !== undefined && el !== null && hasText(el),
    );
  }
}

export type ReadableVia = 'selector' | 'readability' | 'density' | 'body';

export interface ReadableResult {
  markdown: string;
  truncated: boolean;
  via: ReadableVia;
  /** Region the markdown came from; null when Readability rebuilt it. */
  region: Element | null;
}

const hasText = (el: Element): boolean => (el.textContent ?? '').trim().length > 0;

/** Paragraph-like children count toward their parent's score. */
const PROSE = /^(P|H[1-6]|PRE|BLOCKQUOTE|UL|OL|DL|TABLE)$/;
const CHROME = 'nav, header, footer, aside, form, script, style, noscript';

/** Own text plus prose children, minus link text. */
function densityScore(el: Element): number {
  let text = 0;
  for (const node of Array.from(el.childNodes)) {
    if (node.nodeType === Node.TEXT_NODE) text += (node.textContent ?? '').trim().length;
    else if (node.nodeType === Node.ELEMENT_NODE && PROSE.test((node as Element).tagName)) {
      text += (node.textContent ?? '').trim().length;
    }
  }
  if (text === 0) return 0;
  const total = (el.textContent ?? '').trim().length || 1;
  let links = 0;
  for (const a of Array.from(el.querySelectorAll('a'))) links += (a.textContent ?? '').trim().length;
  return text * Math.max(0, 1 - links / total);
}

/** Densest text block in the document, or null when nothing scores. */
export function densestBlock(doc: Document): HTMLElement | null {
  let best: HTMLElement | null = null;
  let bestScore = 0;
  for (const el of Array.from(doc.querySelectorAll<HTMLElement>('div, section, td, li'))) {
    if (el.closest(CHROME)) continue;
    const score = densityScore(el);
    if (score > bestScore) {
      best = el;
      bestScore = score;
    }
  }
  return best;
}

// Looser than the reader-view defaults (140 chars, score 20): extraction
// wants Readability on short articles too. Pages with no paragraph text
// score 0 and go to the density heuristic.
const READERABLE = { minContentLength: 80, minScore: 10 };

/** Readability over a copy, only when the page has paragraph prose. */
function readabilityHtml(doc: Document): string | undefined {
  if (!isProbablyReaderable(doc, READERABLE)) return undefined;
  const article = new Readability(doc.cloneNode(true) as Document).parse();
  return article?.content && article.textContent?.trim() ? article.content : undefined;
}

function chosen(doc: Document): { html: string; via: ReadableVia; region: Element | null } {
  const page = new ReadablePage({ root: doc });
  try {
    const container = page.container;
    if (container) return { html: container.outerHTML, via: 'selector', region: container };
  } finally {
    page.destroy();
  }
  const readable = readabilityHtml(doc);
  if (readable) return { html: readable, via: 'readability', region: null };
  const dense = densestBlock(doc);
  if (dense) return { html: dense.outerHTML, via: 'density', region: dense };
  return { html: doc.body?.outerHTML ?? '', via: 'body', region: doc.body };
}

/** The page's content as capped markdown. */
export function readablePage(doc: Document = document): ReadableResult {
  const { html, via, region } = chosen(doc);
  const { markdown, truncated } = capMarkdown(htmlToMarkdown(html).trim());
  return { markdown, truncated, via, region };
}
