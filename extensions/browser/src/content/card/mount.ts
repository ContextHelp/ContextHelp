import { createElement } from 'react';
import { boundedDate } from '../../models/captured-at';
import { MAX_ANCHOR_EXACT_BYTES, MAX_TITLE_CHARS, utf8Bytes } from '../../models/selection-draft';
import type { PageCaptureService, SelectionDefaults, SelectionDraft } from '../../services/page-capture';
import { mountInShadow, type ShadowMount } from '../../ui/shadow';
import { StanceStyleProvider } from '../../ui/composites/StancePicker';
import { CONTAINED, TOP_Z } from '../layer';
import { quoteAnchor } from '../selection';
import type { CaptureMode } from '../mode/mode';
import { CaptureCard, type CardSubmit } from './Card';
import type { Box } from './place';

export interface CardDeps {
  /**
   * The one worker service a content script reaches: what the card opens
   * with, asked each time it opens, and the staging of its capture.
   */
  service: Pick<PageCaptureService, 'defaults' | 'stageSelection'>;
  /** The shared stylesheet, inlined into the shadow root. */
  css: string;
  doc?: Document;
  /** A range's bounds and line boxes in viewport coordinates; the browser's by default. */
  rectsOf?: (range: Range) => { bounds: Box; rects: Box[] };
  /**
   * Whether a selection release came from the user; the browser's
   * `isTrusted` by default. A page script can select text and dispatch a
   * release, never a trusted one.
   */
  isTrusted?: (e: Event) => boolean;
  /**
   * Capture mode: the card's capture turns it on, and while it is on
   * a selection release is its gesture, not the card's.
   */
  mode?: Pick<CaptureMode, 'active' | 'start' | 'release'>;
  /** Milliseconds on a monotonic clock; `performance.now` by default. */
  now?: () => number;
  /** The wall clock, in ms, "captured before" is told against; `Date.now` by default. */
  today?: () => number;
  /**
   * Whether the extension that started this card is still there; false
   * once it reloaded or went (its runtime id is gone). By default the
   * browser's answer.
   */
  alive?: () => boolean;
}

/**
 * A card opened by a selection release appears under the pointer; for
 * this long its Capture does nothing, so the second click of a
 * double-click (or a click a page lures right after a selection) cannot
 * land on it. A card the worker asked for (a gesture) is armed at once.
 */
export const CARD_ARM_MS = 500;

export interface CardController {
  /**
   * Open the card for the current selection; false when there is none or
   * the worker refuses the page (its defaults answer with the refusal).
   * With the worker's `gesture` (a command or menu click), the card claims
   * it through its defaults, takes focus and captures on Enter at once; a
   * gesture the worker no longer holds opens nothing.
   */
  open(request?: { gesture?: string }): Promise<boolean>;
  /** Remove the card and its preview. */
  close(): void;
  /** Stop listening for selection releases and close. */
  stop(): void;
}

const box = (r: DOMRect | DOMRectReadOnly): Box => ({ top: r.top, left: r.left, width: r.width, height: r.height });

/**
 * Each rect grown to a line of `lineHeight`, centred on its glyph box: the
 * preview is one band over the whole line, as the design draws it. A rect
 * already as tall, or no known line height (`normal`), is left as it is.
 */
export function lineBoxes(rects: Box[], lineHeight: number): Box[] {
  return rects.map((r) =>
    Number.isFinite(lineHeight) && lineHeight > r.height
      ? { ...r, top: r.top - (lineHeight - r.height) / 2, height: lineHeight }
      : r,
  );
}

const sameBox = (a: Box, b: Box) =>
  Math.abs(a.top - b.top) < 0.5 && Math.abs(a.left - b.left) < 0.5 && Math.abs(a.width - b.width) < 0.5 && Math.abs(a.height - b.height) < 0.5;

/**
 * The range's bounds and line boxes, each line grown to the line height of
 * the text on it (a paragraph's and a heading's differ). A box no text of
 * the range draws (an element the range holds whole) is left as it is.
 */
export function selectionRects(range: Range): { bounds: Box; rects: Box[] } {
  const doc = range.startContainer.ownerDocument ?? document;
  const view = doc.defaultView;
  // Each text node the range touches: its boxes within the range, and its element's line height.
  const runs: { rects: Box[]; lineHeight: number }[] = [];
  const root = range.commonAncestorContainer;
  const walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n: Node | null = root.nodeType === Node.TEXT_NODE ? root : walker.nextNode(); n; n = walker.nextNode()) {
    if (!range.intersectsNode(n)) continue;
    const part = doc.createRange();
    part.selectNodeContents(n);
    if (n === range.startContainer) part.setStart(n, range.startOffset);
    if (n === range.endContainer) part.setEnd(n, range.endOffset);
    const el = n.parentElement;
    const lineHeight = el && view ? parseFloat(view.getComputedStyle(el).lineHeight) : Number.NaN;
    runs.push({ rects: Array.from(part.getClientRects(), box), lineHeight });
    if (n === root) break;
  }
  return {
    bounds: box(range.getBoundingClientRect()),
    rects: Array.from(range.getClientRects(), box).map((r) => {
      const run = runs.find((t) => t.rects.some((x) => sameBox(x, r)));
      return run ? lineBoxes([r], run.lineHeight)[0] : r;
    }),
  };
}

/**
 * While the preview shows, the page paints no selection of its own: its
 * grey (an unfocused selection) would show around the preview band.
 */
const HIDE_SELECTION_CSS = '::selection{background-color:transparent!important}';
/** Marks that stylesheet as the card's, so a card started later can find one an earlier load left. */
const HIDE_SELECTION_MARK = 'data-ctxt-card-selection';

/** Only the part of the extension API the card reads; absent outside an extension. */
declare const chrome: { runtime?: { id?: string } } | undefined;

/** Whether this content script's extension is still loaded: a reload leaves the old script without a runtime id. */
const extensionAlive = (): boolean => typeof chrome === 'undefined' || chrome.runtime?.id !== undefined;

/** A selection inside a text field or an editable region is editing, not reading. */
function isEditing(node: Node | null): boolean {
  const el = node instanceof Element ? node : node?.parentElement;
  return !!el && (el.closest('input, textarea') !== null || (el as HTMLElement).isContentEditable === true);
}

/** Longest profile name shown, as the settings bound it. */
const MAX_PROFILE_CHARS = 128;

/** A profile name to show: text within the settings' bounds, no control character; else none. */
function shownProfile(v: unknown): string {
  return typeof v === 'string' && v.length <= MAX_PROFILE_CHARS && !/[\u0000-\u001f\u007f]/.test(v) ? v.trim() : '';
}

/** A captured-before date to show: bounded text a `Date` reads, from 2000 to 5 minutes past `now`; else none. */
export function shownDate(v: unknown, now: number): string | undefined {
  return boundedDate(v, now) === null ? undefined : (v as string);
}

/** The page title, cut to the worker's limit: a long title never costs the capture. */
const titleOf = (doc: Document): string => Array.from(doc.title).slice(0, MAX_TITLE_CHARS).join('');

/** The selection as a draft to stage, with its range; null when there is none or it is in an editable field. */
export function readSelection(doc: Document): { range: Range; draft: Omit<SelectionDraft, 'stance' | 'note'> } | null {
  const sel = doc.getSelection();
  const text = sel && sel.rangeCount > 0 && !sel.isCollapsed ? sel.toString().trim() : '';
  if (!sel || !text || isEditing(sel.anchorNode)) return null;
  const range = sel.getRangeAt(0).cloneRange();
  // An anchor past the worker's limit is left out: the quote is still captured.
  const anchor = quoteAnchor(range);
  return {
    range,
    draft: {
      selection: text,
      title: titleOf(doc),
      ...(utf8Bytes(anchor.exact) <= MAX_ANCHOR_EXACT_BYTES ? { anchor } : {}),
    },
  };
}

/**
 * The in-page card, mounted by the content script: on a trusted selection
 * release (mouse or keyboard), or when the worker asks (`open`), it opens a
 * card under the selection in a closed shadow root. It reads no storage: the
 * worker answers its defaults. It stages through `service` and sends
 * nothing. Page styles do not reach the card and the page cannot query its
 * DOM; page listeners in the capture phase still see its input events (see
 * `CONTAINED`). A page the worker refuses gets no card.
 */
export function startCard({
  service,
  css,
  doc = document,
  rectsOf = selectionRects,
  isTrusted = (e) => e.isTrusted,
  mode,
  now = () => performance.now(),
  today = () => Date.now(),
  alive = extensionAlive,
}: CardDeps): CardController {
  const view = doc.defaultView ?? window;
  // A card of an earlier load (the extension reloaded with a card open) left its stylesheet: it goes.
  for (const left of Array.from(doc.querySelectorAll(`style[${HIDE_SELECTION_MARK}]`))) left.remove();
  let current: { host: HTMLElement; mount: ShadowMount; back: HTMLElement | null; added: boolean } | null = null;
  let opening = 0;
  let hiding: HTMLStyleElement | null = null;

  /** The page's own selection paint off (while a preview shows) or back on. */
  function hideSelection(on: boolean) {
    if (!on) {
      hiding?.remove();
      hiding = null;
    } else if (!hiding) {
      hiding = doc.createElement('style');
      hiding.setAttribute(HIDE_SELECTION_MARK, '');
      hiding.textContent = HIDE_SELECTION_CSS;
      (doc.head ?? doc.documentElement).append(hiding);
    }
  }

  /**
   * Remove the card. Closed by the user (Close, Cancel, Done, Esc), a card
   * that took focus (a gesture's) gives it back where it was, if focus is
   * still in the card. Replaced by a new card or closed by capture mode's
   * next selection (`refocus` false), it moves no focus.
   */
  function close({ refocus = true }: { refocus?: boolean } = {}) {
    if (!current) return;
    const { host, back } = current;
    const focused = doc.activeElement === host;
    current.mount.unmount();
    host.remove();
    current = null;
    hideSelection(false);
    if (refocus && focused && back?.isConnected) back.focus({ preventScroll: true });
  }

  async function open({ gesture }: { gesture?: string } = {}): Promise<boolean> {
    const read = readSelection(doc);
    if (!read) return false;
    const { range, draft } = read;
    const { bounds, rects } = rectsOf(range);
    const ticket = ++opening;
    let defaults: SelectionDefaults;
    try {
      defaults = await service.defaults(gesture === undefined ? {} : { gesture });
    } catch {
      // A refused page, a gesture the worker gave up on, or no worker: no
      // card, nothing to stage with.
      return false;
    }
    // A newer release won while the defaults were read.
    if (ticket !== opening) return false;
    // A gesture's card takes focus; where it was, to give back on close
    // (over a card holding focus, where that card had it).
    const back =
      gesture === undefined
        ? null
        : current && doc.activeElement === current.host
          ? current.back
          : doc.activeElement instanceof HTMLElement
            ? doc.activeElement
            : null;
    close({ refocus: false });

    const host = doc.createElement('div');
    for (const [k, v] of [
      ['position', 'absolute'],
      ['top', '0'],
      ['left', '0'],
      ['width', '0'],
      ['height', '0'],
      ['z-index', TOP_Z],
    ]) {
      host.style.setProperty(k, v, 'important');
    }
    for (const type of CONTAINED) host.addEventListener(type, (e) => e.stopPropagation());
    doc.documentElement.append(host);
    const mount = mountInShadow(host, { css });
    const card = { host, mount, back, added: false };
    current = card;
    hideSelection(true);
    const shownAt = now();
    const armed = () => gesture !== undefined || now() - shownAt >= CARD_ARM_MS;

    // The stance style the card and the bar it opens draw in (the provider reads one not offered as swatch).
    const { stanceStyle } = defaults;
    // The card stays to say the selection was added; Done, Close or Esc closes it.
    const onCapture = async ({ stance, note }: CardSubmit) => {
      const { captureId } = await service.stageSelection({ ...draft, stance, ...(note ? { note } : {}) });
      // From the first capture on the page, capture mode stays on for the next ones.
      mode?.start({ captureId, range, stance, stanceStyle });
      // The card now says it was added: capture mode's next selection may close it.
      card.added = true;
      // Its preview is gone (capture mode marks the passage); a newer card keeps its own.
      if (current === card) hideSelection(false);
    };
    const wall = today();
    const capturedAt = shownDate(defaults.capturedAt, wall);
    mount.render(
      createElement(StanceStyleProvider, { value: stanceStyle }, createElement(CaptureCard, {
        bounds,
        rects,
        scroll: { x: view.scrollX, y: view.scrollY },
        viewport: { width: view.innerWidth, height: view.innerHeight },
        initialStance: defaults.stance,
        owner: defaults.owner === true,
        profile: shownProfile(defaults.profile),
        ...(capturedAt ? { capturedAt } : {}),
        today: wall,
        requested: gesture !== undefined,
        armed,
        onCapture,
        onCancel: () => close(),
        trusted: isTrusted,
      })),
    );
    return true;
  }

  // The selection settles after the release; read it on the next task. A
  // release the browser did not see from the user opens nothing.
  const onRelease = (e: Event) => {
    if (!isTrusted(e)) return;
    // The extension reloaded or went: this script's card, its stylesheet and its listeners go.
    if (!alive()) return controller.stop();
    view.setTimeout(() => {
      if (mode?.active) {
        // Capture mode takes the selection. An added card has said its
        // piece and goes; any other card (a note half typed) stays.
        if (current?.added) close({ refocus: false });
        mode.release().catch(() => undefined);
      } else {
        open().catch(() => undefined);
      }
    }, 0);
  };
  const onKeyUp = (e: KeyboardEvent) => {
    if (e.shiftKey || e.key === 'Shift') onRelease(e);
  };
  doc.addEventListener('mouseup', onRelease);
  doc.addEventListener('keyup', onKeyUp);

  const controller: CardController = {
    open,
    close: () => close(),
    stop() {
      doc.removeEventListener('mouseup', onRelease);
      doc.removeEventListener('keyup', onKeyUp);
      close();
    },
  };
  return controller;
}
