import * as React from 'react';
import { cn } from '../lib/cn';
import { Switch as SwitchPrimitive } from 'radix-ui';

/**
 * An on/off setting (role switch), as the states artboard draws it: a
 * 40×24 track, off on the strong line, on in ink, a 20px thumb on the
 * page colour; disabled in the disabled fill, never faded; keyboard focus
 * as the focus ring. Space and click flip it.
 */
function Switch({ className, ...props }: React.ComponentProps<typeof SwitchPrimitive.Root>) {
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      className={cn(
        'peer inline-flex h-6 w-10 shrink-0 cursor-pointer items-center rounded-full p-0.5 transition-colors outline-none',
        'bg-border-strong data-[state=checked]:bg-foreground focus-visible:focus-ring',
        'disabled:cursor-not-allowed disabled:bg-disabled data-[state=checked]:disabled:bg-disabled',
        className,
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className="pointer-events-none block size-5 rounded-full bg-background transition-transform data-[state=checked]:translate-x-4"
      />
    </SwitchPrimitive.Root>
  );
}

export { Switch };
