import { cn } from '../../ui/lib/cn';
import { STANCE_FILL, type Stance } from '../../ui/stance';

/** A stance, or `none` for a highlight without one (unset, or a viewer's). */
export type StanceSlot = Stance | 'none';

/** One line box of a highlight, in page coordinates. */
export type HighlightBox = { slot: StanceSlot; top: number; left: number; width: number; height: number };

/**
 * The repainted highlights (FR-21): a translucent box in the stance colour
 * over each line box of a highlight, drawn inside the closed shadow root so
 * no stance reaches the page (ADR-092 rule 15). Takes no pointer: the page
 * under it stays selectable and clickable. The in-page card previews a
 * selection the same way (`rounded-sm opacity-40`).
 */
export function Highlights({ boxes }: { boxes: readonly HighlightBox[] }) {
  return (
    <div data-layer="" aria-hidden="true" className="pointer-events-none">
      {boxes.map((b, i) => (
        <div
          key={i}
          className={cn('absolute rounded-sm opacity-40', STANCE_FILL[b.slot])}
          style={{ top: b.top, left: b.left, width: b.width, height: b.height }}
        />
      ))}
    </div>
  );
}
