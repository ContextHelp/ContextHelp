import type { ReactNode } from 'react';
import { cn } from '../lib/cn';

/** A field's label, as every settings page writes it. */
export function FieldLabel({ htmlFor, id, className: extra, children }: { htmlFor?: string; id?: string; className?: string; children: ReactNode }) {
  const className = cn('text-label font-semibold text-foreground', extra);
  return htmlFor ? (
    <label htmlFor={htmlFor} id={id} className={className}>
      {children}
    </label>
  ) : (
    <span id={id} className={className}>
      {children}
    </span>
  );
}

/** Help under a field. */
export function FieldHelp({ id, children, className }: { id?: string; children: ReactNode; className?: string }) {
  return (
    <p id={id} className={cn('text-label leading-[17px] text-muted-foreground', className)}>
      {children}
    </p>
  );
}

/** Why a field is not valid; the field names it with aria-describedby. */
export function FieldError({ id, children }: { id: string; children: ReactNode }) {
  return (
    <p id={id} className="text-label leading-[17px] text-destructive">
      {children}
    </p>
  );
}

/**
 * A label, its control, help and error, stacked 6px apart. The control
 * comes as children; the label, help and error are the pieces above.
 */
export function Field({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn('flex min-w-0 flex-col gap-1.5', className)}>{children}</div>;
}
