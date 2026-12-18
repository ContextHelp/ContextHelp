import { describeError } from '../../api/errors';
import { useRecent, type RecentState } from '../../data/hooks';
import type { RecentRow } from '../../data/recent';
import type { CaptureState } from '../../data/source';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';
import { Card, CardContent, CardHeader } from '../../ui/primitives/card';
import { Skeleton } from '../../ui/primitives/skeleton';
import { useNavigate } from '../router';
import { ReadError, ViewTitle } from './shared';

/** The badge each state shows. */
const STATE_LABEL: Record<CaptureState, string> = {
  pending: 'Pending',
  queued: 'Queued',
  sent: 'Processing',
  done: 'Done',
  failed: 'Failed',
  rejected: 'Refused',
  unauthorized: 'Token refused',
  held: 'Held',
  cancelled: 'Cancelled on the server',
};

/** The badge of a failed row whose job the server ran and failed. */
const SERVER_FAILED_LABEL = 'Failed on the server';

function badgeVariant(state: CaptureState): 'secondary' | 'destructive' | 'outline' {
  if (state === 'done') return 'secondary';
  if (state === 'failed' || state === 'rejected' || state === 'unauthorized') return 'destructive';
  return 'outline';
}

/** A row's title as object rows write it (ObjectRow): captured content, so serif; medium weight, the foreground colour. */
const TITLE = 'min-w-0 truncate font-serif text-sm font-medium text-foreground';

function Row({ row, recent }: { row: RecentRow; recent: RecentState }) {
  const navigate = useNavigate();
  const id = row.captureId;
  return (
    <li className="flex min-w-0 flex-col gap-1 py-2">
      <div className="flex min-w-0 items-center gap-2">
        <Badge variant={badgeVariant(row.state)} className="shrink-0">
          {row.serverFailed ? SERVER_FAILED_LABEL : STATE_LABEL[row.state]}
        </Badge>
        {row.objectId ? (
          <Button
            type="button"
            variant="link"
            size="sm"
            className={`${TITLE} shrink justify-start px-0`}
            onClick={() => navigate({ kind: 'object', id: row.objectId! })}
          >
            <span className="truncate">{row.title}</span>
          </Button>
        ) : (
          <span className={TITLE}>{row.title}</span>
        )}
      </div>
      {row.state === 'held' && row.serverOrigin && (
        <p className="text-xs text-muted-foreground">Staged for {row.serverOrigin}</p>
      )}
      {row.error && <p className="break-words text-xs text-muted-foreground">{row.error}</p>}
      {id && row.actions.length > 0 && (
        <div className="flex gap-2">
          {row.actions.includes('retry') && (
            <Button type="button" variant="outline" size="sm" onClick={() => void recent.retry(id)}>
              Retry
            </Button>
          )}
          {row.actions.includes('resend') && (
            <Button type="button" variant="outline" size="sm" onClick={() => void recent.resend(id)}>
              Resend
            </Button>
          )}
          {row.actions.includes('discard') && (
            <Button type="button" variant="ghost" size="sm" onClick={() => void recent.discard(id)}>
              Discard
            </Button>
          )}
        </div>
      )}
    </li>
  );
}

/**
 * Recent captures (`#/recent`): local captures merged with the server's
 * recent capture jobs, newest first, each with its state. Failed and
 * refused captures can be retried (same idempotency key; the server
 * re-runs a job it failed); refused ones and those the server failed or
 * cancelled can be discarded; held ones say which server they were
 * staged for and can be resent or discarded.
 * Live: the worker's relayed job events refresh it.
 */
export function RecentView() {
  const recent = useRecent();
  return (
    <Card className="gap-3 py-4">
      <CardHeader className="px-4">
        <ViewTitle>Recent captures</ViewTitle>
      </CardHeader>
      <CardContent className="flex min-w-0 flex-col gap-2 px-4">
        {recent.serverError != null && (
          <p role="status" aria-label="Server list" className="text-xs text-muted-foreground">
            {describeError(recent.serverError)}
          </p>
        )}
        {recent.failure && (
          <Alert variant="destructive">
            <AlertDescription>{recent.failure}</AlertDescription>
          </Alert>
        )}
        {recent.error != null ? (
          <ReadError error={recent.error} />
        ) : recent.isLoading ? (
          <Skeleton role="status" aria-label="Loading" className="h-16 w-full" />
        ) : recent.rows.length === 0 ? (
          <p className="py-2 text-sm text-muted-foreground">No captures yet.</p>
        ) : (
          <ul aria-label="Recent captures" className="divide-y">
            {recent.rows.map((row) => (
              <Row key={row.key} row={row} recent={recent} />
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}
