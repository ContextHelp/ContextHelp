import { useQuery } from '@tanstack/react-query';
import { useCallback } from 'react';
import { keys } from './keys';
import { useData } from './provider';
import { NotSupported, type ConnectionState } from './source';
import { useSession, type Loadable } from './hooks';

/** How long a connection test answers for. */
export const CONNECTION_TTL_MS = 30_000;

function loadable<T>(q: { data: T | undefined; isLoading: boolean; error: unknown }, supported: boolean): Loadable<T> {
  return { data: q.data, isLoading: supported && q.isLoading, error: supported ? q.error : null, supported };
}

/**
 * The saved server and token as the connection test finds them; unsupported
 * without a test. Kept per saved server, so a new server never shows the old
 * one's answer. However many views ask, one test answers for 30 s; a
 * settings change (and `useRetestConnection`) tests again at once.
 */
export function useConnection(): Loadable<ConnectionState> {
  const { source, client } = useData();
  const session = useSession();
  const test = source.connection?.test;
  const q = useQuery(
    {
      // Per address: two servers may share a name.
      queryKey: keys.connection(session.serverOrigin ?? session.server),
      queryFn: () => (test ? source.connection!.test() : Promise.reject(new NotSupported('connection test'))),
      staleTime: CONNECTION_TTL_MS,
      enabled: !!test && !session.isLoading,
    },
    client,
  );
  return loadable(q, !!test);
}

/** Tests the connection again now, for every view (settings closed: the token may be fixed). */
export function useRetestConnection(): () => void {
  const { client } = useData();
  return useCallback(() => void client.invalidateQueries({ queryKey: keys.connection() }), [client]);
}

/**
 * Whether the saved token is the server owner's. False until known, when
 * the source cannot tell, and when the check fails: the restricted wording
 * is true for every caller.
 */
export function useIsOwner(): boolean {
  const { source, client } = useData();
  const isOwner = source.caller?.isOwner;
  const q = useQuery(
    {
      queryKey: keys.owner(),
      queryFn: () => source.caller!.isOwner(),
      enabled: !!isOwner,
      retry: false,
    },
    client,
  );
  return q.data === true;
}
