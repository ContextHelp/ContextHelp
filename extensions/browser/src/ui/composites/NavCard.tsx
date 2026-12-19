import { useId, type ComponentProps } from 'react';
import { cn } from '../lib/cn';

export interface NavCardProps extends Omit<ComponentProps<'button'>, 'title' | 'children'> {
  title: string;
  /** One line under the title: what the page holds now. */
  summary: string;
}

/**
 * A row that opens a page (the settings root): title, a summary line and a
 * chevron (the design's '›' text at 16/20, not an icon), the whole card one
 * button. Its name is the title; the summary is its description.
 */
export function NavCard({ title, summary, className, ...props }: NavCardProps) {
  const id = useId();
  return (
    <button
      type="button"
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-summary`}
      className={cn(
        'group/press flex w-full min-w-0 items-center gap-3 rounded-xl border border-border bg-secondary p-3.5 text-left transition-colors outline-none',
        'hover:border-border-strong hover:bg-accent active:bg-accent-pressed focus-visible:focus-ring',
        className,
      )}
      {...props}
    >
      <span className="flex min-w-0 grow basis-0 flex-col gap-0.5">
        <span id={`${id}-title`} className="text-body leading-[18px] font-semibold text-foreground">
          {title}
        </span>
        <span id={`${id}-summary`} className="text-label text-muted-foreground group-active/press:text-muted-foreground-strong">
          {summary}
        </span>
      </span>
      <span aria-hidden="true" className="shrink-0 text-title/5 text-muted-foreground">
        ›
      </span>
    </button>
  );
}
