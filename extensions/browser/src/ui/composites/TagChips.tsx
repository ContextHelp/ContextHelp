import { X } from 'lucide-react';
import { cn } from '../lib/cn';
import { Badge } from '../primitives/badge';

export interface Chip {
  /** With sigil: `#tag` or `@ns.entity`. */
  value: string;
  /** `suggested`: offered, not yet taken (dashed); `accepted`: taken by the user. */
  state: 'suggested' | 'accepted';
  /** Not yet in the knowledge base. */
  isNew?: boolean;
}

export interface TagChipsProps {
  chips: Chip[];
  label: string;
  onAccept?: (value: string) => void;
  onDismiss?: (value: string) => void;
  /** Remove an accepted chip. */
  onRemove?: (value: string) => void;
  className?: string;
}

/**
 * The design's '✓ ' in Inter, drawn: the bundled Inter subsets carry no
 * U+2713 (a system face would draw it taller and heavier). Inter's own ✓
 * outline (regular, text size; 2048 units to the em) in a box as wide as
 * the ✓ and a space (1811 + 576 units) and as tall as Inter's line (ascent
 * 1984 + descent 494), set on the baseline like the glyph it stands for.
 */
function ChipCheck() {
  return (
    <svg
      data-slot="chip-check"
      aria-hidden="true"
      viewBox="0 0 2387 2478"
      className="inline-block h-[1.21em] w-[1.1655em] align-[-0.2412em]"
    >
      <path d="M222 1315L339 1195L720 1569L1510 783L1631 902L720 1811Z" fill="currentColor" />
    </svg>
  );
}

/** Tags and mentions as chips: suggested ones accept or dismiss in one click each. */
export function TagChips({ chips, label, onAccept, onDismiss, onRemove, className }: TagChipsProps) {
  if (chips.length === 0) return null;
  return (
    <ul aria-label={label} className={cn('flex flex-wrap gap-1.5', className)}>
      {chips.map((c) => {
        const suggested = c.state === 'suggested';
        return (
          <li key={c.value}>
            <Badge
              variant="outline"
              data-state={c.state}
              // Suggested: the design's '✓ #tag ×' in 12/16, the marks drawn by the buttons, no gaps.
              className={cn(
                'gap-1 pr-1',
                suggested &&
                  'gap-0 overflow-visible border-dashed border-border-stronger px-[9px] py-1 text-label leading-4 font-normal text-foreground hover:bg-info-bg',
              )}
            >
              {suggested && onAccept ? (
                <button
                  type="button"
                  className="rounded-sm whitespace-pre outline-none focus-visible:focus-ring focus-visible:-outline-offset-2"
                  aria-label={`Add ${c.value}`}
                  onClick={() => onAccept(c.value)}
                >
                  <ChipCheck />
                  {c.value}
                </button>
              ) : (
                <span>{c.value}</span>
              )}
              {c.isNew && (
                <span className={cn('rounded-sm bg-primary px-1 text-[10px] font-semibold text-primary-foreground uppercase', suggested && 'ml-1')}>
                  new
                </span>
              )}
              {suggested && onDismiss && (
                <button
                  type="button"
                  // An empty 24px square takes the clicks, nothing of it drawn: from where Accept ends
                  // (never over it) rightward, through the chip's padding into the gap after it.
                  className="relative rounded-sm whitespace-pre outline-none before:content-['_×'] after:absolute after:top-1/2 after:left-0 after:size-6 after:-translate-y-1/2 after:content-[''] focus-visible:focus-ring focus-visible:-outline-offset-2"
                  aria-label={`Dismiss ${c.value}`}
                  onClick={() => onDismiss(c.value)}
                />
              )}
              {!suggested && onRemove && (
                <button
                  type="button"
                  className="rounded-sm outline-none focus-visible:focus-ring focus-visible:-outline-offset-2"
                  aria-label={`Remove ${c.value}`}
                  onClick={() => onRemove(c.value)}
                >
                  <X aria-hidden className="size-3" />
                </button>
              )}
            </Badge>
          </li>
        );
      })}
    </ul>
  );
}
