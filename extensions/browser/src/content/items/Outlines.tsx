import type { Box } from '../card/place';

export interface OutlineView {
  /** The candidate's box in viewport coordinates. */
  box: Box;
  selected: boolean;
}

/**
 * Candidate outlines (FR-24): a dashed outline on each item of the picked
 * list, solid and tinted once selected. Drawn in capture mode's closed
 * shadow root over the page, viewport-fixed; never takes the pointer, so
 * the click lands on the page, where the item picker takes it.
 */
export function Outlines({ outlines }: { outlines: readonly OutlineView[] }) {
  return (
    <>
      {outlines.map((o, i) => (
        <div
          key={i}
          data-candidate={o.selected ? 'selected' : ''}
          className={
            o.selected
              ? 'pointer-events-none fixed rounded-sm border-2 border-solid border-ring bg-ring/10'
              : 'pointer-events-none fixed rounded-sm border-2 border-dashed border-ring'
          }
          style={{ top: o.box.top, left: o.box.left, width: o.box.width, height: o.box.height }}
        />
      ))}
    </>
  );
}
