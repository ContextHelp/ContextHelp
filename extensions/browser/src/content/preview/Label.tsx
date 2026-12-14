import { useId, type MouseEvent } from 'react';
import type { DropReason } from '../../models/readable-page';
import { cn } from '../../ui/lib/cn';
import { Alert } from '../../ui/primitives/alert';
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

/**
 * "Skipped: <reason>", with "include anyway" beside it when the page can
 * include the block; disabled while its include is in flight, and why the
 * last one failed under it.
 */
export function SkippedLabel({
  reason,
  onInclude,
  busy = false,
  failure,
  className,
}: {
  reason: DropReason;
  onInclude?: (e: MouseEvent<HTMLButtonElement>) => void;
  busy?: boolean;
  failure?: string;
  className?: string;
}) {
  const id = useId();
  return (
    <div className={cn('flex flex-col items-start gap-1', className)}>
      <div className="flex items-center gap-1">
        <Badge id={id} variant="outline" className="bg-background">
          Skipped: {REASON_TEXT[reason]}
        </Badge>
        {onInclude && (
          <Button
            variant="outline"
            size="xs"
            className="pointer-events-auto"
            aria-describedby={id}
            disabled={busy}
            onClick={onInclude}
          >
            include anyway
          </Button>
        )}
      </div>
      {failure && (
        <Alert variant="destructive" className="w-auto px-2 py-1">
          {failure}
        </Alert>
      )}
    </div>
  );
}
