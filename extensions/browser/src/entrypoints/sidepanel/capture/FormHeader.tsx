import { useConnection } from '../../../data/capture-hooks';
import { useProfiles } from '../../../data/hooks';
import type { ConnectionState } from '../../../data/source';
import { BUILD } from '../../../settings';
import { ProfileSwitcher, type HealthTone } from '../../../ui/composites/ProfileSwitcher';
import { Alert, AlertDescription } from '../../../ui/primitives/alert';
import { Badge } from '../../../ui/primitives/badge';
import { Button } from '../../../ui/primitives/button';
import { Skeleton } from '../../../ui/primitives/skeleton';

/** FR-15: the header's health per connection state; the label is read out with the profile. */
export const HEALTH: Record<ConnectionState | 'checking' | 'unknown', { tone: HealthTone; label: string }> = {
  connected: { tone: 'ok', label: 'Connected' },
  unreachable: { tone: 'error', label: 'Server unreachable' },
  unauthorized: { tone: 'warn', label: 'Not authorized' },
  checking: { tone: 'unknown', label: 'Checking connection' },
  unknown: { tone: 'unknown', label: 'Connection unknown' },
};

/** What a bad connection asks of the user, shown under the header with a way to options. */
const FIX: Partial<Record<ConnectionState, string>> = {
  unreachable: 'Cannot reach the server.',
  unauthorized: 'The server rejected the API token.',
};

export interface FormHeaderProps {
  /** The profile this capture goes into; null: none set. */
  profile: string | null;
  onProfile: (slug: string) => void;
  openOptions: () => void;
}

/**
 * Header of the capture form: the profile picker (profiles from the server,
 * the default from options preselected) carrying the connection health,
 * tested at most every 30 s; unreachable or unauthorized say so, with a way
 * to options.
 */
export function FormHeader({ profile, onProfile, openOptions }: FormHeaderProps) {
  const profiles = useProfiles();
  const conn = useConnection();
  const state = !conn.supported || conn.error ? 'unknown' : (conn.data ?? 'checking');
  const fix = conn.data && FIX[conn.data];
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 items-center gap-2">
        {profiles.isLoading ? (
          <Skeleton role="status" aria-label="Loading" className="h-8 flex-1" />
        ) : (
          <ProfileSwitcher
            profiles={profiles.data ?? []}
            active={profile}
            onSelect={onProfile}
            health={HEALTH[state]}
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
    </div>
  );
}
