import { Check, X } from 'lucide-react';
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
              className={cn('gap-1 pr-1', suggested && 'border-dashed border-border-stronger px-[9px] py-1 text-foreground hover:bg-info-bg')}
            >
              {suggested && onAccept ? (
                <button
                  type="button"
                  className="inline-flex items-center gap-1 rounded-sm outline-none focus-visible:focus-ring focus-visible:-outline-offset-2"
                  aria-label={`Add ${c.value}`}
                  onClick={() => onAccept(c.value)}
                >
                  <Check aria-hidden className="size-3" />
                  {c.value}
                </button>
              ) : (
                <span>{c.value}</span>
              )}
              {c.isNew && (
                <span className="rounded-sm bg-primary px-1 text-[10px] font-semibold text-primary-foreground uppercase">
                  new
                </span>
              )}
              {suggested && onDismiss && (
                <button
                  type="button"
                  className="rounded-sm outline-none focus-visible:focus-ring focus-visible:-outline-offset-2"
                  aria-label={`Dismiss ${c.value}`}
                  onClick={() => onDismiss(c.value)}
                >
                  <X aria-hidden className="size-3" />
                </button>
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
