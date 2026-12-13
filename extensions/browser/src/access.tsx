// Host access for the server origin. No mode grants it at install: the
// origin is an optional host (covered by `<all_urls>`), requested when the
// user saves or tests the connection. Chrome exempts granted origins from
// CORS.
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
