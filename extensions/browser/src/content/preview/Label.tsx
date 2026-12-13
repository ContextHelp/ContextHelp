import { useId, type MouseEvent } from 'react';
import type { DropReason } from '../../models/readable-page';
import { cn } from '../../ui/lib/cn';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';

/** How a drop reason reads on the page. */
const REASON_TEXT: Record<DropReason, string> = {
  nav: 'navigation',
  aside: 'aside',
  related: 'related',
  ad: 'ad',
  signup: 'signup',
};

/** The label on the kept root, or alone when nothing is outlined. */
export function IngestLabel({ text, className }: { text: string; className?: string }) {
  return (
    <Badge data-label="" title={text} className={cn('max-w-full shadow-sm', className)}>
      <span className="truncate">{text}</span>
    </Badge>
  );
}

/** "Skipped: <reason>", with "include anyway" beside it when the page can include the block. */
export function SkippedLabel({
  reason,
  onInclude,
  className,
}: {
  reason: DropReason;
  onInclude?: (e: MouseEvent<HTMLButtonElement>) => void;
  className?: string;
}) {
  const id = useId();
  return (
    <div className={cn('flex items-center gap-1', className)}>
      <Badge id={id} variant="outline" className="bg-background">
        Skipped: {REASON_TEXT[reason]}
      </Badge>
      {onInclude && (
        <Button variant="outline" size="xs" className="pointer-events-auto" aria-describedby={id} onClick={onInclude}>
          include anyway
        </Button>
      )}
    </div>
  );
}
