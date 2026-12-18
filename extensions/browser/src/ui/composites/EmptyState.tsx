import { useId, type ReactNode } from 'react';
import { cn } from '../lib/cn';
import type { IconComponent } from './IconButton';

export interface EmptyStateProps {
  /** Decorative: hidden from assistive technology. */
  icon?: IconComponent;
  /** What the place is for, as a heading (level 2 unless set). */
  title: string;
  headingLevel?: 2 | 3 | 4;
  /** One or two sentences under the title: what the place holds and how to fill it. */
  children?: ReactNode;
  /** The way to start: a button or link. */
  action?: ReactNode;
  /** A short, quieter line under the action. */
  note?: ReactNode;
  /**
   * In a dashed card (default): a place with nothing in it yet. Unframed:
   * an answer in place, such as a search with no results.
   */
  framed?: boolean;
  className?: string;
}

/**
 * A place with nothing in it yet, or a search with no results: an icon, a
 * title, what the place holds, the action that fills it and a quieter
 * note. A region named by its title, so a screen reader lands on it as a
 * section.
 */
export function EmptyState({ icon: Icon, title, headingLevel = 2, children, action, note, framed = true, className }: EmptyStateProps) {
  const id = useId();
  const Heading = `h${headingLevel}` as const;
  return (
    <section
      aria-labelledby={id}
      data-slot="empty-state"
      className={cn(
        'flex w-full min-w-0 flex-col items-center text-center',
        framed ? 'gap-3 rounded-xl border-[1.5px] border-dashed border-border-dashed px-5 py-8' : 'gap-1.5 px-4 py-5',
        className,
      )}
    >
      {Icon && <Icon aria-hidden className="size-8 text-foreground" strokeWidth={1.6} />}
      <Heading id={id} className={cn('font-semibold text-foreground', framed ? 'text-heading' : 'text-body')}>
        {title}
      </Heading>
      {children && <div className="text-small text-muted-foreground">{children}</div>}
      {action}
      {note && <p className="text-label text-muted-foreground">{note}</p>}
    </section>
  );
}
