import { useId, type KeyboardEvent } from 'react';
import { cn } from '../lib/cn';
import { ToggleGroup, ToggleGroupItem } from '../primitives/toggle-group';
import { STANCE_FILL, STANCE_ICON, STANCE_LABEL, STANCES, stanceForKey, type Stance } from '../stance';

/** Shown beside a compact picker while no stance is picked. */
export const STANCE_UNSET_HINT = 'optional · none set';

export interface StancePickerProps {
  value: Stance | null;
  /** Called with the picked stance; null when the picked swatch is picked again. */
  onChange: (next: Stance | null) => void;
  /**
   * `full` (in-page card): swatch, icon and label. `compact` (side panel):
   * swatch and icon, faded with an "optional" hint until a stance is picked.
   * `toolbar` (capture-mode toolbar): swatch and icon only, tight.
   * Every size names each swatch for assistive tech and in its tooltip.
   */
  size?: 'full' | 'compact' | 'toolbar';
  /** Accessible name, when no visible label names the picker. */
  label?: string;
  /** id of a visible element naming the picker; wins over `label`. */
  labelledBy?: string;
  disabled?: boolean;
  className?: string;
}

/**
 * Five-swatch stance picker: a radiogroup of five radios (the picked one is
 * checked). Keys 1–5 pick while focus is inside it. Every swatch carries an
 * icon and a label, never color alone.
 */
export function StancePicker({
  value,
  onChange,
  size = 'full',
  label = 'Stance',
  labelledBy,
  disabled,
  className,
}: StancePickerProps) {
  const hintId = useId();
  const unset = value === null;
  const showHint = size === 'compact' && unset;

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const picked = stanceForKey(e.key);
    if (!picked || disabled || e.altKey || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    onChange(picked);
  }

  const group = (
    <ToggleGroup
      type="single"
      variant={size === 'toolbar' ? 'default' : 'outline'}
      size="sm"
      spacing={size === 'toolbar' ? 0.5 : 1}
      role="radiogroup"
      aria-label={labelledBy ? undefined : label}
      aria-labelledby={labelledBy}
      aria-describedby={showHint ? hintId : undefined}
      data-size={size}
      data-unset={size === 'compact' && unset ? 'true' : undefined}
      value={value ?? ''}
      onValueChange={(v) => onChange(v === '' ? null : (v as Stance))}
      onKeyDown={onKeyDown}
      disabled={disabled}
      className={cn(
        size === 'toolbar' ? 'flex-nowrap' : 'flex-wrap',
        'data-[unset=true]:opacity-60 data-[unset=true]:focus-within:opacity-100 data-[unset=true]:hover:opacity-100',
        size !== 'compact' && className,
      )}
    >
      {STANCES.map((s, i) => {
        const Icon = STANCE_ICON[s];
        return (
          <ToggleGroupItem
            key={s}
            value={s}
            aria-label={STANCE_LABEL[s]}
            title={`${STANCE_LABEL[s]} (${i + 1})`}
            className={cn(
              'gap-1.5 data-[state=on]:ring-2 data-[state=on]:ring-ring',
              size === 'toolbar' && 'px-1',
            )}
          >
            <span
              aria-hidden
              className={cn(
                'inline-flex items-center justify-center rounded-sm text-stance-foreground',
                size === 'toolbar' ? 'size-5' : 'size-4',
                STANCE_FILL[s],
              )}
            >
              <Icon className={size === 'toolbar' ? 'size-3.5' : 'size-3'} />
            </span>
            {size === 'full' && <span>{STANCE_LABEL[s]}</span>}
          </ToggleGroupItem>
        );
      })}
    </ToggleGroup>
  );

  if (size !== 'compact') return group;
  return (
    <div className={cn('flex flex-wrap items-center gap-2', className)}>
      {group}
      {showHint && (
        <span id={hintId} className="text-xs text-muted-foreground">
          {STANCE_UNSET_HINT}
        </span>
      )}
    </div>
  );
}
