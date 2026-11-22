// Runtime host access for a user-chosen server. Used by builds that allow a
// custom server (development, staging); the production build swaps in
// ./fixed.tsx, because exo derives an optional grant for every dynamic
// `permissions.host(...)` call and production declares none.
import { useMemo } from 'react';
import { useGranted } from '@exo/adapter-react/permissions';
import { permissions } from '@exo/permissions';

/** Whether the browser currently lets the extension reach the server origin. */
export function AccessState({ pattern }: { pattern: string }) {
  const handle = useMemo(() => permissions.host(pattern), [pattern]);
  const granted = useGranted(handle);
  return <>{granted ? 'Access to this server is allowed.' : 'Access is requested when you save.'}</>;
}

/** Ask for access to `pattern`; call directly from the click handler. */
export function ensureAccess(pattern: string): Promise<boolean> {
  return permissions.host(pattern).ensure({ reason: 'Send captures to your ctxt server' });
}
