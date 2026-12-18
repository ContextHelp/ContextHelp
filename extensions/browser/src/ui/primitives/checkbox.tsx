import * as React from 'react';
import { cn } from '../lib/cn';
import { CheckIcon } from 'lucide-react';
import { Checkbox as CheckboxPrimitive } from 'radix-ui';

function Checkbox({ className, ...props }: React.ComponentProps<typeof CheckboxPrimitive.Root>) {
  return (
    <CheckboxPrimitive.Root
      data-slot="checkbox"
      className={cn(
        'peer size-4 shrink-0 rounded-[4px] border border-input shadow-xs transition-shadow outline-none focus-visible:focus-ring disabled:cursor-not-allowed disabled:border-disabled disabled:bg-disabled aria-invalid:border-destructive data-[state=checked]:border-primary-strong data-[state=checked]:bg-primary data-[state=checked]:text-primary-foreground data-[state=checked]:disabled:border-disabled data-[state=checked]:disabled:bg-disabled data-[state=checked]:disabled:text-disabled-foreground',
        className,
      )}
      {...props}
    >
      <CheckboxPrimitive.Indicator
        data-slot="checkbox-indicator"
        className="grid place-content-center text-current transition-none"
      >
        <CheckIcon className="size-3.5" />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  );
}

export { Checkbox };
