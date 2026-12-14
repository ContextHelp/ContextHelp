import { createElement } from 'react';
import { mountInShadow, type ShadowMount } from '../../ui/shadow';
import { STANCES, type Stance } from '../../ui/stance';
import { TOP_Z } from '../layer';
import type { Box } from '../card/place';
import type { Painter } from './serve';
import { indexText, resolveAnchor } from './anchor';
import { HoverCard } from './HoverCard';
import type { PaintHighlight, PaintRequest, PaintResult } from './request';

/** A stance, or `none` for a highlight without one (unset, or a viewer's). */
export type StanceSlot = Stance | 'none';

/** The stance colours per scheme: every slot in light, the slots the dark scheme overrides. */
export interface StanceColors {
  light: Record<StanceSlot, string>;
  dark: Partial<Record<StanceSlot, string>>;
}

const SLOTS: readonly StanceSlot[] = [...STANCES, 'none'];

/**
 * How much of the stance colour a highlight's background takes, the rest
 * transparent, so page text stays readable on light and dark pages. The
 * in-page card previews a selection at the same strength (`opacity-40`).
 */
export const HIGHLIGHT_STRENGTH = '40%';

const DARK = '@media (prefers-color-scheme: dark)';
/** Where the tokens' dark-scheme block starts, minified or not. */
const DARK_BLOCK = /@media\s*\(\s*prefers-color-scheme\s*:\s*dark\s*\)/;

/** The `--stance-*` values in a block of tokens text. */
function stanceValues(css: string): Partial<Record<StanceSlot, string>> {
  const out: Partial<Record<StanceSlot, string>> = {};
  for (const slot of SLOTS) {
    const m = new RegExp(`--stance-${slot}\\s*:\\s*([^;}]+)`).exec(css);
    if (m) out[slot] = m[1].trim();
  }
  return out;
}

/**
 * The stance colours from the theme tokens' text (tokens.css): each
 * `--stance-*` value before the dark-scheme block, and the ones that block
 * overrides. Highlights live in the page's document, outside every shadow
 * root, so the tokens do not reach them as custom properties.
 */
export function stanceColors(tokensCss: string): StanceColors {
  const split = tokensCss.search(DARK_BLOCK);
  const light = stanceValues(split < 0 ? tokensCss : tokensCss.slice(0, split));
  for (const slot of SLOTS) if (!light[slot]) throw new Error(`repaint: no --stance-${slot} token`);
  return { light: light as Record<StanceSlot, string>, dark: split < 0 ? {} : stanceValues(tokensCss.slice(split)) };
}

const rule = (name: string, color: string) =>
  `::highlight(${name}){background-color:color-mix(in srgb, ${color} ${HIGHLIGHT_STRENGTH}, transparent)}`;

/** The stylesheet for the highlight names in use: background only, the page's text colour kept; dark where the tokens are. */
export function highlightCss(names: Partial<Record<StanceSlot, string>>, colors: StanceColors): string {
  const used = Object.entries(names) as [StanceSlot, string][];
  const light = used.map(([slot, name]) => rule(name, colors.light[slot]));
  const dark = used.flatMap(([slot, name]) => (colors.dark[slot] ? [rule(name, colors.dark[slot])] : []));
  return [...light, ...(dark.length ? [`${DARK}{${dark.join('')}}`] : [])].join('\n');
}

/** A timestamp as a short day ("Nov 3"), with the year when it is not the current one; empty if unreadable. */
export function formatDay(iso: string, locale?: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const opts: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric' };
  if (d.getFullYear() !== now.getFullYear()) opts.year = 'numeric';
  return d.toLocaleDateString(locale, opts);
}

/** The document's highlight registry (`CSS.highlights`), as far as repaint uses it. */
export interface HighlightRegistry {
  set(name: string, highlight: never): unknown;
  delete(name: string): unknown;
}

export interface RepaintDeps {
  /** The shared in-page stylesheet, inlined into the hover card's shadow root. */
  css: string;
  colors: StanceColors;
  doc?: Document;
  /** `CSS.highlights` by default; null where the Highlight API is missing. */
  highlights?: HighlightRegistry | null;
  /** `new Highlight(...ranges)` by default. */
  makeHighlight?: (ranges: Range[]) => unknown;
  /** The text position under a viewport point; the browser's caret lookup by default. */
  pointAt?: (x: number, y: number) => { node: Node; offset: number } | null;
  /** A range's line boxes in viewport coordinates. */
  rectsOf?: (range: Range) => Box[];
  /** Whether a pointer move came from the user; `isTrusted` by default. */
  isTrusted?: (e: Event) => boolean;
  formatDate?: (iso: string) => string;
  /** A random name part (hex). */
  random?: () => string;
}

export interface RepaintController extends Painter {
  /** Stop listening and remove everything painted. */
  stop(): void;
}

interface Painted {
  highlight: PaintHighlight;
  range: Range;
}

type Glob = {
  CSS?: { highlights?: HighlightRegistry };
  Highlight?: new (...ranges: Range[]) => unknown;
};

function browserPointAt(doc: Document) {
  const d = doc as Document & {
    caretPositionFromPoint?: (x: number, y: number) => { offsetNode: Node; offset: number } | null;
    caretRangeFromPoint?: (x: number, y: number) => Range | null;
  };
  return (x: number, y: number) => {
    const p = d.caretPositionFromPoint?.(x, y);
    if (p) return { node: p.offsetNode, offset: p.offset };
    const r = d.caretRangeFromPoint?.(x, y);
    return r ? { node: r.startContainer, offset: r.startOffset } : null;
  };
}

const box = (r: DOMRect | DOMRectReadOnly): Box => ({ top: r.top, left: r.left, width: r.width, height: r.height });

const randomHex = () => Array.from(crypto.getRandomValues(new Uint8Array(6)), (b) => b.toString(16).padStart(2, '0')).join('');

const within = (r: Box, x: number, y: number) => x >= r.left && x <= r.left + r.width && y >= r.top && y <= r.top + r.height;

/**
 * Repaint on revisit (FR-21), in the content script. Each resolved anchor
 * is painted with the CSS Custom Highlight API (ADR-092 rule 15): one
 * highlight per stance, under a random name that does not tell the stance,
 * styled by a stylesheet added to the document. The page's DOM is not
 * changed, and no stance or note goes into page-readable markup; the
 * colours in that stylesheet are page-readable (accepted residual risk, see
 * the ADR). An anchor that does not resolve is reported, never painted.
 *
 * Hovering a highlight (a trusted pointer move) shows a read-only card with
 * stance, note, capture day and previous stance, in a closed shadow root
 * that takes no pointer; it goes when the pointer leaves the highlight, on
 * Escape, or on unpaint.
 */
export function startRepaint({
  css,
  colors,
  doc = document,
  highlights = (globalThis as Glob).CSS?.highlights ?? null,
  makeHighlight = (ranges) => new (globalThis as Glob).Highlight!(...ranges),
  pointAt = browserPointAt(doc),
  rectsOf = (range) => Array.from(range.getClientRects(), box),
  isTrusted = (e) => e.isTrusted,
  formatDate = (iso) => formatDay(iso),
  random = randomHex,
}: RepaintDeps): RepaintController {
  const view = doc.defaultView ?? window;
  // Fixed per page for this script's life: a name tells nothing on its own.
  const names = Object.fromEntries(SLOTS.map((s) => [s, `x${random()}`])) as Record<StanceSlot, string>;
  let painted: Painted[] = [];
  let sheet: HTMLStyleElement | null = null;
  let hover: { host: HTMLElement; mount: ShadowMount } | null = null;
  let shown: Painted | null = null;

  function hide() {
    shown = null;
    hover?.mount.render(null);
  }

  function closeHover() {
    shown = null;
    if (!hover) return;
    hover.mount.unmount();
    hover.host.remove();
    hover = null;
  }

  function hoverMount() {
    if (hover) return hover;
    const host = doc.createElement('div');
    for (const [k, v] of [
      ['position', 'absolute'],
      ['top', '0'],
      ['left', '0'],
      ['width', '0'],
      ['height', '0'],
      ['z-index', TOP_Z],
      ['pointer-events', 'none'],
    ]) {
      host.style.setProperty(k, v, 'important');
    }
    doc.documentElement.append(host);
    hover = { host, mount: mountInShadow(host, { css }) };
    return hover;
  }

  function unpaint() {
    for (const slot of SLOTS) highlights?.delete(names[slot]);
    painted = [];
    sheet?.remove();
    sheet = null;
    closeHover();
  }

  function paint(request: PaintRequest): PaintResult {
    if (!highlights) throw new Error('repaint: the Highlight API is not supported here');
    unpaint();
    const index = indexText(doc.body ?? doc.documentElement);
    const groups = new Map<StanceSlot, Range[]>();
    const missing: string[] = [];
    for (const h of request.highlights) {
      const range = resolveAnchor(index, h.anchor);
      if (!range) {
        missing.push(h.id);
        continue;
      }
      const slot = h.stance ?? 'none';
      groups.set(slot, [...(groups.get(slot) ?? []), range]);
      painted.push({ highlight: h, range });
    }
    for (const [slot, ranges] of groups) highlights.set(names[slot], makeHighlight(ranges) as never);
    if (groups.size > 0) {
      sheet = doc.createElement('style');
      sheet.textContent = highlightCss(Object.fromEntries([...groups.keys()].map((s) => [s, names[s]])), colors);
      (doc.head ?? doc.documentElement).append(sheet);
    }
    return { painted: painted.map((p) => p.highlight.id), missing };
  }

  function hit(x: number, y: number): { item: Painted; rect: Box } | null {
    const at = pointAt(x, y);
    if (!at) return null;
    for (const item of painted) {
      let inside = false;
      try {
        inside = item.range.isPointInRange(at.node, at.offset);
      } catch {
        // A node from another document: not this highlight.
      }
      if (!inside) continue;
      const rect = rectsOf(item.range).find((r) => within(r, x, y));
      if (rect) return { item, rect };
    }
    return null;
  }

  const onMove = (e: MouseEvent) => {
    if (painted.length === 0 || !isTrusted(e)) return;
    const found = hit(e.clientX, e.clientY);
    if (!found) {
      if (shown) hide();
      return;
    }
    if (found.item === shown) return;
    shown = found.item;
    hoverMount().mount.render(
      createElement(HoverCard, {
        highlight: found.item.highlight,
        bounds: found.rect,
        scroll: { x: view.scrollX, y: view.scrollY },
        viewport: { width: view.innerWidth, height: view.innerHeight },
        formatDate,
      }),
    );
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Escape' && shown) hide();
  };
  doc.addEventListener('mousemove', onMove, { passive: true });
  doc.addEventListener('keydown', onKey);

  return {
    paint,
    unpaint,
    stop() {
      doc.removeEventListener('mousemove', onMove);
      doc.removeEventListener('keydown', onKey);
      unpaint();
    },
  };
}
