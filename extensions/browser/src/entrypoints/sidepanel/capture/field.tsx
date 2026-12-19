import type { ReactNode } from 'react';

/** A label, its control, chips and help text, stacked 6px apart (as the design draws the Hints and Note groups). */
export const Field = ({ children }: { children: ReactNode }) => <div className="grid gap-1.5 text-sm">{children}</div>;
/** A field's or section's label. */
export const LABEL = 'text-label font-semibold';
/** Help text under a field or section. */
export const Help = ({ id, children }: { id?: string; children: ReactNode }) => (
  <p id={id} className="text-xs text-muted-foreground">
    {children}
  </p>
);
