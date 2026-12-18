/**
 * Picking on the page for the side panel's Element tab. The panel holds
 * the staged list and asks for one pick at a time, naming what is staged;
 * each round draws the staged elements numbered and the picker bar, and
 * answers the next element the user clicks (the panel adds it, or removes
 * it when it was staged). The layer stays up for `LINGER_MS` after a round
 * so the next one does not flicker; Done, Esc and the panel's stop take it
 * off at once. Done or Clear on the bar between rounds is held for the next
 * round, which ends at once with it. Selectors only come in; nothing of the
 * page goes out but the pick itself and which staged element it was.
 */
import { createElement } from 'react';
import { mountInShadow, type ShadowMount } from '../../ui/shadow';
import { CONTAINED, TOP_Z } from '../layer';
import { PickerCancelled, elementLabel, startPicker, type PickResult } from '../picker';
import { PickerLayer, type StagedOutline } from './PickerBar';

/** How long the layer waits for the next round after a pick or a Clear. */
export const LINGER_MS = 800;

/** Clear on the picker bar: the panel empties its list and picks on. Matched by name. */
export class PickerCleared extends Error {
  override readonly name = 'PickerCleared';
  constructor() {
    super('staged elements cleared');
  }
}

interface Layer {
  host: HTMLElement;
  mount: ShadowMount;
  view: Window | null;
  redraw: () => void;
  timer?: ReturnType<typeof setTimeout>;
}

let layer: Layer | null = null;
/** The round in progress: aborting it ends the pick; `cleared` tells Clear from Done. */
let current: { ctl: AbortController; cleared: boolean } | null = null;
/**
 * Done or Clear pressed on the bar between rounds, for the next round to
 * end with at once; forgotten after `LINGER_MS`, when no round came.
 */
let pressed: { what: 'done' | 'cleared'; timer: ReturnType<typeof setTimeout> } | null = null;

/** The press held between rounds, taken (and forgotten); null when none. */
function takePressed(): 'done' | 'cleared' | null {
  if (!pressed) return null;
  clearTimeout(pressed.timer);
  const { what } = pressed;
  pressed = null;
  return what;
}

/** Done or Clear on the bar drawn for round `me`: ends it, or, once it is over, the next one. */
function press(me: { ctl: AbortController; cleared: boolean }, what: 'done' | 'cleared') {
  if (current === me) {
    me.cleared = what === 'cleared';
    me.ctl.abort();
    return;
  }
  takePressed();
  pressed = { what, timer: setTimeout(() => (pressed = null), LINGER_MS) };
  if (what === 'done') teardown();
}

const onViewChange = () => layer?.redraw();

function teardown() {
  if (!layer) return;
  clearTimeout(layer.timer);
  layer.view?.removeEventListener('scroll', onViewChange, true);
  layer.view?.removeEventListener('resize', onViewChange);
  layer.mount.unmount();
  layer.host.remove();
  layer = null;
}

function ensureLayer(doc: Document, css: string): Layer {
  if (layer && layer.host.isConnected) {
    clearTimeout(layer.timer);
    return layer;
  }
  teardown();
  const host = doc.createElement('div');
  // A zero-size layer at the viewport's corner: what it draws is fixed to the viewport.
  for (const [k, v] of [
    ['position', 'fixed'],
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
  const view = doc.defaultView;
  view?.addEventListener('scroll', onViewChange, { capture: true, passive: true });
  view?.addEventListener('resize', onViewChange, { passive: true });
  layer = { host, mount: mountInShadow(host, { css }), view, redraw: () => undefined };
  return layer;
}

/** The one element `selector` names, or null (gone, or not a selector). */
function only(doc: Document, selector: string): Element | null {
  try {
    const hits = doc.querySelectorAll(selector);
    return hits.length === 1 ? hits[0] : null;
  } catch {
    return null;
  }
}

/** Where the element `selector` names sits in `staged`: the staged selector naming the same element now; none when no one does. */
function stagedPlace(doc: Document, staged: readonly string[], selector: string): number | undefined {
  const el = only(doc, selector);
  if (!el) return undefined;
  const at = staged.findIndex((s) => only(doc, s) === el);
  return at >= 0 ? at : undefined;
}

/** The staged elements still on the page, outlined where they are now, numbered by their place in `staged`. */
function outlines(doc: Document, staged: readonly string[]): StagedOutline[] {
  const out: StagedOutline[] = [];
  staged.forEach((selector, i) => {
    const el = only(doc, selector);
    if (!el) return;
    const r = el.getBoundingClientRect();
    out.push({ box: { top: r.top, left: r.left, width: r.width, height: r.height }, label: `${i + 1} · ${elementLabel(el)}` });
  });
  return out;
}

function linger() {
  if (!layer) return;
  clearTimeout(layer.timer);
  layer.timer = setTimeout(teardown, LINGER_MS);
}

export interface PickStagedOptions {
  /** The selectors the panel has staged, in its order. */
  staged: readonly string[];
  /** The in-page stylesheet (tokens and utilities). */
  css: string;
  doc?: Document;
}

/** A pick for the panel: `stagedIndex`, the place in `staged` of the element clicked, when it was staged. */
export type StagedPick = PickResult & { stagedIndex?: number };

/**
 * One round: draw the staged elements and the bar, then answer the
 * element the user clicks, and its place in `staged` when the click
 * landed on one (the element a staged selector names now, so a selector
 * that drifted to another element matches as drawn). Rejects with
 * `PickerCleared` on Clear, with `PickerCancelled` on Done, Esc or
 * `stopPicking`, at once when Done or Clear came between rounds, and
 * passes a pick that has no selector through.
 */
export function pickStaged({ staged, css, doc = document }: PickStagedOptions): Promise<StagedPick> {
  const held = takePressed();
  if (held === 'done') {
    teardown();
    return Promise.reject(new PickerCancelled());
  }
  if (held === 'cleared') {
    linger();
    return Promise.reject(new PickerCleared());
  }
  const l = ensureLayer(doc, css);
  const me = { ctl: new AbortController(), cleared: false };
  current = me;
  l.redraw = () =>
    l.mount.render(
      createElement(PickerLayer, {
        staged: outlines(doc, staged),
        count: staged.length,
        onClear: () => press(me, 'cleared'),
        onDone: () => press(me, 'done'),
      }),
    );
  l.redraw();
  // Set before the picker starts: starting it cancels the round before,
  // whose rejection must then leave this round's layer alone.
  return startPicker({ doc, signal: me.ctl.signal, exclude: [l.host] }).then(
    (r) => {
      if (current === me) current = null;
      linger();
      const stagedIndex = stagedPlace(doc, staged, r.selector);
      return stagedIndex === undefined ? r : { ...r, stagedIndex };
    },
    (e: unknown) => {
      const mine = current === me;
      if (mine) current = null;
      if (me.cleared) {
        linger();
        throw new PickerCleared();
      }
      if (e instanceof PickerCancelled) {
        if (mine) teardown();
      } else linger();
      throw e;
    },
  );
}

/** The panel's Done picking: the round in progress ends as Done does, and the layer goes. */
export function stopPicking(): void {
  takePressed();
  if (current) current.ctl.abort();
  else teardown();
}
