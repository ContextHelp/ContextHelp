// Host access for the server origin. Production declares the origin as a
// required host permission, granted at install, and has no runtime request.
// Other modes let the user pick a server, so access is requested at runtime
// (an optional grant). exo folds `mode === 'production'` at build time and
// the scanner skips the dead branch, so the dynamic `permissions.host(...)`
// calls neither ship nor need an optional declaration in production. The
// calls must sit lexically inside the non-production branch: the scanner
// folds if/else and ternaries, not early returns or helper functions.
import { useMemo } from 'react';
import { useGranted } from '@exo/adapter-react/permissions';
import { mode } from '@exo/cli/env';
import { permissions } from '@exo/permissions';

/** Whether the browser currently lets the extension reach the server origin. */
export function AccessState({ pattern }: { pattern: string }) {
  if (mode === 'production') {
    return <>Access to this server is granted when the extension is installed.</>;
  } else {
    // `mode` is a build-time constant, so the hook order never changes.
    // eslint-disable-next-line react-hooks/rules-of-hooks
    const handle = useMemo(() => permissions.host(pattern), [pattern]);
    // eslint-disable-next-line react-hooks/rules-of-hooks
    const granted = useGranted(handle);
    return <>{granted ? 'Access to this server is allowed.' : 'Access is requested when you save.'}</>;
  }
}

/** Ask for access to `pattern`; call directly from the click handler. */
export function ensureAccess(pattern: string): Promise<boolean> {
  return mode === 'production'
    ? Promise.resolve(true)
    : permissions.host(pattern).ensure({ reason: 'Send captures to your ctxt server' });
}
