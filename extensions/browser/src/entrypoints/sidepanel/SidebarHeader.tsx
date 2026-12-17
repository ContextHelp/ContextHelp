import { useEffect, useState } from 'react';
import { useConnection } from '../../data/capture-hooks';
import { useProfiles, useSession } from '../../data/hooks';
import type { ConnectionState } from '../../data/source';
import { followHandoffOf, type SwitcherStore } from '../../routes/handoff';
import { BUILD } from '../../settings';
import { ProfileSwitcher, type HealthTone } from '../../ui/composites/ProfileSwitcher';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';
import { Skeleton } from '../../ui/primitives/skeleton';

/** The header's health per connection state; the label is read out with the profile. */
export const HEALTH: Record<ConnectionState | 'checking' | 'unknown', { tone: HealthTone; label: string }> = {
  connected: { tone: 'ok', label: 'Connected' },
  unreachable: { tone: 'error', label: 'Server unreachable' },
  unauthorized: { tone: 'warn', label: 'Not authorized' },
  'no-access': { tone: 'error', label: 'No access to the server' },
  error: { tone: 'error', label: 'Server error' },
  checking: { tone: 'unknown', label: 'Checking connection' },
  unknown: { tone: 'unknown', label: 'Connection unknown' },
};

/** What a bad connection asks of the user, shown under the header with a way to options. */
const FIX: Partial<Record<ConnectionState, string>> = {
  unreachable: 'Cannot reach the server.',
  unauthorized: 'The server rejected the API token.',
  'no-access': 'This extension is not allowed to access the server.',
  error: 'The server answered with an error.',
};

export interface SidebarHeaderProps {
  /** Where the worker leaves the switch-profile command's request for this sidebar. */
  switcher: SwitcherStore;
  /** This sidebar's window; undefined when unknown. */
  windowId: number | undefined;
  /** The switch-profile shortcut as the browser shows it; empty: none assigned. */
  shortcut?: string;
  openOptions: () => void;
}

/**
 * The sidebar's header, over every screen: the session's
 * profile in the switcher (profiles from the server, the options default
 * marked) carrying the connection health, tested at most every 30 s.
 * Clicking it or the switch-profile command opens the list; picking
 * switches the session's profile. Unreachable or unauthorized say so, with
 * a way to options.
 */
export function SidebarHeader({ switcher, windowId, shortcut, openOptions }: SidebarHeaderProps) {
  const profiles = useProfiles();
  const session = useSession();
  const conn = useConnection();
  const [open, setOpen] = useState(false);
  useEffect(() => followHandoffOf(switcher, windowId, () => setOpen(true)), [switcher, windowId]);
  const state = !conn.supported || conn.error ? 'unknown' : (conn.data ?? 'checking');
  const fix = conn.data && FIX[conn.data];
  const loading = profiles.isLoading || session.isLoading;
  return (
    <header className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 items-center gap-2">
        {loading ? (
          <Skeleton role="status" aria-label="Loading" className="h-8 flex-1" />
        ) : (
          <ProfileSwitcher
            profiles={profiles.data ?? []}
            active={session.activeProfile}
            defaultProfile={session.defaultProfile}
            onSelect={(slug) => void session.setActiveProfile(slug)}
            {...(session.makeDefault ? { onMakeDefault: (slug: string) => void session.makeDefault!(slug) } : {})}
            health={HEALTH[state]}
            shortcut={shortcut}
            open={open}
            onOpenChange={setOpen}
            className="flex-1"
          />
        )}
        {BUILD.badge && <Badge variant="secondary">{BUILD.badge}</Badge>}
      </div>
      {fix && (
        <Alert variant="destructive">
          <AlertDescription className="flex flex-wrap items-center gap-2">
            {fix}
            <Button type="button" variant="outline" size="sm" onClick={openOptions}>
              Open options
            </Button>
          </AlertDescription>
        </Alert>
      )}
    </header>
  );
}
