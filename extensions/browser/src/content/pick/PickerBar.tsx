import type { MouseEvent as ReactMouseEvent } from 'react';
import type { Box } from '../card/place';
import { MAX_CAPTURE_ELEMENTS } from '../../models/selection-draft';
import { Button } from '../../ui/primitives/button';

/** A staged element as the page shows it: its box in the viewport and "n · label". */
export interface StagedOutline {
  box: Box;
  label: string;
}

export interface PickerLayerProps {
  /** The staged elements still on the page, numbered as the side panel lists them. */
  staged: readonly StagedOutline[];
  /** How many are staged, those no longer on the page included. */
  count: number;
  onClear: () => void;
  onDone: () => void;
}

/** The text after "Picking" on the bar; at the limit, that a click adds nothing more. */
export const pickingText = (count: number): string =>
  count >= MAX_CAPTURE_ELEMENTS
    ? `${count} staged · the most one capture holds; click one to remove it`
    : `${count} staged · click to add, click again to remove`;

/** The bar's buttons: the focus ring in the bar's text colour, seen on its dark ground in either scheme. */
const BAR_FOCUS = 'focus-visible:outline-background!';

/** Only the user's own clicks reach the bar's buttons; a page script's are dropped. */
const userOnly = (fn: () => void) => (e: ReactMouseEvent) => {
  if (e.nativeEvent.isTrusted) fn();
};

/**
 * Picking on the page, for the side panel's Element tab: each staged
 * element outlined with its number and label above it, and the picker bar
 * near the bottom of the viewport: Picking, the count, Clear and Done
 * (Esc). No stance here: it is set in the panel for the whole capture.
 * Viewport-fixed in a closed shadow root; the outlines never take the
 * pointer, so a click on a staged element lands on the page, where the
 * picker takes it (the panel then removes it). An outline is two tones,
 * the ring and a thin halo of the background, so one of them shows on any
 * page, light or dark.
 */
export function PickerLayer({ staged, count, onClear, onDone }: PickerLayerProps) {
  return (
    <>
      {staged.map((s) => (
        <div
          key={s.label}
          className="pointer-events-none fixed border-2 border-solid border-ring bg-primary/10 ring-1 ring-background"
          style={{ top: s.box.top, left: s.box.left, width: s.box.width, height: s.box.height }}
        >
          <span
            data-staged-label=""
            className="absolute -top-6 -left-0.5 rounded-t-sm bg-primary px-2 py-0.5 font-sans text-label font-bold whitespace-nowrap text-primary-foreground"
          >
            {s.label}
          </span>
        </div>
      ))}
      <div
        data-picker-bar=""
        role="region"
        aria-label="Picking elements"
        className="pointer-events-auto fixed bottom-5 left-1/2 flex w-[500px] max-w-[calc(100vw-2rem)] -translate-x-1/2 items-center gap-2.5 rounded-xl bg-foreground px-3 py-2.5 font-sans shadow-elevation-bar"
      >
        <span aria-hidden className="size-2 shrink-0 rounded-full bg-primary" />
        <span className="text-small leading-4 font-semibold text-background">Picking</span>
        <span aria-live="polite" className="min-w-0 flex-1 text-small leading-4 text-background/75">
          {pickingText(count)}
        </span>
        <Button
          type="button"
          size="sm"
          variant="outline"
          className={`h-7 text-small border-picker-clear-edge bg-transparent text-background hover:bg-background/10 hover:text-background active:bg-background/15 ${BAR_FOCUS}`}
          onClick={userOnly(onClear)}
        >
          Clear
        </Button>
        <Button type="button" size="sm" className={`h-7 text-small font-semibold ${BAR_FOCUS}`} onClick={userOnly(onDone)}>
          Done (Esc)
        </Button>
      </div>
    </>
  );
}
