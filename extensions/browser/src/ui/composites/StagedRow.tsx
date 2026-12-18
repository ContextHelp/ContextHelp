import type { ReactNode } from 'react';
import { cn } from '../lib/cn';

export interface StagedRowProps {
  /** The row's place in a list of several, shown before the thumbnail; none for a lone row. */
  index?: number;
  /** A small picture of what is staged (40px). */
  thumbnail?: ReactNode;
  /** What is staged, named as the user knows it. */
  title: string;
  /** The staged content itself, in the serif of captured content; one or two lines. */
  preview?: string;
  /** The row's action (remove), right-aligned; none while it cannot be changed. */
  action?: ReactNode;
  className?: string;
}

/**
 * One staged item in a list waiting to be sent (Element and Highlight
 * tabs): its number, a thumbnail, its name and a preview of its content,
 * and its action. A list item: the list around it is named by its owner.
 */
export function StagedRow({ index, thumbnail, title, preview, action, className }: StagedRowProps) {
  return (
    <div role="listitem" className={cn('flex min-w-0 items-center gap-2.5 rounded-lg border border-border bg-card px-2.5 py-2', className)}>
      {index !== undefined && (
        <span data-testid="staged-index" className="w-3.5 shrink-0 text-label font-semibold text-muted-foreground">
          {index}
        </span>
      )}
      {thumbnail}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span data-testid="staged-title" className="truncate text-small font-semibold text-foreground">
          {title}
        </span>
        {preview && <span className="line-clamp-2 font-serif text-label break-words text-muted-foreground">{preview}</span>}
      </div>
      {action}
    </div>
  );
}
