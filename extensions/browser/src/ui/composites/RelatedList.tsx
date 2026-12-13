import type { ReactNode } from 'react';
import { cn } from '../lib/cn';
import { Skeleton } from '../primitives/skeleton';
import { ObjectRow } from './ObjectRow';
import type { ObjectSummary } from './types';

export interface RelatedListProps {
  items: ObjectSummary[];
  onOpen?: (id: string) => void;
  /** Accessible name of the list, e.g. "Related". */
  label: string;
  loading?: boolean;
  /** Shown when not loading and there are no items. */
  empty?: ReactNode;
  className?: string;
}

/** A list of object rows (related, backlinks, search results) with loading and empty states. */
export function RelatedList({
  items,
  onOpen,
  label,
  loading = false,
  empty = 'Nothing yet.',
  className,
}: RelatedListProps) {
  if (loading && items.length === 0) {
    return (
      <Skeleton role="status" aria-label="Loading" className={cn('h-14 w-full', className)} />
    );
  }
  if (items.length === 0) {
    return <p className={cn('py-2 text-sm text-muted-foreground', className)}>{empty}</p>;
  }
  return (
    <ul aria-label={label} aria-busy={loading || undefined} className={cn('divide-y', className)}>
      {items.map((o) => (
        <li key={o.id}>
          <ObjectRow object={o} onOpen={onOpen} />
        </li>
      ))}
    </ul>
  );
}
