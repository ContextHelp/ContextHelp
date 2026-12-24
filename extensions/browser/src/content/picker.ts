/**
 * Picking an element to capture: the shared picker, drawn in this
 * extension's theme. Result: a CSS selector that resolves to exactly the
 * picked element, and the element as markdown. The selector is sent to the
 * server, so it holds no page values: standard tag names and positions
 * only (buildSelector's default).
 */
import { buildSelector, pickElement } from '@ideacrafters/page-tools';
import tokensCss from '../ui/tokens.css?inline';
import { capMarkdown, htmlToMarkdown } from '../models/markdown';
import { MAX_ELEMENT_LABEL } from '../models/selection-draft';

export interface PickResult {
  selector: string;
  /** How the side panel names the element (`elementLabel`); shown there, never sent. */
  label: string;
  markdown: string;
  truncated: boolean;
}

/**
 * How the element is named to the user: its tag and its first class, as
 * `figure.chart`. Page words, so for display only (the side panel's staged
 * list, the numbered labels on the page); the selector sent stays
 * positions only.
 */
export function elementLabel(el: Element): string {
  const first = el.classList[0];
  const label = first ? `${el.localName}.${first}` : el.localName;
  const cps = [...label];
  return cps.length > MAX_ELEMENT_LABEL ? `${cps.slice(0, MAX_ELEMENT_LABEL - 1).join('')}…` : label;
}

// The hovered element: a dashed outline in the theme's ink on a faint
// tint of it, apart from the solid outlines of elements already staged,
// with a halo of the theme's ground so it shows on a light or a dark page.
// The theme's tokens come in with the sheet (this root holds no other);
// under forced colours, the system's text and canvas colours.
const OUTLINE_CSS = `
div {
  border: 2px dashed var(--foreground);
  background: color-mix(in srgb, var(--foreground) 5%, transparent);
  box-shadow: 0 0 0 2px var(--background); border-radius: 0;
}
@media (forced-colors: active) {
  div { border-color: CanvasText; box-shadow: 0 0 0 2px Canvas; background: transparent; }
}`;

export interface PickerOptions {
  /** Aborting cancels the picker like Esc. */
  signal?: AbortSignal;
  doc?: Document;
  /**
   * Elements the picker leaves alone (capture mode's toolbar): a click or
   * hover on them is neither a pick nor swallowed.
   */
  exclude?: readonly Element[];
}

/** Let the user pick an element; rejects with `PickerCancelled` on Esc, abort, or when another picker starts. */
export function startPicker(options: PickerOptions = {}): Promise<PickResult> {
  return pickElement({
    ...options,
    css: tokensCss + OUTLINE_CSS,
    read: (el) => ({ selector: buildSelector(el), label: elementLabel(el), ...elementMarkdown(el) }),
  });
}

/** `el` as markdown, capped: what a pick or a named element yields. */
export function elementMarkdown(el: Element): { markdown: string; truncated: boolean } {
  return capMarkdown(htmlToMarkdown(el.outerHTML).trim());
}
