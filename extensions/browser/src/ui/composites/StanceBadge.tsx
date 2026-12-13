import { cn } from '../lib/cn';
import { Badge } from '../primitives/badge';
import { STANCE_FILL, STANCE_ICON, STANCE_LABEL, type Stance } from '../stance';

export interface StanceBadgeProps {
  stance: Stance | null;
  /** The reader's note, shown beside the stance (FR-16); empty shows none. */
  note?: string;
  className?: string;
}

/** A stance as swatch, icon and label, with its note beside it; null shows the gray "No stance". */
export function StanceBadge({ stance, note, className }: StanceBadgeProps) {
  const Icon = stance ? STANCE_ICON[stance] : null;
  const badge = (
    <Badge variant="outline" className={cn('gap-1.5', !note && className)} data-stance={stance ?? 'none'}>
      <span
        aria-hidden
        className={cn(
          'inline-flex size-3.5 items-center justify-center rounded-sm text-stance-foreground',
          STANCE_FILL[stance ?? 'none'],
        )}
      >
        {Icon && <Icon className="size-2.5" />}
      </span>
      {stance ? STANCE_LABEL[stance] : 'No stance'}
    </Badge>
  );
  if (!note) return badge;
  return (
    <span className={cn('inline-flex min-w-0 items-baseline gap-2', className)}>
      {badge}
      <span className="min-w-0 text-xs break-words text-muted-foreground">{note}</span>
    </span>
  );
}
