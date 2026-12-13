import { cn } from '../lib/cn';
import { Badge } from '../primitives/badge';
import { STANCE_FILL, STANCE_ICON, STANCE_LABEL, type Stance } from '../stance';

export interface StanceBadgeProps {
  stance: Stance | null;
  className?: string;
}

/** A stance as swatch, icon and label; null shows the gray "No stance". */
export function StanceBadge({ stance, className }: StanceBadgeProps) {
  const Icon = stance ? STANCE_ICON[stance] : null;
  return (
    <Badge variant="outline" className={cn('gap-1.5', className)} data-stance={stance ?? 'none'}>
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
}
