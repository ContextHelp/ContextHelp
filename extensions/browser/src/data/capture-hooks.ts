import { useQuery } from '@tanstack/react-query';
import { keys } from './keys';
import { useData } from './provider';
import { NotSupported, type ConnectionState } from './source';
import type { Loadable } from './hooks';

/** How long a connection test answers for (FR-15 header). */
export const CONNECTION_TTL_MS = 30_000;

function loadable<T>(q: { data: T | undefined; isLoading: boolean; error: unknown }, supported: boolean): Loadable<T> {
  return { data: q.data, isLoading: supported && q.isLoading, error: supported ? q.error : null, supported };
}

/**
 * The saved server and token as the connection test finds them, tested at
 * most once per 30 s however many views ask; unsupported without a test.
 */
export function useConnection(): Loadable<ConnectionState> {
  const { source, client } = useData();
  const test = source.connection?.test;
  const q = useQuery(
    {
      queryKey: keys.connection(),
      queryFn: () => (test ? source.connection!.test() : Promise.reject(new NotSupported('connection test'))),
      staleTime: CONNECTION_TTL_MS,
      enabled: !!test,
    },
    client,
  );
  return loadable(q, !!test);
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
