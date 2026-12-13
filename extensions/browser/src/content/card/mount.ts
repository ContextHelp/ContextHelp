import { createElement } from 'react';
import type { PageCaptureService, SelectionDraft } from '../../services/page-capture';
import { mountInShadow, type ShadowMount } from '../../ui/shadow';
import type { Stance } from '../../ui/stance';
import { quoteAnchor } from '../selection';
import { CaptureCard, type CardSubmit } from './Card';
import type { Box } from './place';

/**
 * Above page content: the largest z-index. A literal with no theme token
 * (stacking against the page, not a design value).
 */
export const TOP_Z = '2147483647';

/** Events that stop at the card's host, so typing in the card never reaches page handlers. */
const CONTAINED = ['keydown', 'keyup', 'keypress', 'mousedown', 'mouseup', 'pointerdown', 'pointerup', 'click', 'input'];

export interface CardDeps {
  /** Stages the card's capture: the one worker service a content script reaches. */
  service: Pick<PageCaptureService, 'stageSelection'>;
  /** The options default a highlight starts with, read when the card opens. */
  stanceDefault: () => Promise<Stance | null>;
  /** The shared stylesheet, inlined into the shadow root. */
  css: string;
  doc?: Document;
  /** A range's bounds and line boxes in viewport coordinates; the browser's by default. */
  rectsOf?: (range: Range) => { bounds: Box; rects: Box[] };
}

export interface CardController {
  /** Open the card for the current selection; false when there is none. */
  open(): Promise<boolean>;
  /** Remove the card and its preview. */
  close(): void;
  /** Stop listening for selection releases and close. */
  stop(): void;
}

const box = (r: DOMRect | DOMRectReadOnly): Box => ({ top: r.top, left: r.left, width: r.width, height: r.height });

function browserRects(range: Range): { bounds: Box; rects: Box[] } {
  return { bounds: box(range.getBoundingClientRect()), rects: Array.from(range.getClientRects(), box) };
}

/** A selection inside a text field or an editable region is editing, not reading. */
function isEditing(node: Node | null): boolean {
  const el = node instanceof Element ? node : node?.parentElement;
  return !!el && (el.closest('input, textarea') !== null || (el as HTMLElement).isContentEditable === true);
}

/**
 * The in-page card, mounted by the content script: on a selection release
 * (mouse or keyboard) it opens a card under the selection in a closed
 * shadow root. The card stages through `service` and sends nothing; stance
 * and note stay inside the root (ADR-092 rule 15).
 */
export function startCard({ service, stanceDefault, css, doc = document, rectsOf = browserRects }: CardDeps): CardController {
  const view = doc.defaultView ?? window;
  let current: { host: HTMLElement; mount: ShadowMount } | null = null;
  let opening = 0;

  function close() {
    if (!current) return;
    current.mount.unmount();
    current.host.remove();
    current = null;
  }

  async function open(): Promise<boolean> {
    const sel = doc.getSelection();
    const text = sel && sel.rangeCount > 0 && !sel.isCollapsed ? sel.toString().trim() : '';
    if (!sel || !text || isEditing(sel.anchorNode)) return false;
    const range = sel.getRangeAt(0).cloneRange();
    const draft: Omit<SelectionDraft, 'stance' | 'note'> = {
      selection: text,
      title: doc.title,
      anchor: quoteAnchor(range),
      hints: [],
    };
    const { bounds, rects } = rectsOf(range);
    const ticket = ++opening;
    const initialStance = await stanceDefault();
    // A newer release won while the default was read.
    if (ticket !== opening) return false;
    close();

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
    current = { host, mount };

    const onCapture = async ({ stance, note }: CardSubmit) => {
      await service.stageSelection({ ...draft, stance, ...(note ? { note } : {}) });
      if (current?.mount === mount) close();
    };
    mount.render(
      createElement(CaptureCard, {
        bounds,
        rects,
        scroll: { x: view.scrollX, y: view.scrollY },
        viewport: { width: view.innerWidth, height: view.innerHeight },
        initialStance,
        onCapture,
        onCancel: close,
      }),
    );
    return true;
  }

  // The selection settles after the release; read it on the next task.
  const onRelease = () => {
    view.setTimeout(() => {
      open().catch(() => undefined);
    }, 0);
  };
  const onKeyUp = (e: KeyboardEvent) => {
    if (e.shiftKey || e.key === 'Shift') onRelease();
  };
  doc.addEventListener('mouseup', onRelease);
  doc.addEventListener('keyup', onKeyUp);

  return {
    open,
    close,
    stop() {
      doc.removeEventListener('mouseup', onRelease);
      doc.removeEventListener('keyup', onKeyUp);
      close();
    },
  };
}
