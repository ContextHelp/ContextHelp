import { useId, type MouseEvent } from 'react';
import type { CapturePreviewResponse } from '../../api/types';
import type { DropReason } from '../../models/readable-page';
import { cn } from '../../ui/lib/cn';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';

/** Shown for a capture that names no pipeline: the server picks one from the content. */
export const DEFAULT_PIPELINE = 'default pipeline';

const wordCount = (n: number): string => `~${n} ${n === 1 ? 'word' : 'words'}`;

/** "Will be ingested · <pipeline> · <strategy> · ~N words" for a page the extension extracts. */
export function ingestLabel({ pipeline, strategy, words }: { pipeline?: string; strategy: string; words: number }): string {
  return `Will be ingested · ${pipeline || DEFAULT_PIPELINE} · ${strategy} · ${wordCount(words)}`;
}

/** The dry run's label (S-17) for a pipeline that fetches the page itself. */
export function serverLabel(preview: CapturePreviewResponse): string {
  const what = preview.fetched.title || preview.fetched.source;
  return `Will be ingested · ${preview.pipeline} · ${preview.strategy} · ${wordCount(preview.word_estimate)} · fetched by the server: ${what}`;
}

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
