import type { KeyboardEvent } from 'react';
import { cn } from '../lib/cn';
import { ToggleGroup, ToggleGroupItem } from '../primitives/toggle-group';
import { STANCE_FILL, STANCE_ICON, STANCE_LABEL, STANCES, stanceForKey, type Stance } from '../stance';

export interface StancePickerProps {
  value: Stance | null;
  /** Called with the picked stance; null when the picked swatch is picked again. */
  onChange: (next: Stance | null) => void;
  /** `full`: swatch with icon and label; `compact`: swatch with icon, label as tooltip text. */
  size?: 'full' | 'compact';
  label?: string;
  disabled?: boolean;
  className?: string;
}

/**
 * Five-swatch stance picker. Keys 1–5 pick while focus is inside it. Every
 * swatch carries an icon and a label, never color alone.
 */
export function StancePicker({
  value,
  onChange,
  size = 'full',
  label = 'Stance',
  disabled,
  className,
}: StancePickerProps) {
  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const picked = stanceForKey(e.key);
    if (!picked || disabled || e.altKey || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    onChange(picked);
  }

  return (
    <ToggleGroup
      type="single"
      variant="outline"
      size="sm"
      spacing={1}
      aria-label={label}
      value={value ?? ''}
      onValueChange={(v) => onChange(v === '' ? null : (v as Stance))}
      onKeyDown={onKeyDown}
      disabled={disabled}
      className={cn('flex-wrap', className)}
    >
      {STANCES.map((s, i) => {
        const Icon = STANCE_ICON[s];
        return (
          <ToggleGroupItem
            key={s}
            value={s}
            aria-label={STANCE_LABEL[s]}
            title={`${STANCE_LABEL[s]} (${i + 1})`}
            className="gap-1.5 data-[state=on]:ring-2 data-[state=on]:ring-ring"
          >
            <span
              aria-hidden
              className={cn(
                'inline-flex size-4 items-center justify-center rounded-sm text-stance-foreground',
                STANCE_FILL[s],
              )}
            >
              <Icon className="size-3" />
            </span>
            {size === 'full' && <span>{STANCE_LABEL[s]}</span>}
          </ToggleGroupItem>
        );
      })}
    </ToggleGroup>
  );
}
