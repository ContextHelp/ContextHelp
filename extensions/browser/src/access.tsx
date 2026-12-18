// Host access for the server origin. No mode grants it at install: the
// origin is an optional host (covered by `<all_urls>`), requested when the
// user saves or tests the connection. Chrome exempts granted origins from
// CORS. The optional `tabs` grant is requested when the user turns lookups on
// and given back when they go off. `scripting` and a site's host access are
// requested by the side panel when the user clips that site.
import { useMemo } from 'react';
import { useGranted } from '@exo/adapter-react/permissions';
import { detectPermissions, permissions } from '@exo/permissions';
import type { PermissionsLike } from '@exo/types';
import { serverPattern } from './origin';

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

/**
 * Ask for the runtime `tabs` grant lookups need to read the tab's address;
 * call directly from the click handler that turns lookups on.
 */
export function ensureTabsAccess(): Promise<boolean> {
  return permissions.api('tabs').ensure({ reason: 'Show what your ctxt server knows about the page you are on' });
}

/**
 * Ask for `scripting` and host access for the site of `url` in one prompt:
 * what the first clip of a site needs (ADR-092 rule 12). Call first
 * thing in the click handler: the request is made before anything is
 * awaited (Firefox drops the user action after an await, so no contains()
 * check runs first; a held grant resolves true with no prompt). False, with
 * nothing asked, for a URL with no host pattern. The worker only checks.
 */
export function requestClipAccess(url: string, seam: PermissionsLike = detectPermissions()): Promise<boolean> {
  const site = serverPattern(url);
  if (site === null || !seam.request) return Promise.resolve(false);
  return seam.request({ permissions: ['scripting'], origins: [site] });
}

/** Give the `tabs` grant back once lookups are off; a failure leaves it held, lookups stay off. */
export function revokeTabsAccess(): Promise<void> {
  return permissions.api('tabs').revoke();
}

/** The tabs grant as turnOnLookups sees it: whether it is held, and giving it back. */
export interface LookupsGrant {
  held: () => Promise<boolean>;
  revoke: () => Promise<void>;
}

/** The tabs grant through the permissions handle. */
export const tabsGrant: LookupsGrant = {
  held: () => permissions.api('tabs').granted(),
  revoke: revokeTabsAccess,
};

/**
 * Turn lookups on from a click outside the options (the side panel's
 * Page tab): the `tabs` grant is asked first, then the setting saved.
 * Nothing is saved when the grant is refused; resolves whether it was.
 * When the save fails, a grant this click gave is given back (one held
 * before stays) and the save error is rethrown. Whether it was held is
 * read before the ask, with nothing awaited first, so the click still
 * counts as the user's action.
 */
export async function turnOnLookups(
  ask: () => Promise<boolean>,
  save: (patch: { lookupsEnabled: true }) => Promise<unknown>,
  grant?: LookupsGrant,
): Promise<boolean> {
  // Unknown counts as held: a grant that may predate the click is never taken back.
  const before = grant?.held().catch(() => true);
  if (!(await ask())) return false;
  try {
    await save({ lookupsEnabled: true });
  } catch (err) {
    if (grant && !(await before)) await grant.revoke().catch(() => undefined);
    throw err;
  }
  return true;
}
