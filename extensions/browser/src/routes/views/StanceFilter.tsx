import type { KeyboardEvent } from 'react';
import { cn } from '../../ui/lib/cn';
import { ToggleGroup, ToggleGroupItem } from '../../ui/primitives/toggle-group';
import { STANCE_ICON, STANCE_LABEL, STANCE_PICKED_ITEM, STANCES, stanceForKey, stanceSwatch, type Stance } from '../../ui/stance';

/** An item and its count: the count takes the stronger secondary token while the item is pressed. */
const PRESS = 'group/press';
const COUNT = 'tabular-nums text-muted-foreground group-active/press:text-muted-foreground-strong';

/** Value of the filter's "All" item; any other value is a stance. */
const ALL = 'all';

/** Captures per stance value. */
export type StanceFilterCounts = Record<Stance, number>;

/**
 * Counts per stance over the caller's own captures: someone else's capture
 * (no stance shown to the caller) and one without a stance count toward no
 * value.
 */
export function stanceCounts(items: readonly { stance: Stance | null; own: boolean }[]): StanceFilterCounts {
  const counts = Object.fromEntries(STANCES.map((s) => [s, 0])) as StanceFilterCounts;
  for (const c of items) if (c.own && c.stance) counts[c.stance]++;
  return counts;
}

export interface StanceFilterProps {
  counts: StanceFilterCounts;
  /** Every capture listed, whatever its stance: the "All" count. */
  total: number;
  /** The stance shown; null: all. */
  value: Stance | null;
  onChange: (next: Stance | null) => void;
  className?: string;
}

/**
 * The stance filter row of the side panel's This page section: "All" and
 * one item per stance with its count; a stance no capture holds is dimmed
 * and cannot be picked. Each item carries the stance's swatch and icon
 * beside its label, never colour alone.
 */
export function StanceFilter({ counts, total, value, onChange, className }: StanceFilterProps) {
  // Keys 1–5 pick a stance, as in the stance picker; one no capture holds stays unpicked.
  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const picked = stanceForKey(e.key);
    if (!picked || counts[picked] === 0 || e.altKey || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    onChange(picked);
  }
  return (
    <ToggleGroup
      type="single"
      variant="outline"
      size="sm"
      spacing={1}
      role="radiogroup"
      aria-label="Filter by stance"
      value={value ?? ALL}
      // Picking the shown item again keeps it (Radix answers ''): one item is always on.
      onValueChange={(v) => v !== '' && onChange(v === ALL ? null : (v as Stance))}
      onKeyDown={onKeyDown}
      className={cn('flex-wrap', className)}
    >
      <ToggleGroupItem value={ALL} className={cn(STANCE_PICKED_ITEM, PRESS)}>
        All <span className={COUNT}>{total}</span>
      </ToggleGroupItem>
      {STANCES.map((s) => {
        const Icon = STANCE_ICON[s];
        const n = counts[s];
        return (
          <ToggleGroupItem key={s} value={s} disabled={n === 0} data-count={n} title={`${STANCE_LABEL[s]} (${STANCES.indexOf(s) + 1})`} className={cn(STANCE_PICKED_ITEM, PRESS)}>
            <span aria-hidden className={stanceSwatch(s)}>
              <Icon className="size-3" />
            </span>
            {STANCE_LABEL[s]} <span className={COUNT}>{n}</span>
          </ToggleGroupItem>
        );
      })}
    </ToggleGroup>
  );
}
