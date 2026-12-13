import type { ReactNode } from 'react';
import { describeError } from '../../api/errors';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { CardTitle } from '../../ui/primitives/card';

/** A view's title: an h2 with the card title's look. */
export function ViewTitle({ children, id }: { children: ReactNode; id?: string }) {
  return (
    <CardTitle asChild className="min-w-0 break-words text-base">
      <h2 id={id}>{children}</h2>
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
