import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '../lib/cn';

/*
 * The variant sets the text color once, on the alert; title, description,
 * icon and the links and buttons inside inherit it (a link button drops its
 * own color and is underlined instead), so every text in an alert is drawn
 * in the one pairing src/ui/alert.contrast.test.tsx measures.
 */
const alertVariants = cva(
  'relative grid w-full grid-cols-[0_1fr] items-start gap-y-0.5 rounded-lg border px-4 py-3 text-sm has-[>svg]:grid-cols-[calc(var(--spacing)*4)_1fr] has-[>svg]:gap-x-3 [&>svg]:size-4 [&>svg]:translate-y-0.5 [&>svg]:text-current [&_[data-slot=button][data-variant=link]]:text-current [&_[data-slot=button][data-variant=link]]:underline',
  {
    variants: {
      variant: {
        default: 'bg-card text-card-foreground',
        // State banners: the status colour on its own fill and edge.
        destructive: 'border-destructive-border bg-destructive-bg text-destructive',
        success: 'border-success-border bg-success-bg text-success',
        warning: 'border-warning/35 bg-warning-bg text-warning',
        info: 'border-primary-strong/35 bg-info-bg text-foreground',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
);

/** Text alone (no elements) is set as the description, so it lands in the text column. */
function isBareText(children: React.ReactNode): boolean {
  const all = React.Children.toArray(children);
  return all.length > 0 && all.every((c) => typeof c === 'string' || typeof c === 'number');
}

function Alert({
  className,
  variant,
  children,
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof alertVariants>) {
  return (
    <div data-slot="alert" role="alert" className={cn(alertVariants({ variant }), className)} {...props}>
      {isBareText(children) ? <AlertDescription>{children}</AlertDescription> : children}
    </div>
  );
}

function AlertTitle({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="alert-title"
      className={cn('col-start-2 line-clamp-1 min-h-4 font-medium tracking-tight', className)}
      {...props}
    />
  );
}

function AlertDescription({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="alert-description"
      className={cn(
        'col-start-2 grid justify-items-start gap-1 text-sm [&_p]:leading-relaxed',
        className,
      )}
      {...props}
    />
  );
}

export { Alert, AlertTitle, AlertDescription };
