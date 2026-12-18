import { ExternalLink, RotateCw, ArrowRight, Trash2 } from 'lucide-react';
import { useId, useRef, useState, type ReactNode } from 'react';
import { describeError } from '../../api/errors';
import { useRecent, useSession, useUiLink, type RecentState } from '../../data/hooks';
import { filterRecent, groupRecent, type RecentRow, type RecentStatus } from '../../data/recent';
import { EmptyState } from '../../ui/composites/EmptyState';
import { ICON_BUTTON_FACE, ICON_BUTTON_HIT, ICON_BUTTON_TONE, IconButton } from '../../ui/composites/IconButton';
import { cn } from '../../ui/lib/cn';
import { SearchBox } from '../../ui/composites/SearchBox';
import { relativeTime } from '../../ui/lib/relative-time';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';
import { Skeleton } from '../../ui/primitives/skeleton';
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '../../ui/primitives/tooltip';
import { MAX_PARAM } from '../targets';
import { useNavigate } from '../router';
import { ReadError } from './shared';

const STATUS: Record<RecentStatus, { label: string; variant: 'ok' | 'warn' | 'err' }> = {
  sent: { label: 'Sent', variant: 'ok' },
  queued: { label: 'Queued', variant: 'warn' },
  failed: { label: 'Failed', variant: 'err' },
};

const KIND: Record<NonNullable<RecentRow['kind']>, string> = {
  page: 'Page',
  selection: 'Selection',
  element: 'Element',
  item: 'Item',
  note: 'Note',
};

/** A host to show for a server origin: the origin without its scheme. */
function hostOf(origin: string): string {
  try {
    return new URL(origin).host || origin;
  } catch {
    return origin;
  }
}

/**
 * The meta line: what was captured, then its age, or why it waits or
 * failed; a capture held for another server says when it sends.
 */
function metaOf(row: RecentRow, now: Date, otherHost?: string): string {
  const age = relativeTime(row.at, now);
  let detail: string;
  if (otherHost) detail = `${age} · sends when ${otherHost} is active`;
  else if (row.state === 'unauthorized') detail = 'token rejected';
  else if (row.state === 'cancelled') detail = 'cancelled on the server';
  else if (row.status === 'failed') detail = row.error ?? (row.serverFailed ? 'failed on the server' : age);
  else if (row.status === 'queued') detail = row.error ?? age;
  else detail = age;
  return row.kind ? `${KIND[row.kind]} · ${detail}` : detail;
}

/**
 * Where an object opens in the server's UI: `objects/{id}` under the UI
 * link, read as a directory. Null for an id that is a path step (`.` or
 * `..`), which would leave the objects path, or a link that is no URL.
 */
function objectUrl(uiLink: string, objectId: string): string | null {
  if (objectId === '.' || objectId === '..') return null;
  try {
    return new URL(`objects/${encodeURIComponent(objectId)}`, uiLink.endsWith('/') ? uiLink : `${uiLink}/`).href;
  } catch {
    return null;
  }
}

interface RowProps {
  row: RecentRow;
  recent: RecentState;
  now: Date;
  /** The active server's origin and UI link, to open sent rows. */
  activeOrigin: string | null;
  uiLink: string | null;
  /** Set for a row held for another server: that server's host. */
  otherHost?: string;
  activeHost: string | null;
  /** Runs a row action, keeping keyboard focus in the view when the action removes its button. */
  act: (run: () => Promise<void>) => () => void;
}

function Row({ row, recent, now, activeOrigin, uiLink, otherHost, activeHost, act }: RowProps) {
  const navigate = useNavigate();
  const titleId = useId();
  const id = row.captureId;
  const status = STATUS[row.status];
  // One action at a time per row: the others wait until it ends.
  const busy = !!id && recent.busy(id);
  // An object lives on the server it was sent to: open only the active server's.
  const openable =
    row.status === 'sent' &&
    !!row.objectId &&
    row.objectId !== '.' &&
    row.objectId !== '..' &&
    (!row.serverOrigin || !activeOrigin || row.serverOrigin === activeOrigin);
  const href = openable && uiLink ? objectUrl(uiLink, row.objectId!) : null;
  return (
    <li className="flex min-w-0 items-center gap-2.5 p-3">
      <Badge variant={status.variant} className="min-w-15 justify-center text-caption font-semibold">
        {status.label}
      </Badge>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span id={titleId} className="break-words font-serif text-small leading-4 font-medium text-foreground">
          {row.title}
        </span>
        <span data-part="meta" className="break-words text-label text-muted-foreground">
          {metaOf(row, now, otherHost)}
        </span>
      </div>
      <div data-part="actions" className="-mr-0.5 flex w-[66px] shrink-0 justify-end gap-0.5">
        {openable &&
          (href ? (
            // A link, so it opens like one (new tab, copy address); the icon button draws buttons only.
            <Tooltip>
              {/* The trigger is a wrapper, as in the icon button: Radix would describe the link by its tooltip in place of its row title. */}
              <TooltipTrigger asChild>
                <span className="inline-flex shrink-0">
                  <Button asChild variant="ghost" size="icon-sm" className={ICON_BUTTON_HIT}>
                    <a
                      href={href}
                      target="_blank"
                      rel="noreferrer noopener"
                      aria-label="Open in ctxt"
                      aria-describedby={titleId}
                    >
                      <span data-slot="icon-button-face" className={cn(ICON_BUTTON_FACE, ICON_BUTTON_TONE.neutral)}>
                        <ExternalLink aria-hidden className="size-[15px]" strokeWidth={2} />
                      </span>
                    </a>
                  </Button>
                </span>
              </TooltipTrigger>
              <TooltipContent>Open in ctxt</TooltipContent>
            </Tooltip>
          ) : (
            <IconButton
              icon={ExternalLink}
              label="Open in ctxt"
              aria-describedby={titleId}
              onClick={() => navigate({ kind: 'object', id: row.objectId! })}
            />
          ))}
        {id && row.actions.includes('retry') && (
          <IconButton icon={RotateCw} label="Retry" disabled={busy} aria-describedby={titleId} onClick={act(() => recent.retry(id))} />
        )}
        {id && row.actions.includes('resend') && (
          <IconButton
            icon={ArrowRight}
            label={activeHost ? `Send to ${activeHost}` : 'Send to this server'}
            disabled={busy}
            aria-describedby={titleId}
            onClick={act(() => recent.resend(id))}
          />
        )}
        {id && row.actions.includes('discard') && (
          <IconButton
            icon={Trash2}
            label="Discard"
            destructive
            disabled={busy}
            aria-describedby={titleId}
            onClick={act(() => recent.discard(id))}
          />
        )}
      </div>
    </li>
  );
}

/**
 * A titled group of rows: a small heading over one card of rows; a note,
 * when given, sits above the heading and describes the list.
 */
function Group({ title, note, children }: { title: string; note?: ReactNode; children: ReactNode }) {
  const id = useId();
  const noteId = useId();
  return (
    <div className="flex min-w-0 flex-col gap-3">
      {note && (
        <p id={noteId} className="rounded-md bg-info-bg px-2.5 py-2 text-label text-foreground">
          {note}
        </p>
      )}
      <h3 id={id} className="text-label font-semibold text-foreground">
        {title}
      </h3>
      <ul
        aria-labelledby={id}
        aria-describedby={note ? noteId : undefined}
        className="divide-y divide-border overflow-hidden rounded-[10px] border border-border bg-card"
      >
        {children}
      </ul>
    </div>
  );
}

/**
 * Recent captures (`#/recent`): this device's captures merged with the
 * server's recent capture jobs, newest first. Each row shows one of three
 * statuses in a fixed slot, its title, what it was and its age (or why it
 * waits or failed), and its actions: open a sent one, retry a failed one,
 * discard. Captures held for another server come first, one group per
 * server; the active server's follow, split into Today and Earlier.
 * Typing filters the list here; Enter searches the server.
 * Live: the worker's relayed job events refresh it.
 */
export function RecentView() {
  const recent = useRecent();
  const { serverOrigin: activeOrigin } = useSession();
  const uiLink = useUiLink();
  const navigate = useNavigate();
  const [query, setQuery] = useState('');
  const field = useRef<HTMLInputElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const headingId = useId();
  const hintId = useId();
  // A row action that removes its own button (Discard; Retry and Send move
  // the row on) would drop focus to the page: put it in the search field,
  // else on the view's heading.
  const act = (run: () => Promise<void>) => () =>
    void run().then(() =>
      requestAnimationFrame(() => {
        const at = document.activeElement;
        if (at && at !== document.body && at.isConnected) return;
        (field.current ?? heading.current)?.focus();
      }),
    );
  const now = new Date();
  const activeHost = activeOrigin ? hostOf(activeOrigin) : null;

  const shown = filterRecent(recent.rows, query);
  const groups = groupRecent(shown, { activeOrigin, now });
  const rowProps = { recent, now, activeOrigin, uiLink, activeHost, act };
  const searching = query.trim() !== '';
  const activeRows = (rows: RecentRow[]) => rows.map((row) => <Row key={row.key} row={row} {...rowProps} />);

  let body: ReactNode;
  if (recent.error != null) body = <ReadError error={recent.error} />;
  else if (recent.isLoading) body = <Skeleton role="status" aria-label="Loading" className="h-16 w-full" />;
  else if (recent.rows.length === 0) {
    body = (
      <EmptyState title="No captures yet" headingLevel={3}>
        Captures you make show up here, with their status.
      </EmptyState>
    );
  } else {
    body = (
      <>
        <SearchBox
          value={query}
          onChange={setQuery}
          onSubmit={(q) => navigate({ kind: 'browse', q })}
          maxLength={MAX_PARAM}
          submitButton={false}
          inputClassName="h-[38px] font-sans"
          inputRef={field}
          describedBy={hintId}
        />
        <p id={hintId} className="sr-only">
          Typing filters this list. Enter searches the server.
        </p>
        {shown.length === 0 ? (
          // Only the latest captures are here: say so, and offer the server's search.
          <EmptyState
            framed={false}
            headingLevel={3}
            title={`No recent captures match "${query.trim()}"`}
            action={
              <>
                <Button
                  type="button"
                  variant="link"
                  size="xs"
                  className="h-auto text-small whitespace-normal break-words text-foreground underline"
                  onClick={() => navigate({ kind: 'browse', q: query.trim() })}
                >
                  {`Search the server for "${query.trim()}"`}
                </Button>
                <Button
                  type="button"
                  variant="link"
                  size="xs"
                  className="text-small text-foreground underline"
                  onClick={() => {
                    setQuery('');
                    field.current?.focus();
                  }}
                >
                  Clear search
                </Button>
              </>
            }
          >
            Only your latest captures are listed here.
          </EmptyState>
        ) : (
          <>
            {groups.others.map(({ origin, rows }) => {
              const host = hostOf(origin);
              return (
                <Group
                  key={origin}
                  title={`Queued for ${host}`}
                  note={`These captures belong to ${host}. They stay queued and send when you switch to ${host}.${
                    activeHost ? ` Nothing is sent to ${activeHost}.` : ''
                  }`}
                >
                  {rows.map((row) => (
                    <Row key={row.key} row={row} otherHost={host} {...rowProps} />
                  ))}
                </Group>
              );
            })}
            {groups.others.length > 0
              ? (groups.today.length > 0 || groups.earlier.length > 0) && (
                  <Group title={activeHost ? `Active server: ${activeHost}` : 'Active server'}>
                    {activeRows([...groups.today, ...groups.earlier])}
                  </Group>
                )
              : (
                  <>
                    {groups.today.length > 0 && <Group title="Today">{activeRows(groups.today)}</Group>}
                    {groups.earlier.length > 0 && <Group title="Earlier">{activeRows(groups.earlier)}</Group>}
                  </>
                )}
          </>
        )}
      </>
    );
  }

  return (
    <TooltipProvider>
      <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-3">
        <h2 id={headingId} ref={heading} tabIndex={-1} className="sr-only">
          Recent captures
        </h2>
        {/* Always mounted, so a screen reader hears what a search leaves. */}
        <p role="status" aria-label="Search results" className="sr-only">
          {searching && !recent.isLoading
            ? shown.length === 0
              ? `No recent captures match "${query.trim()}"`
              : `${shown.length} ${shown.length === 1 ? 'capture' : 'captures'} shown`
            : ''}
        </p>
        {recent.serverError != null && (
          <p role="status" aria-label="Server list" className="text-label text-muted-foreground">
            {describeError(recent.serverError)}
          </p>
        )}
        {recent.failure && (
          <Alert variant="destructive">
            <AlertDescription>{recent.failure}</AlertDescription>
          </Alert>
        )}
        {body}
      </section>
    </TooltipProvider>
  );
}
