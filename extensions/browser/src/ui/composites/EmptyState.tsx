import type { ReactNode } from 'react';
import { cn } from '../lib/cn';

export interface EmptyStateProps {
  title: string;
  description?: ReactNode;
  /** One action under the text: a button or link. */
  action?: ReactNode;
  /**
   * In a dashed frame (default): a list that has nothing yet. Unframed:
   * an answer in place, such as a search with no results.
   */
  framed?: boolean;
  /** Heading level of the title (default 3). */
  level?: 2 | 3 | 4;
  className?: string;
}

/** What an empty list or a search with no results shows: a title, a line of help, an action. */
export function EmptyState({ title, description, action, framed = true, level = 3, className }: EmptyStateProps) {
  const Heading = `h${level}` as const;
  return (
    <div
      data-slot="empty-state"
      className={cn(
        'flex w-full min-w-0 flex-col items-center px-4 text-center',
        framed ? 'gap-2 rounded-xl border-[1.5px] border-dashed border-border-stronger py-7' : 'gap-1.5 py-5',
        className,
      )}
    >
      <Heading className={cn('font-semibold text-foreground', framed ? 'text-title' : 'text-body')}>
        {title}
      </Heading>
      {description && <p className="text-small text-muted-foreground">{description}</p>}
      {action}
    </div>
  );
}
