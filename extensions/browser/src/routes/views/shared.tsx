import type { ReactNode } from 'react';
import { describeError } from '../../api/errors';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { CardTitle } from '../../ui/primitives/card';

/** A view's title: a level-2 heading on the card title primitive. */
export function ViewTitle({ children }: { children: ReactNode }) {
  return (
    <CardTitle role="heading" aria-level={2} className="min-w-0 break-words text-base">
      {children}
    </CardTitle>
  );
}

/** A read that failed, under the view it belongs to. */
export function ReadError({ error }: { error: unknown }) {
  return (
    <Alert variant="destructive">
      <AlertDescription>{describeError(error)}</AlertDescription>
    </Alert>
  );
}

/** Next page of a paged read. */
export function MoreButton({ onClick }: { onClick: () => void }) {
  return (
    <Button type="button" variant="ghost" size="sm" className="self-start" onClick={onClick}>
      Load more
    </Button>
  );
}
