import type { CSSProperties, MouseEvent } from 'react';
import type { DropReason } from '../../models/readable-page';
import type { Box } from '../card/place';
import { IngestLabel, SkippedLabel } from './Label';

export interface DroppedView {
  reason: DropReason;
  box: Box;
  /** Its include is in flight: the control is disabled. */
  busy?: boolean;
  /** Why its last include failed: the block says so. */
  failure?: string;
}

export interface PreviewProps {
  label: string;
  /** The kept root's box in page coordinates; null draws the label alone. */
  kept: Box | null;
  dropped: DroppedView[];
  /** Include the dropped block at `index`; absent, blocks offer no include. */
  onInclude?: (index: number, e: MouseEvent<HTMLButtonElement>) => void;
}

/** Room above the kept root the label needs; closer to the page top, the label sits inside the outline. */
const LABEL_ROOM = 32;

const at = (b: Box): CSSProperties => ({ top: b.top, left: b.left, width: b.width, height: b.height });

/**
 * The ingest preview layer: a dashed outline with the label on the kept
 * root, each dropped block dimmed with its reason. Only "include anyway"
 * takes the pointer; the page stays usable under the layer.
 */
export function IngestPreview({ label, kept, dropped, onInclude }: PreviewProps) {
  return (
    <>
      {dropped.map((d, i) => (
        <div
          key={i}
          data-dropped=""
          data-reason={d.reason}
          className="pointer-events-none absolute rounded-sm bg-background/70"
          style={at(d.box)}
        >
          <SkippedLabel
            reason={d.reason}
            busy={d.busy}
            failure={d.failure}
            className="absolute top-1 left-1"
            onInclude={onInclude ? (e) => onInclude(i, e) : undefined}
          />
        </div>
      ))}
      {kept ? (
        <div data-outline="" className="pointer-events-none absolute rounded-sm border-2 border-dashed border-ingest" style={at(kept)}>
          <IngestLabel
            text={label}
            className={kept.top < LABEL_ROOM ? 'absolute top-1 left-1' : 'absolute bottom-full left-0 mb-1'}
          />
        </div>
      ) : (
        <IngestLabel text={label} className="fixed top-3 right-3 max-w-[calc(100vw-1.5rem)]" />
      )}
    </>
  );
}
