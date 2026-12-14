import { useLayoutEffect, useRef, useState } from 'react';
import { StanceBadge } from '../../ui/composites/StanceBadge';
import { Card, CardContent } from '../../ui/primitives/card';
import { STANCE_LABEL } from '../../ui/stance';
import { placeCard, type Box } from '../card/place';
import type { PaintHighlight } from './request';

export interface HoverCardProps {
  highlight: Pick<PaintHighlight, 'stance' | 'note' | 'capturedAt' | 'previous'>;
  /** The hovered line box of the highlight, in viewport coordinates. */
  bounds: Box;
  /** Page scroll when it opened; the card scrolls with the page. */
  scroll: { x: number; y: number };
  viewport: { width: number; height: number };
  /** A timestamp as a day ("Nov 3"); empty when it cannot be read. */
  formatDate: (iso: string) => string;
}

/**
 * The card a repainted highlight shows on hover (FR-21): its stance with
 * the note beside it (FR-16), the day it was captured, and the stance it
 * had before. Read only: it takes no pointer and no focus, and is drawn
 * beside the highlight, never over it.
 */
export function HoverCard({ highlight, bounds, scroll, viewport, formatDate }: HoverCardProps) {
  const { stance, note, capturedAt, previous } = highlight;
  const root = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  useLayoutEffect(() => {
    const el = root.current;
    if (el) setSize({ width: el.offsetWidth, height: el.offsetHeight });
  }, [highlight]);
  const at = placeCard(bounds, size, viewport);
  const captured = formatDate(capturedAt);
  const was = previous ? formatDate(previous.at) : '';
  return (
    <div
      ref={root}
      role="tooltip"
      data-side={at.side}
      className="pointer-events-none absolute w-72 max-w-[calc(100vw-1rem)]"
      style={{ top: at.top + scroll.y, left: at.left + scroll.x }}
    >
      <Card className="gap-2 py-3 shadow-lg">
        <CardContent className="flex flex-col gap-1.5 px-3">
          <StanceBadge stance={stance} note={note} />
          {captured && <p className="text-xs text-muted-foreground">Captured {captured}</p>}
          {previous && (
            <p className="text-xs text-muted-foreground">
              Was {STANCE_LABEL[previous.stance].toLowerCase()}
              {was && ` on ${was}`}
            </p>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
