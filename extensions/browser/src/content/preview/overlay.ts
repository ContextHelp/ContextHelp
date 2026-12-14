/**
 * The ingest preview (FR-23), drawn by the content script over the page in
 * the form or pending list: what the extraction keeps, outlined with its
 * label, and the blocks it drops, dimmed. The kept root comes from the same
 * readable-page model that builds the posted body, so the outline is what
 * is sent. A pipeline that fetches the page on the server gets a label (the
 * dry run's, S-17, when the worker sent one) and no outline. The worker shows and removes it
 * (`content.preview`, ./serve.ts). The preview sends nothing: it has no
 * service, bus or HTTP client; include anyway goes through its seam, offered
 * only while a pending page capture holds the page (`includable`).
 */
import { createElement, type MouseEvent } from 'react';
import { readableReport, type DroppedBlock } from '../../models/readable-page';
import { mountInShadow, type ShadowMount } from '../../ui/shadow';
import type { Box } from '../card/place';
import { CONTAINED, TOP_Z } from '../layer';
import { buildSelector } from '../picker';
import { refusalText } from '../refusal';
import { ingestLabel } from './label-text';
import { IngestPreview } from './Preview';

/** What the preview shows: the page as the extension extracts it, or the server's dry run. */
export type PreviewSource =
  | {
      kind: 'page';
      /** The pipeline the capture names; absent, the server picks one. */
      pipeline?: string;
      /** The pending capture's `include[]`: blocks already included anyway. */
      include?: readonly string[];
      /**
       * A pending page capture holds the page: dropped blocks offer include
       * anyway. Without it (only the form holds the page) they do not.
       */
      includable?: boolean;
    }
  /** The dry-run label (S-17), built by the worker; nothing is outlined. */
  | { kind: 'server'; label: string };

/**
 * The include-anyway seam: ask the worker to add the block `selector`
 * names to the pending page capture (`capture.page.include`). Only the
 * selector goes: the worker reads the block's markdown from the page
 * itself, appends it to the stored body and the selector to the capture's
 * `include[]`, so the page never supplies the body. Rejecting leaves the
 * block dimmed and says why on it: a named worker refusal's text, else a
 * generic line.
 */
export type IncludeAnyway = (block: { selector: string }) => Promise<void>;

export interface PreviewDeps {
  /** The preview stylesheet, inlined into the shadow root. */
  css: string;
  doc?: Document;
  /** An element's box in page coordinates; the browser's by default. */
  boxOf?: (el: Element) => Box;
  /** Absent: dropped blocks offer no include anyway (nor without `includable`). */
  includeAnyway?: IncludeAnyway;
  /** Whether a click came from the user; the browser's `isTrusted` by default. */
  isTrusted?: (e: Event) => boolean;
}

export interface PreviewController {
  /** The outlined element: the region the posted markdown came from; null when nothing is outlined. */
  readonly kept: Element | null;
  /** Take the preview off the page. */
  remove(): void;
}

let active: PreviewController | null = null;

/** What a block says when its include failed for no named reason. */
const INCLUDE_FAILED = 'Could not include this block. Try again.';

function browserBox(el: Element): Box {
  const r = el.getBoundingClientRect();
  const view = el.ownerDocument.defaultView ?? window;
  return { top: r.top + view.scrollY, left: r.left + view.scrollX, width: r.width, height: r.height };
}

/** Show the preview; one per page, so a new one replaces the last. */
export function showPreview(
  source: PreviewSource,
  { css, doc = document, boxOf = browserBox, includeAnyway, isTrusted = (e) => e.isTrusted }: PreviewDeps,
): PreviewController {
  active?.remove();
  const view = doc.defaultView ?? window;

  const host = doc.createElement('div');
  for (const [k, v] of [
    ['position', 'absolute'],
    ['top', '0'],
    ['left', '0'],
    ['width', '0'],
    ['height', '0'],
    ['pointer-events', 'none'],
    ['z-index', TOP_Z],
  ]) {
    host.style.setProperty(k, v, 'important');
  }
  for (const type of CONTAINED) host.addEventListener(type, (e) => e.stopPropagation());
  doc.documentElement.append(host);
  const mount: ShadowMount = mountInShadow(host, { css });

  let include = source.kind === 'page' ? [...(source.include ?? [])] : [];
  const canInclude = source.kind === 'page' && source.includable === true && includeAnyway !== undefined;
  let kept: Element | null = null;
  let dropped: DroppedBlock[] = [];
  let removed = false;
  /** Blocks whose include is in flight: their control is disabled, a second click sends nothing. */
  const inFlight = new Set<Element>();
  /** Blocks whose last include failed, with why: they say so until tried again. */
  const failed = new Map<Element, string>();

  async function includeBlock(index: number, e: MouseEvent<HTMLButtonElement>) {
    if (!canInclude || !includeAnyway || !isTrusted(e.nativeEvent)) return;
    const block = dropped[index];
    if (!block || inFlight.has(block.element)) return;
    const el = block.element;
    failed.delete(el);
    let selector: string;
    try {
      selector = buildSelector(el);
    } catch (err) {
      // No selector names the block alone: it cannot be stored to include.
      failed.set(el, refusalText(err, INCLUDE_FAILED));
      render();
      return;
    }
    inFlight.add(el);
    render();
    try {
      await includeAnyway({ selector });
      include = [...include, selector];
    } catch (err) {
      failed.set(el, refusalText(err, INCLUDE_FAILED));
    } finally {
      inFlight.delete(el);
    }
    if (!removed) render();
  }

  function render() {
    if (source.kind === 'server') {
      mount.render(createElement(IngestPreview, { label: source.label, kept: null, dropped: [] }));
      return;
    }
    const report = readableReport(doc, { include });
    kept = report.region;
    dropped = report.dropped;
    mount.render(
      createElement(IngestPreview, {
        label: ingestLabel({ pipeline: source.pipeline, strategy: report.via, words: report.words }),
        kept: kept ? boxOf(kept) : null,
        dropped: dropped.map((d) => ({
          reason: d.reason,
          box: boxOf(d.element),
          busy: inFlight.has(d.element),
          failure: failed.get(d.element),
        })),
        onInclude: canInclude ? (i, e) => void includeBlock(i, e) : undefined,
      }),
    );
  }

  const onResize = () => render();
  view.addEventListener('resize', onResize);
  render();

  const controller: PreviewController = {
    get kept() {
      return kept;
    },
    remove() {
      if (removed) return;
      removed = true;
      view.removeEventListener('resize', onResize);
      mount.unmount();
      host.remove();
      if (active === controller) active = null;
    },
  };
  active = controller;
  return controller;
}

/** Take the page's preview off, if one is shown. */
export function hidePreview(): void {
  active?.remove();
}
