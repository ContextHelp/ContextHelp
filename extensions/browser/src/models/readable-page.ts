/**
 * Readable-page model: which part of a page is its content, as markdown.
 *
 * Order: the selector fallback chain (a model-data change when a site
 * renames its markup), then Mozilla Readability over a copy of the
 * document, then a text-density heuristic, then `body`. The chosen region
 * and the blocks left out of it are reported for the ingest preview
 * (FR-23): the preview outlines exactly the region whose markdown is posted.
 */
import { Extract, Page } from '@exo/splice';
import { Readability, isProbablyReaderable } from '@mozilla/readability';
import { capMarkdown, htmlToMarkdown, isDroppedElement } from './markdown';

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

export interface ReadableOptions {
  /**
   * Selectors of blocks the user chose to include anyway (a pending page
   * capture's `include[]`). Each one that matches exactly one element adds
   * that element's markdown after the region's, in page order; one
   * that matches nothing, several elements, or does not parse adds nothing
   * (the page changed since).
   */
  include?: readonly string[];
}

/** The one element `selector` matches in `doc`, else null. */
function only(doc: Document, selector: string): Element | null {
  try {
    const hits = doc.querySelectorAll(selector);
    return hits.length === 1 ? hits[0] : null;
  } catch {
    return null;
  }
}

/**
 * A block's own markdown: its content, so a block whose tag the conversion
 * drops (an `aside`, a `nav`) still yields its text once included.
 */
const blockMarkdown = (el: Element): string => htmlToMarkdown(el.innerHTML).trim();

interface Body {
  chosen: ReturnType<typeof chosen>;
  included: Element[];
  markdown: string;
  truncated: boolean;
}

function body(doc: Document, options: ReadableOptions): Body {
  const picked = chosen(doc);
  const included: Element[] = [];
  for (const selector of options.include ?? []) {
    const el = only(doc, selector);
    if (el && !included.includes(el)) included.push(el);
  }
  included.sort((a, b) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
  const parts = [htmlToMarkdown(picked.html).trim(), ...included.map(blockMarkdown)].filter((p) => p.length > 0);
  return { chosen: picked, included, ...capMarkdown(parts.join('\n\n')) };
}

/** The page's content as capped markdown, with any blocks included anyway. */
export function readablePage(doc: Document = document, options: ReadableOptions = {}): ReadableResult {
  const { chosen: picked, markdown, truncated } = body(doc, options);
  return { markdown, truncated, via: picked.via, region: picked.region };
}

/** Why a block on the page is not in the posted markdown. */
export type DropReason = 'nav' | 'aside' | 'related' | 'ad' | 'signup';

export interface DroppedBlock {
  element: Element;
  reason: DropReason;
}

export interface ReadableReport extends ReadableResult {
  /** Words in the posted markdown, as the label shows them. */
  words: number;
  /**
   * Blocks the markdown leaves out, outermost only, in page order. Empty
   * when Readability rebuilt the region: what it kept is not a page element.
   */
  dropped: DroppedBlock[];
}

/** Class or id tokens, lower case. */
function tokens(el: Element): string[] {
  return `${el.id} ${typeof el.className === 'string' ? el.className : ''}`.toLowerCase().split(/\s+/).filter(Boolean);
}

const SIGNUP = /newsletter|signup|sign-up|subscribe/;
const AD = /^(ad|ads|advert|advertisement|advertising|sponsor|sponsored)([-_].*)?$|[-_](ad|ads)$/;
const RELATED = /related|recommend|read-next|more-stories/;

/** The most specific reason a block is page chrome, or null. */
function reasonOf(el: Element): DropReason | null {
  const t = tokens(el);
  if (t.some((x) => SIGNUP.test(x)) || (el.localName === 'form' && el.querySelector('input[type="email"]'))) {
    return 'signup';
  }
  if (t.some((x) => AD.test(x)) || /advertisement/i.test(el.getAttribute('aria-label') ?? '')) return 'ad';
  if (t.some((x) => RELATED.test(x))) return 'related';
  const role = el.getAttribute('role');
  if (el.localName === 'aside' || role === 'complementary') return 'aside';
  if (el.localName === 'nav' || role === 'navigation') return 'nav';
  return null;
}

/** Whether `el`, inside the kept root, is left out of its markdown. */
function droppedWithin(el: Element, root: Element): boolean {
  for (let n: Element | null = el; n && n !== root; n = n.parentElement) {
    if (isDroppedElement(n)) return true;
  }
  return false;
}

function droppedBlocks(doc: Document, root: Element, included: Element[]): DroppedBlock[] {
  const out: DroppedBlock[] = [];
  for (const el of Array.from(doc.body?.querySelectorAll('*') ?? [])) {
    if (el.contains(root) || out.some((d) => d.element.contains(el))) continue;
    const reason = reasonOf(el);
    if (!reason || !hasText(el)) continue;
    if (root.contains(el) && !droppedWithin(el, root)) continue;
    if (included.includes(el)) continue;
    out.push({ element: el, reason });
  }
  return out;
}

/** Words in markdown: tokens holding a letter or a digit. */
export function countWords(markdown: string): number {
  return markdown.split(/\s+/).filter((t) => /[\p{L}\p{N}]/u.test(t)).length;
}

/**
 * The page's content with what the preview needs: the kept root (the
 * region the markdown came from), the blocks left out with a reason, and
 * the word count of the posted markdown.
 */
export function readableReport(doc: Document = document, options: ReadableOptions = {}): ReadableReport {
  const { chosen: picked, included, markdown, truncated } = body(doc, options);
  const dropped = picked.region ? droppedBlocks(doc, picked.region, included) : [];
  return { markdown, truncated, via: picked.via, region: picked.region, words: countWords(markdown), dropped };
}

/**
 * Include anyway's block (FR-23): the markdown `el` adds to the body when
 * included, capped, if `el` is a block the readable page drops (not one
 * already included); else null. Appended to the posted markdown after a
 * blank line, it is what `readablePage` with the block in `include` posts.
 */
export function droppedBlockMarkdown(doc: Document, el: Element): { markdown: string; truncated: boolean } | null {
  const { chosen: picked } = body(doc, {});
  if (!picked.region || !droppedBlocks(doc, picked.region, []).some((d) => d.element === el)) return null;
  return capMarkdown(blockMarkdown(el));
}
