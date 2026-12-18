import { QueryClient } from '@tanstack/react-query';
import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import type { EventFeed, RelayedEvent } from './events';
import { keys, knowledgeKey } from './keys';
import { isNotSupported, type KnowledgeSource, type SourceChange } from './source';

interface DataContextValue {
  source: KnowledgeSource;
  client: QueryClient;
}

const DataContext = createContext<DataContextValue | null>(null);

/** Query defaults for extension pages: the worker owns truth, so cache briefly. */
export function createDataClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 0,
        refetchOnWindowFocus: false,
        // A missing feature or a refused token does not get better on retry.
        retry: (n, e) =>
          n < 1 && !isNotSupported(e) && (e as { kind?: string })?.kind !== 'unauthorized',
      },
    },
  });
}

/**
 * Which cache entries a relayed server event makes stale. Job events also
 * moved local captures: the worker applied them before relaying. A
 * resync may have missed any event, so it refreshes all of them.
 */
export function invalidationFor(e: RelayedEvent): ReadonlyArray<readonly unknown[]> {
  switch (e.kind) {
    case 'object.ingested':
    case 'object.updated':
      return [knowledgeKey, keys.pages()];
    case 'job.completed':
    case 'job.failed':
      return [keys.jobs(), keys.captures()];
    case 'resync':
      return [knowledgeKey, keys.pages(), keys.jobs(), keys.captures()];
  }
}

function changeKeys(c: SourceChange): ReadonlyArray<readonly unknown[]> {
  switch (c.kind) {
    case 'session':
      // A settings change may be a new server or token: test the connection again.
      return [keys.session(), keys.connection()];
    case 'captures':
      return [keys.captures()];
    case 'jobs':
      return [keys.jobs()];
    case 'page':
      return [keys.pages()];
  }
}

export interface DataProviderProps {
  source: KnowledgeSource;
  /** The page's event feed; may be shared with other providers and modules. */
  events?: EventFeed;
  /** Defaults to a client owned by this provider. */
  client?: QueryClient;
  children: ReactNode;
}

/**
 * Data for one subtree: its own cache over one source. Several providers can
 * live on one page (each subtree reads its nearest), and the provider does
 * not take over the page's own react-query client.
 */
export function DataProvider({ source, events, client: given, children }: DataProviderProps) {
  const [own] = useState(createDataClient);
  const client = given ?? own;

  useEffect(() => {
    if (!events) return;
    return events.subscribe((e) => {
      for (const queryKey of invalidationFor(e)) void client.invalidateQueries({ queryKey });
    });
  }, [events, client]);

  useEffect(
    () =>
      source.subscribe?.((c) => {
        for (const queryKey of changeKeys(c)) void client.invalidateQueries({ queryKey });
      }),
    [source, client],
  );

  return <DataContext.Provider value={{ source, client }}>{children}</DataContext.Provider>;
}

export function useData(): DataContextValue {
  const ctx = useContext(DataContext);
  if (!ctx) throw new Error('data hooks must be used inside a DataProvider');
  return ctx;
}
