/** A rectangle in CSS pixels. */
export interface Box {
  top: number;
  left: number;
  width: number;
  height: number;
}

/** Space kept between the card and the selection, and the viewport edges. */
export const CARD_GAP = 8;

/**
 * Where the card goes, in viewport coordinates: under the selection when it
 * fits below, else above it when it fits there, else under it (the page
 * scrolls). Never over the selection. Kept inside the viewport sideways.
 */
export function placeCard(
  selection: Box,
  card: { width: number; height: number },
  viewport: { width: number; height: number },
): { top: number; left: number; side: 'below' | 'above' } {
  const below = selection.top + selection.height + CARD_GAP;
  const above = selection.top - CARD_GAP - card.height;
  const fitsBelow = below + card.height <= viewport.height;
  const side = !fitsBelow && above >= 0 ? 'above' : 'below';
  const maxLeft = Math.max(CARD_GAP, viewport.width - card.width - CARD_GAP);
  const left = Math.min(Math.max(selection.left, CARD_GAP), maxLeft);
  return { top: side === 'below' ? below : above, left, side };
}
