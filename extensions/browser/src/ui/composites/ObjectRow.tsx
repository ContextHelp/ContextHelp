import { cn } from '../lib/cn';
import { Badge } from '../primitives/badge';
import { StanceBadge } from './StanceBadge';
import { StanceBar } from './StanceBar';
import { STANCES } from '../stance';
import type { ObjectSummary } from './types';

export interface ObjectRowProps {
  object: ObjectSummary;
  onOpen?: (id: string) => void;
  className?: string;
}

function formatDate(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toISOString().slice(0, 10);
}

/**
 * One knowledge object: title, type, date, tags, reason, stance. Stacks in a
 * narrow container and spreads into one line in a wide one (container query,
 * not viewport), so the same row fits a side panel and a full-tab page.
 */
export function ObjectRow({ object, onOpen, className }: ObjectRowProps) {
  const { id, title, type, date, source, tags, stance, stanceCounts, reason } = object;
  const heading = onOpen ? (
    <button
      type="button"
      onClick={() => onOpen(id)}
      className="min-w-0 truncate rounded-sm text-left font-serif font-medium text-foreground hover:underline focus-visible:underline focus-visible:focus-ring"
    >
      {title}
    </button>
  ) : (
    <span className="min-w-0 truncate font-serif font-medium text-foreground">{title}</span>
  );

  return (
    <div className={cn('@container', className)} data-object-id={id}>
      <div className="flex flex-col gap-1 py-2 @lg:flex-row @lg:items-center @lg:gap-3">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <Badge variant="secondary" className="shrink-0 border-border bg-card font-mono text-caption">
            {type}
          </Badge>
          {heading}
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
          {reason && <span>{reason}</span>}
          {source && <span className="max-w-full truncate">{source}</span>}
          {date && <time dateTime={date}>{formatDate(date)}</time>}
          {tags?.map((t) => (
            <span key={t}>#{t}</span>
          ))}
          {stance !== undefined && <StanceBadge stance={stance} />}
        </div>
        {/* No stance anywhere (only `none`): nothing is drawn, not a grey bar. */}
        {stanceCounts && STANCES.some((s) => (stanceCounts[s] ?? 0) > 0) && (
          <StanceBar counts={stanceCounts} className="@lg:w-24 @lg:shrink-0" />
        )}
      </div>
    </div>
  );
}
