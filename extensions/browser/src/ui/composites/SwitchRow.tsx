import { useId, type ReactNode } from 'react';
import { cn } from '../lib/cn';
import { Switch } from '../primitives/switch';

export interface SwitchRowProps {
  title: string;
  /** Under the title; may say what the current state does. */
  help: ReactNode;
  checked: boolean;
  onCheckedChange: (on: boolean) => void;
  disabled?: boolean;
  id?: string;
}

/**
 * An on/off setting in a bordered card: title and help on the left, the
 * switch on the right. On, the card takes the selected fill and line. The
 * switch is named by the title and described by the help.
 */
export function SwitchRow({ title, help, checked, onCheckedChange, disabled, id }: SwitchRowProps) {
  const own = useId();
  const switchId = id ?? own;
  return (
    <div
      className={cn(
        'flex min-w-0 items-center gap-3 rounded-lg border p-3',
        checked && !disabled ? 'border-primary-strong bg-info-bg' : 'border-border',
      )}
    >
      <div className="flex min-w-0 grow basis-0 flex-col gap-0.5">
        <label htmlFor={switchId} className="text-small leading-4 font-semibold text-foreground">
          {title}
        </label>
        <p id={`${switchId}-help`} className="text-label leading-[17px] text-muted-foreground">
          {help}
        </p>
      </div>
      <Switch
        id={switchId}
        checked={checked}
        disabled={disabled}
        aria-describedby={`${switchId}-help`}
        onCheckedChange={onCheckedChange}
      />
    </div>
  );
}
