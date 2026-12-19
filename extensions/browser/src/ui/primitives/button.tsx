import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '../lib/cn';
import { Slot } from 'radix-ui';

/*
 * Button states: the primary in the accent with
 * its own hover and pressed fills; the secondary (outline) on --secondary
 * with a line that strengthens on hover; destroy as an outline in red (red
 * is for destroy only); disabled in the disabled pair, never an opacity;
 * keyboard focus as the focus ring. Inside a red notice: error, outlined
 * in the red on the notice's own fill, hover and disabled in the red too.
 */
const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-2 rounded-md text-sm font-medium whitespace-nowrap transition-colors outline-none focus-visible:focus-ring disabled:pointer-events-none disabled:border-transparent disabled:bg-disabled disabled:text-disabled-foreground aria-invalid:border-destructive [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground hover:bg-primary-hover active:bg-primary-pressed',
        destructive:
          'border border-destructive-border bg-secondary text-destructive hover:bg-destructive-bg active:bg-destructive-bg',
        error:
          'border border-destructive bg-transparent text-destructive hover:bg-destructive-hover-bg hover:text-destructive-hover active:bg-destructive-hover-bg active:text-destructive-hover disabled:border-destructive-disabled-border disabled:bg-transparent disabled:text-destructive-disabled-foreground',
        outline:
          'border border-border bg-secondary text-secondary-foreground hover:border-border-strong hover:bg-accent active:border-border-strong active:bg-accent-pressed',
        secondary:
          'border border-border bg-secondary text-secondary-foreground hover:border-border-strong hover:bg-accent active:border-border-strong active:bg-accent-pressed',
        ghost: 'hover:bg-accent hover:text-accent-foreground active:bg-accent-pressed disabled:bg-transparent',
        link: 'text-primary-strong underline-offset-4 hover:underline disabled:bg-transparent',
      },
      size: {
        default: 'h-9 px-4 py-2 has-[>svg]:px-3',
        xs: "h-6 gap-1 rounded-md px-2 text-xs has-[>svg]:px-1.5 [&_svg:not([class*='size-'])]:size-3",
        sm: 'h-8 gap-1.5 rounded-md px-3 has-[>svg]:px-2.5',
        lg: 'h-10 rounded-md px-6 has-[>svg]:px-4',
        icon: 'size-9',
        'icon-xs': "size-6 rounded-md [&_svg:not([class*='size-'])]:size-3",
        'icon-sm': 'size-8',
        'icon-lg': 'size-10',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
);

function Button({
  className,
  variant = 'default',
  size = 'default',
  asChild = false,
  ...props
}: React.ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean;
  }) {
  const Comp = asChild ? Slot.Root : 'button';

  return (
    <Comp
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  );
}

export { Button, buttonVariants };
