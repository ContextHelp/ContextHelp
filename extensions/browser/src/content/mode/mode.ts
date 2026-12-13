import { createElement } from 'react';
import type { PageCaptureService } from '../../services/page-capture';
import type { Stance } from '../../ui/stance';
import { mountInShadow, type ShadowMount } from '../../ui/shadow';
import { refusalText } from '../card/Card';
import { CONTAINED, readSelection } from '../card/mount';
import { TOP_Z } from '../layer';
import { PickerCancelled, startPicker } from '../picker';
import { createMarks, type Marks } from './marks';
import { Toolbar } from './Toolbar';

/**
 * Where the toolbar floats: this far from the viewport's bottom edge,
 * centred. A literal with no theme token (placement against the page).
 */
export const TOOLBAR_OFFSET = '16px';

export interface CaptureModeDeps {
  /** The one worker service a content script reaches; capture mode stages through it and nothing else. */
  service: Pick<PageCaptureService, 'stageSelection' | 'stageElement' | 'stagePage' | 'stageNote'>;
  /** The shared stylesheet, inlined into the shadow root. */
  css: string;
  doc?: Document;
  /** Whether an event came from the user; the browser's `isTrusted` by default. */
  isTrusted?: (e: Event) => boolean;
  /** The pending passages painted on the page; the CSS Custom Highlight API by default. */
  marks?: Marks;
  /** The element picker (FR-3); `startPicker` by default. */
  pick?: typeof startPicker;
}

export interface CaptureMode {
  /** On: the toolbar shows and a selection release stages a capture. */
  readonly active: boolean;
  /**
   * A gesture staged `captureId` (for `range`, with `stance`): mark it and
   * turn capture mode on, the toolbar starting from that stance.
   */
  start(staged: { captureId: string; range?: Range; stance: Stance | null }): void;
  /** A trusted selection release while on: stage it with the toolbar's stance. True when it staged. */
  release(): Promise<boolean>;
  /** Done or Esc: off. Pending captures and their marks stay. */
  exit(): void;
  /** A pending capture left (removed, discarded or sent): its mark goes. False when it had none here. */
  unmark(captureId: string): boolean;
  /** Off, and stop listening. */
  stop(): void;
}

/**
 * Capture mode in the content script (FR-20, M3): from the first capture
 * on a page until Done or Esc, a toolbar in a closed shadow root. Each
 * trusted selection release, element pick (the picker stays armed between
 * picks; Esc disarms it), Whole page and Note stages a pending capture
 * through the page capture service; nothing is sent. An element or the
 * page goes by selector or not at all: the worker reads it from the page.
 * Each staged passage or element is marked on the page. Leaving discards
 * nothing. Only the user's own releases, keys and clicks act: a page script
 * can dispatch events, never trusted ones.
 */
export function startCaptureMode({
  service,
  css,
  doc = document,
  isTrusted = (e) => e.isTrusted,
  marks = createMarks(doc),
  pick = startPicker,
}: CaptureModeDeps): CaptureMode {
  let ui: { host: HTMLElement; mount: ShadowMount } | null = null;
  let stance: Stance | null = null;
  let highlight = true;
  let error: string | null = null;
  /** The armed picker's abort, while Pick element is on. */
  let picker: AbortController | null = null;
  let noteOpen = false;
  let note = '';

  /** Run a stage; its id, or null with the refusal on the toolbar. */
  async function staged(run: () => Promise<{ captureId: string }>): Promise<string | null> {
    try {
      const { captureId } = await run();
      error = null;
      return captureId;
    } catch (e) {
      error = refusalText(e);
      return null;
    } finally {
      render();
    }
  }

  /** Pick element on: pick, stage by selector, mark, and pick again until Esc or off. */
  async function arm() {
    if (picker || !ui) return;
    const ctl = new AbortController();
    picker = ctl;
    render();
    while (picker === ctl) {
      let selector: string;
      try {
        ({ selector } = await pick({ signal: ctl.signal, doc, exclude: ui ? [ui.host] : [] }));
      } catch (e) {
        if (e instanceof PickerCancelled) {
          if (picker === ctl) picker = null;
          render();
          return;
        }
        // No unique selector for that element: say so and stay armed.
        error = refusalText(e);
        render();
        continue;
      }
      const el = doc.querySelector(selector);
      const id = await staged(() => service.stageElement({ selector, stance }));
      if (id && el) {
        const range = doc.createRange();
        range.selectNodeContents(el);
        marks.add(id, range);
      }
    }
  }

  function disarm() {
    const ctl = picker;
    picker = null;
    ctl?.abort();
  }

  function render() {
    ui?.mount.render(
      createElement(Toolbar, {
        stance,
        onStance: (next) => {
          stance = next;
          render();
        },
        highlight,
        onHighlight: (on) => {
          highlight = on;
          render();
        },
        picking: picker !== null,
        onPicking: (on) => {
          if (on) void arm();
          else {
            disarm();
            render();
          }
        },
        noteOpen,
        onNoteOpen: (on) => {
          noteOpen = on;
          render();
        },
        note,
        onNote: (text) => {
          note = text;
          render();
        },
        onAddNote: () => void addNote(),
        onWholePage: () => void staged(() => service.stagePage({ stance })),
        onDone: exit,
        error,
        trusted: isTrusted,
      }),
    );
  }

  function mount() {
    const host = doc.createElement('div');
    for (const [k, v] of [
      ['position', 'fixed'],
      ['bottom', TOOLBAR_OFFSET],
      ['left', '50%'],
      ['transform', 'translateX(-50%)'],
      ['z-index', TOP_Z],
    ]) {
      host.style.setProperty(k, v, 'important');
    }
    for (const type of CONTAINED) host.addEventListener(type, (e) => e.stopPropagation());
    doc.documentElement.append(host);
    ui = { host, mount: mountInShadow(host, { css }) };
    render();
  }

  async function addNote() {
    const text = note.trim();
    if (!text) return;
    if (await staged(() => service.stageNote({ text, stance }))) {
      note = '';
      render();
    }
  }

  function exit() {
    disarm();
    if (!ui) return;
    ui.mount.unmount();
    ui.host.remove();
    ui = null;
    error = null;
    noteOpen = false;
    note = '';
  }

  const onKeyDown = (e: KeyboardEvent) => {
    if (ui && e.key === 'Escape' && isTrusted(e)) exit();
  };
  doc.addEventListener('keydown', onKeyDown);

  return {
    get active() {
      return ui !== null;
    },

    start({ captureId, range, stance: used }) {
      if (range) marks.add(captureId, range);
      if (ui) return;
      stance = used;
      highlight = true;
      error = null;
      mount();
    },

    async release() {
      if (!ui || !highlight) return false;
      const read = readSelection(doc);
      if (!read) return false;
      const captureId = await staged(() => service.stageSelection({ ...read.draft, stance }));
      if (!captureId) return false;
      marks.add(captureId, read.range);
      doc.getSelection()?.removeAllRanges();
      return true;
    },

    exit,

    unmark: (captureId) => marks.remove(captureId),

    stop() {
      doc.removeEventListener('keydown', onKeyDown);
      exit();
    },
  };
}
