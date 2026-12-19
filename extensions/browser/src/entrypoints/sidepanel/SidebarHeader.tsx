import type { Ref, SVGProps } from 'react';
import { useConnection } from '../../data/capture-hooks';
import { useSession } from '../../data/hooks';
import type { ConnectionState } from '../../data/source';
import { BUILD } from '../../settings';
import { IconButton } from '../../ui/composites/IconButton';
import { cn } from '../../ui/lib/cn';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';

/** The settings glyph as the design draws it: a small circle with eight rays. */
function GearIcon({ strokeWidth = 2, ...props }: SVGProps<SVGSVGElement> & { strokeWidth?: number | string }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={strokeWidth} strokeLinecap="round" strokeLinejoin="round" {...props}>
      <circle cx="12" cy="12" r="3" />
      <path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M19.1 4.9L17 7M7 17l-2.1 2.1" />
    </svg>
  );
}

type Health = 'ok' | 'pending' | 'error' | 'unknown';

/** The pill's word per connection state, beside the server's name; none while the health is unknown. */
export const HEALTH: Record<ConnectionState | 'checking' | 'unknown', { health: Health; word: string }> = {
  connected: { health: 'ok', word: 'online' },
  checking: { health: 'pending', word: 'connecting…' },
  unreachable: { health: 'error', word: 'unreachable' },
  unauthorized: { health: 'error', word: 'token rejected' },
  'no-access': { health: 'error', word: 'no access' },
  error: { health: 'error', word: 'server error' },
  unknown: { health: 'unknown', word: '' },
};

/** The pill without a server name or a state to give. */
const UNKNOWN = 'connection unknown';

const DOT: Record<Health, string> = {
  ok: 'bg-success',
  pending: 'bg-warning',
  error: 'bg-destructive',
  unknown: 'bg-muted-foreground',
};

/** What a bad connection asks of the user, shown under the header with a way to options. */
const FIX: Partial<Record<ConnectionState, string>> = {
  unreachable: 'Cannot reach the server.',
  unauthorized: 'The server rejected the API token.',
  'no-access': 'This extension is not allowed to access the server.',
  error: 'The server answered with an error.',
};

/**
 * The saved server and how it answers: a dot, the server's name (one
 * line, cut with an ellipsis, the whole name on hover) and a word for its
 * state, in the error colours when it fails. A status: a change is read out
 * whole, the server with its state. "No server" only while none is saved; a
 * server that cannot be named (or a session that cannot be read) is
 * "connection unknown".
 */
function StatusPill({
  server,
  unknown,
  state,
}: {
  server: string | null;
  unknown: boolean;
  state: ConnectionState | 'checking' | 'unknown';
}) {
  const { health, word } = server ? HEALTH[state] : HEALTH.unknown;
  const name = server ?? (unknown ? UNKNOWN : 'No server');
  const failing = health === 'error';
  return (
    <p
      role="status"
      aria-atomic="true"
      data-tone={failing ? 'error' : 'neutral'}
      className={cn(
        'flex min-w-0 items-center gap-2 rounded-full border px-2.5 py-1.5',
        failing ? 'border-destructive-border bg-destructive-bg' : 'border-border',
      )}
    >
      <span aria-hidden data-health={health} className={cn('size-2 shrink-0 rounded-full', DOT[health])} />
      {/* Read out whole: "Server example.test, online". */}
      {(server || unknown) && <span className="sr-only">Server </span>}
      <span title={name} className="min-w-0 truncate text-small/4 font-semibold text-foreground">
        {name}
      </span>
      {server && <span className="sr-only">, </span>}
      {server && word && (
        <span className={cn('shrink-0 text-label', failing ? 'font-medium text-destructive' : 'text-muted-foreground')}>
          {word}
        </span>
      )}
      {server && !word && <span className="sr-only">{UNKNOWN}</span>}
    </p>
  );
}

export interface SidebarHeaderProps {
  /** Opens settings in the panel: the gear, and the way out of a bad connection. */
  openSettings: () => void;
  /** Whether settings show in place of the view: the header is not drawn then, only a bad connection's alert. */
  settingsOpen: boolean;
  /** The gear, for focus to go back to when what opened settings is gone. */
  gearRef?: Ref<HTMLButtonElement>;
}

/**
 * The panel's header, over every screen but settings: the mark, the server
 * pill (the saved server and how its connection test answers) and the
 * gear, which opens settings. While settings show it is not drawn (their
 * Back bar tops the panel, as designed); a bad connection still says so
 * there, with no way to settings. A bad connection says so under the
 * header, with a way to settings.
 */
export function SidebarHeader({ openSettings, settingsOpen, gearRef }: SidebarHeaderProps) {
  const session = useSession();
  const conn = useConnection();
  const state = !conn.supported || conn.error ? 'unknown' : (conn.data ?? 'checking');
  const fix = conn.data && FIX[conn.data];
  const alert = fix && (
    <Alert variant="destructive" className="rounded-none border-x-0 border-t-0">
      <AlertDescription className="flex flex-wrap items-center gap-2">
        {fix}
        {/* Settings already show while they are open: no way to them here then. */}
        {!settingsOpen && (
          <Button type="button" variant="outline" size="sm" onClick={() => openSettings()}>
            Open settings
          </Button>
        )}
      </AlertDescription>
    </Alert>
  );
  if (settingsOpen) return alert || null;
  return (
    <header className="flex min-w-0 flex-col">
      <div className="flex min-w-0 items-center gap-2 border-b border-border px-4 py-2.5">
        <span
          role="img"
          aria-label="ctxt"
          className="flex size-[26px] shrink-0 items-center justify-center rounded-[7px] bg-primary text-small/4 font-extrabold text-primary-foreground"
        >
          <span aria-hidden>c</span>
        </span>
        {!session.isLoading && <StatusPill server={session.server} unknown={session.serverUnknown} state={state} />}
        {BUILD.badge && <Badge variant="secondary">{BUILD.badge}</Badge>}
        <IconButton
          ref={gearRef}
          icon={GearIcon}
          label="Settings"
          hollow
          onClick={() => openSettings()}
          className="-my-0.5 -mr-0.5 ml-auto"
        />
      </div>
      {alert}
    </header>
  );
}
