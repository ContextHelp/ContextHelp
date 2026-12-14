import { cn } from '../lib/cn';
import { STANCE_FILL, STANCE_LABEL, STANCES, type Stance } from '../stance';

export type StanceCounts = Partial<Record<Stance | 'none', number>>;

export interface StanceBarProps {
  counts: StanceCounts;
  /** Spoken name, when the counts alone would mislead (a stance not shown to the caller); default: the counts. */
  label?: string;
  className?: string;
}

/** Spoken summary of a stance distribution, e.g. "3 agree, 1 disagree". */
export function describeCounts(counts: StanceCounts): string {
  const parts = [...STANCES, 'none' as const]
    .filter((s) => (counts[s] ?? 0) > 0)
    .map((s) => `${counts[s]} ${s === 'none' ? 'no stance' : STANCE_LABEL[s].toLowerCase()}`);
  return parts.length ? parts.join(', ') : 'No stance';
}

/**
 * Horizontal bar, one segment per stance sized by its count; all gray when
 * there is none. Fills the width its container gives it.
 */
export function StanceBar({ counts, label, className }: StanceBarProps) {
  const segments = [...STANCES, 'none' as const].filter((s) => (counts[s] ?? 0) > 0);
  return (
    <div
      role="img"
      aria-label={label ?? describeCounts(counts)}
      className={cn('flex h-1.5 w-full overflow-hidden rounded-full bg-stance-none', className)}
    >
      {segments.map((s) => (
        <span
          key={s}
          data-stance={s}
          className={cn('h-full', STANCE_FILL[s])}
          style={{ flexGrow: counts[s] }}
        />
      ))}
    </div>
  );
}
