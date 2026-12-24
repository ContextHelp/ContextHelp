import { createElement, Fragment } from 'react';
import { mountInShadow, type ShadowMount } from '../../ui/shadow';
import { TOP_Z } from '@ideacrafters/page-tools';
import type { Box } from '../card/place';
import type { Painter } from './serve';
import { indexText, resolveAnchor } from './anchor';
import { Highlights, type HighlightBox } from './Highlights';
import { HoverCard, type HoverCardProps } from './HoverCard';
import type { PaintHighlight, PaintRequest, PaintResult } from './request';

/** A timestamp as a short day ("Nov 3"), with the year when it is not the current one; empty if unreadable. */
export function formatDay(iso: string, locale?: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const opts: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric' };
  if (d.getFullYear() !== now.getFullYear()) opts.year = 'numeric';
  return d.toLocaleDateString(locale, opts);
}

export interface RepaintDeps {
  /** The shared in-page stylesheet, inlined into the layer's shadow root. */
  css: string;
  doc?: Document;
  /** The text position under a viewport point; the browser's caret lookup by default. */
  pointAt?: (x: number, y: number) => { node: Node; offset: number } | null;
  /** A range's line boxes in viewport coordinates. */
  rectsOf?: (range: Range) => Box[];
  /** Whether a pointer move came from the user; `isTrusted` by default. */
  isTrusted?: (e: Event) => boolean;
  formatDate?: (iso: string) => string;
  /** Run `fn` before the next frame; `requestAnimationFrame` by default. */
  schedule?: (fn: () => void) => void;
}

export interface RepaintController extends Painter {
  /** Stop listening and remove everything painted. */
  stop(): void;
}

interface Painted {
  highlight: PaintHighlight;
  range: Range;
}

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

const within = (r: Box, x: number, y: number) => x >= r.left && x <= r.left + r.width && y >= r.top && y <= r.top + r.height;

/**
 * Repaint on revisit, in the content script. Each resolved anchor
 * is drawn as translucent boxes in its stance colour over the range's line
 * boxes, inside a closed shadow root (ADR-092 rule 15): the page's DOM is
 * not changed, no stylesheet, class, attribute or highlight name is added
 * to the document, and nothing the page can read differs by stance. The
 * page can tell that a layer exists. The boxes follow the text on scroll
 * (any scroller), resize and page changes, once per frame. An anchor that
 * does not resolve is reported, never painted.
 *
 * Hovering a highlight (a trusted pointer move) shows a read-only card with
 * stance, note, capture day and previous stance in the same root, taking no
 * pointer; it goes when the pointer leaves the highlight, on Escape, or on
 * unpaint.
 */
export function startRepaint({
  css,
  doc = document,
  pointAt = browserPointAt(doc),
  rectsOf = (range) => Array.from(range.getClientRects(), box),
  isTrusted = (e) => e.isTrusted,
  formatDate = (iso) => formatDay(iso),
  schedule,
}: RepaintDeps): RepaintController {
  const view = doc.defaultView ?? window;
  const nextFrame = schedule ?? ((fn: () => void) => void view.requestAnimationFrame(fn));
  let painted: Painted[] = [];
  let layer: { host: HTMLElement; mount: ShadowMount; observer: MutationObserver | null } | null = null;
  let boxes: HighlightBox[] = [];
  let card: HoverCardProps | null = null;
  let shown: Painted | null = null;
  let pending = false;

  function measure(): HighlightBox[] {
    const out: HighlightBox[] = [];
    for (const { highlight, range } of painted) {
      const slot = highlight.stance ?? 'none';
      for (const r of rectsOf(range)) {
        if (r.width <= 0 || r.height <= 0) continue;
        out.push({ slot, top: r.top + view.scrollY, left: r.left + view.scrollX, width: r.width, height: r.height });
      }
    }
    return out;
  }

  function draw() {
    layer?.mount.render(
      createElement(Fragment, null, createElement(Highlights, { boxes }), card && createElement(HoverCard, card)),
    );
  }

  function reposition() {
    pending = false;
    if (!layer) return;
    boxes = measure();
    draw();
  }

  const onChange = () => {
    if (!layer || pending) return;
    pending = true;
    nextFrame(reposition);
  };

  function openLayer() {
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
    const Observer = (view as Window & { MutationObserver?: typeof MutationObserver }).MutationObserver;
    const observer = Observer ? new Observer(onChange) : null;
    observer?.observe(doc.body ?? doc.documentElement, { childList: true, subtree: true, characterData: true });
    doc.addEventListener('scroll', onChange, { capture: true, passive: true });
    view.addEventListener('resize', onChange, { passive: true });
    layer = { host, mount: mountInShadow(host, { css }), observer };
  }

  function closeLayer() {
    if (!layer) return;
    doc.removeEventListener('scroll', onChange, { capture: true });
    view.removeEventListener('resize', onChange);
    layer.observer?.disconnect();
    layer.mount.unmount();
    layer.host.remove();
    layer = null;
  }

  function hide() {
    shown = null;
    card = null;
    draw();
  }

  function unpaint() {
    painted = [];
    boxes = [];
    card = null;
    shown = null;
    pending = false;
    closeLayer();
  }

  function paint(request: PaintRequest): PaintResult {
    unpaint();
    const index = indexText(doc.body ?? doc.documentElement);
    const missing: string[] = [];
    for (const h of request.highlights) {
      const range = resolveAnchor(index, h.anchor);
      if (range) painted.push({ highlight: h, range });
      else missing.push(h.id);
    }
    if (painted.length > 0) {
      openLayer();
      reposition();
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
    card = {
      highlight: found.item.highlight,
      bounds: found.rect,
      scroll: { x: view.scrollX, y: view.scrollY },
      viewport: { width: view.innerWidth, height: view.innerHeight },
      formatDate,
    };
    draw();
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
