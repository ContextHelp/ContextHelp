// Host access for the server origin. Production declares the origin as a
// required host permission, granted at install, and has no runtime request.
// Other modes let the user pick a server, so access is requested at runtime
// (an optional grant). exo folds `mode === 'production'` at build time and
// skips the dead branch, and a module-scope helper referenced only from dead
// code is skipped too, so `CustomServerAccess` (the only caller of the dynamic
// `permissions.host(...)`) neither ships nor needs an optional declaration in
// production.
import { useMemo } from 'react';
import { useGranted } from '@exo/adapter-react/permissions';
import { mode } from '@exo/cli/env';
import { permissions } from '@exo/permissions';

function CustomServerAccess({ pattern }: { pattern: string }) {
  const handle = useMemo(() => permissions.host(pattern), [pattern]);
  const granted = useGranted(handle);
  return <>{granted ? 'Access to this server is allowed.' : 'Access is requested when you save.'}</>;
}

/** Whether the browser currently lets the extension reach the server origin. */
export function AccessState({ pattern }: { pattern: string }) {
  return mode === 'production' ? (
    <>Access to this server is granted when the extension is installed.</>
  ) : (
    <CustomServerAccess pattern={pattern} />
  );
}

/** Ask for access to `pattern`; call directly from the click handler. */
export function ensureAccess(pattern: string): Promise<boolean> {
  return mode === 'production'
    ? Promise.resolve(true)
    : permissions.host(pattern).ensure({ reason: 'Send captures to your ctxt server' });
}
