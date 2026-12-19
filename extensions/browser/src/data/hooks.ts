import { useInfiniteQuery, useMutation, useQueries, useQuery } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { describeError } from '../api/errors';
import { isLimitReached } from '../services/contracts';
import { mergeRecent, type RecentRow } from './recent';
import type { EntitySummary, Job, KnowledgeObject, Profile } from '../api/types';
import { keys } from './keys';
import { useData } from './provider';
import {
  NotSupported,
  isNotSupported,
  type BacklinksPage,
  type CaptureSummary,
  type KnowledgeList,
  type PageCapturesView,
  type PageView,
  type RelatedView,
  type SpreadView,
  type SearchPage,
  type Session,
} from './source';

/** Common result shape: `supported` false means hide the feature, not show an error. */
export interface Loadable<T> {
  data: T | undefined;
  isLoading: boolean;
  error: unknown;
  supported: boolean;
}

function loadable<T>(q: { data: T | undefined; isLoading: boolean; error: unknown }): Loadable<T> {
  const unsupported = isNotSupported(q.error);
  return {
    data: q.data,
    isLoading: q.isLoading,
    error: unsupported ? null : q.error,
    supported: !unsupported,
  };
}

export interface SessionState {
  /** The profile captures and reads use (picked this session, else the options default); null: neither. */
  activeProfile: string | null;
  /** The options default, when the source knows it. */
  defaultProfile: string | null;
  /** The options default could not be read (no value to show). */
  defaultUnreadable: boolean;
  /** The saved server as the panel names it (its instance name, else its host and port); null: none known. */
  server: string | null;
  /** No name, yet a server may be saved: the source says so, or the session could not be read. */
  serverUnknown: boolean;
  /** True until the session is read; profile-scoped hooks wait for it. */
  isLoading: boolean;
  /** Origin of the active server; null while unknown. */
  serverOrigin: string | null;
  setActiveProfile(slug: string | null): Promise<void>;
  /** Save a profile as the options default; absent when the source cannot. */
  makeDefault?: (slug: string) => Promise<void>;
}

/**
 * The session's active profile, shared by every page through the source.
 * Switching it moves every profile-scoped read (search, this page, objects,
 * entities, lists) to a cache entry keyed by the new profile, so they are
 * read again with it; captures sent from then on name it.
 */
export function useSession(): SessionState {
  const { source, client } = useData();
  const q = useQuery({ queryKey: keys.session(), queryFn: () => source.session.get() }, client);
  const reread = () => client.invalidateQueries({ queryKey: keys.session() });
  const set = useMutation(
    {
      mutationFn: (slug: string | null) => source.session.setActiveProfile(slug),
      onSuccess: (_, slug) => {
        client.setQueryData<Session>(keys.session(), (old) => ({ ...old, activeProfile: slug }));
        void reread();
      },
    },
    client,
  );
  const makeDefault = source.session.makeDefault;
  const saveDefault = useMutation(
    {
      mutationFn: (slug: string) => source.session.makeDefault!(slug),
      onSuccess: (_, slug) => {
        client.setQueryData<Session>(keys.session(), (old) => ({ activeProfile: null, ...old, defaultProfile: slug, defaultUnreadable: false }));
        void reread();
      },
    },
    client,
  );
  return {
    activeProfile: q.data?.activeProfile ?? null,
    defaultProfile: q.data?.defaultProfile ?? null,
    defaultUnreadable: q.data?.defaultUnreadable === true,
    server: q.data?.server ?? null,
    serverUnknown: !q.data?.server && (q.data?.serverUnknown === true || q.isError),
    isLoading: q.isLoading,
    serverOrigin: q.data?.serverOrigin ?? null,
    setActiveProfile: async (slug) => void (await set.mutateAsync(slug)),
    ...(makeDefault ? { makeDefault: (slug: string) => saveDefault.mutateAsync(slug) } : {}),
  };
}

/**
 * The profile the next capture goes into, for any capture list (the form's
 * footer, a pending list): the session's active profile; null when neither
 * a session pick nor an options default exists (the server's default).
 */
export function useActiveProfile(): { profile: string | null; unreadable: boolean; isLoading: boolean } {
  const s = useSession();
  return { profile: s.activeProfile, unreadable: s.activeProfile === null && s.defaultUnreadable, isLoading: s.isLoading };
}

/** Explicit profile, else the session's; `ready` false while the session loads. */
function useProfile(explicit: string | null | undefined): { profile: string | null; ready: boolean } {
  const session = useSession();
  if (explicit !== undefined) return { profile: explicit, ready: true };
  return { profile: session.activeProfile, ready: !session.isLoading };
}

/**
 * Loading for a read that `wanted` to run: its own fetch, or the session
 * it waits on. A read held back by the session has not run, so it is not
 * empty and its empty state must not show.
 */
function loading(query: { isLoading: boolean }, wanted: boolean, ready: boolean): boolean {
  return query.isLoading || (wanted && !ready);
}

export function useProfiles(): Loadable<Profile[]> {
  const { source, client } = useData();
  return loadable(useQuery({ queryKey: keys.profiles(), queryFn: () => source.profiles() }, client));
}

export interface SearchOptions {
  profile?: string | null;
  limit?: number;
  facets?: Record<string, string[]>;
  sort?: string;
}

/** Rows of a paged read, the pages loaded so far joined. */
export interface PagedLoadable<T> extends Loadable<T[]> {
  hasMore: boolean;
  fetchMore(): void;
}

export interface SearchState extends PagedLoadable<KnowledgeObject> {
  total: number | undefined;
}

/** Search results for `q` (empty: no request), paged by cursor. */
export function useSearch(q: string, opts: SearchOptions = {}): SearchState {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  const { limit = 20, facets, sort } = opts;
  const query = useInfiniteQuery(
    {
      queryKey: keys.search(profile, q, { limit, facets, sort }),
      queryFn: ({ pageParam }) =>
        source.search(q, { profile, limit, facets, sort, cursor: pageParam }),
      initialPageParam: undefined as string | undefined,
      getNextPageParam: (last: SearchPage) => last.cursor,
      enabled: ready && q.trim() !== '',
    },
    client,
  );
  const pages = query.data?.pages;
  return {
    ...loadable({
      data: pages?.flatMap((p) => p.items),
      isLoading: loading(query, q.trim() !== '', ready),
      error: query.error,
    }),
    total: pages?.[0]?.total,
    hasMore: query.hasNextPage,
    fetchMore: () => void query.fetchNextPage(),
  };
}

export function useObject(id: string | null, opts: { profile?: string | null } = {}): Loadable<KnowledgeObject> {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  return loadable(
    useQuery(
      {
        queryKey: keys.object(profile, id ?? ''),
        queryFn: () => source.objects.get(id!),
        enabled: ready && !!id,
      },
      client,
    ),
  );
}

export interface EntityState extends Loadable<EntitySummary> {
  backlinks: PagedLoadable<KnowledgeObject>;
}

/** An entity and the objects linking to it, paged by cursor. */
export function useEntity(slug: string | null, opts: { profile?: string | null } = {}): EntityState {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  const enabled = ready && !!slug;
  const entity = useQuery(
    { queryKey: keys.entity(profile, slug ?? ''), queryFn: () => source.entities.get(slug!), enabled },
    client,
  );
  const backlinks = useInfiniteQuery(
    {
      queryKey: keys.backlinks(profile, slug ?? ''),
      queryFn: ({ pageParam }) => source.entities.backlinks(slug!, { cursor: pageParam }),
      initialPageParam: undefined as string | undefined,
      getNextPageParam: (last: BacklinksPage) => last.cursor,
      enabled,
    },
    client,
  );
  return {
    ...loadable({ data: entity.data, isLoading: loading(entity, !!slug, ready), error: entity.error }),
    backlinks: {
      ...loadable({
        data: backlinks.data?.pages.flatMap((p) => p.items),
        isLoading: loading(backlinks, !!slug, ready),
        error: backlinks.error,
      }),
      hasMore: backlinks.hasNextPage,
      fetchMore: () => void backlinks.fetchNextPage(),
    },
  };
}

export interface ListState extends Loadable<Pick<KnowledgeList, 'id' | 'title'>> {
  items: PagedLoadable<KnowledgeObject>;
}

/** A saved list and its objects, paged by cursor; unsupported until the server has lists. */
export function useList(id: string | null, opts: { profile?: string | null } = {}): ListState {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  const query = useInfiniteQuery(
    {
      queryKey: keys.list(profile, id ?? ''),
      queryFn: ({ pageParam }) => source.lists.get(id!, { cursor: pageParam }),
      initialPageParam: undefined as string | undefined,
      getNextPageParam: (last: KnowledgeList) => last.cursor,
      enabled: ready && !!id,
    },
    client,
  );
  const first = query.data?.pages[0];
  const state = loadable({
    data: query.data?.pages.flatMap((p) => p.items),
    isLoading: loading(query, !!id, ready),
    error: query.error,
  });
  return {
    data: first && { id: first.id, title: first.title },
    isLoading: state.isLoading,
    error: state.error,
    supported: state.supported,
    items: { ...state, hasMore: query.hasNextPage, fetchMore: () => void query.fetchNextPage() },
  };
}

/**
 * The active tab's page: why it was not looked up, or what the
 * server holds for it. Unsupported while the source has no such read.
 * Read again when the tab changes (source change `page`), on a profile
 * switch (a new cache entry) and on object events.
 */
export function useThisPage(opts: { profile?: string | null } = {}): Loadable<PageView> {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  return loadable(
    useQuery(
      {
        queryKey: keys.thisPage(profile),
        queryFn: () => (source.thisPage ? source.thisPage.view({ profile }) : Promise.reject(new NotSupported('this page'))),
        enabled: ready,
      },
      client,
    ),
  );
}

/** Objects related to the page's object by its mentions; none read without an object. */
export function usePageRelated(objectId: string | null, opts: { profile?: string | null } = {}): Loadable<RelatedView> {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  return loadable(
    useQuery(
      {
        queryKey: keys.pageRelated(profile, objectId),
        queryFn: () =>
          source.thisPage
            ? source.thisPage.related({ profile, objectId: objectId! })
            : Promise.reject(new NotSupported('this page')),
        enabled: ready && !!objectId,
      },
      client,
    ),
  );
}

/**
 * The highlight captures of the active tab's page, with what is not shown;
 * read again with the page sections.
 */
export function usePageCaptures(opts: { profile?: string | null } = {}): Loadable<PageCapturesView> {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  return loadable(
    useQuery(
      {
        queryKey: keys.pageCaptures(profile),
        queryFn: () => (source.thisPage ? source.thisPage.captures({ profile }) : Promise.reject(new NotSupported('this page'))),
        enabled: ready,
      },
      client,
    ),
  );
}

/**
 * The stance spread for each of `slugs`, mentions of the page's object,
 * in order; nothing read without an object.
 */
export function useStanceSpreads(objectId: string | null, slugs: readonly string[], opts: { profile?: string | null } = {}): Loadable<SpreadView>[] {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  const results = useQueries(
    {
      queries: slugs.map((slug) => ({
        queryKey: keys.pageSpread(profile, objectId ?? '', slug),
        queryFn: () =>
          source.thisPage
            ? source.thisPage.stanceSpread({ profile, objectId: objectId!, slug })
            : Promise.reject(new NotSupported('this page')),
        enabled: ready && !!objectId,
      })),
    },
    client,
  );
  return results.map((q) => loadable(q));
}

/**
 * The server's UI link, or null: asked once per page session and server
 * (never stale, never collected, not retried), so the panel probes `/ui/`
 * once for each server it is pointed at; a server change asks again.
 */
export function useUiLink(): string | null {
  const { source, client } = useData();
  const { serverOrigin, isLoading } = useSession();
  const q = useQuery(
    {
      queryKey: keys.uiLink(serverOrigin),
      enabled: !isLoading,
      queryFn: () => (source.uiLink ? source.uiLink() : Promise.resolve(null)),
      staleTime: Infinity,
      gcTime: Infinity,
      retry: false,
    },
    client,
  );
  return q.data ?? null;
}

/** Local captures (every state), newest first as the source returns them. */
export function useCaptures(): Loadable<CaptureSummary[]> {
  const { source, client } = useData();
  return loadable(useQuery({ queryKey: keys.captures(), queryFn: () => source.captures.list() }, client));
}

export interface JobsState extends Loadable<Job[]> {
  hasMore: boolean;
  fetchMore(): void;
}

export function useJobs(): JobsState {
  const { source, client } = useData();
  const query = useInfiniteQuery(
    {
      queryKey: keys.jobs(),
      queryFn: ({ pageParam }) => source.jobs.list({ cursor: pageParam }),
      initialPageParam: undefined as string | undefined,
      getNextPageParam: (last) => last.cursor,
    },
    client,
  );
  return {
    ...loadable({
      data: query.data?.pages.flatMap((p) => p.items),
      isLoading: query.isLoading,
      error: query.error,
    }),
    hasMore: query.hasNextPage,
    fetchMore: () => void query.fetchNextPage(),
  };
}

export interface RecentState {
  rows: RecentRow[];
  isLoading: boolean;
  /** The local captures could not be read. */
  error: unknown;
  /** The server's list could not be read; local rows still show. */
  serverError: unknown;
  /** Why the last action failed, in words; cleared by the next one. */
  failure: string | null;
  /** Whether an action on the capture is running; another on it is ignored until it ends. */
  busy(captureId: string): boolean;
  retry(captureId: string): Promise<void>;
  resend(captureId: string): Promise<void>;
  discard(captureId: string): Promise<void>;
}

/**
 * The Recent view's rows: local captures merged with the server's recent
 * capture jobs, both read through the worker. A server that cannot be
 * reached leaves the local rows. Actions refresh both lists.
 */
export function useRecent(): RecentState {
  const { source, client } = useData();
  const local = useQuery({ queryKey: keys.captures(), queryFn: () => source.captures.list() }, client);
  const server = useQuery({ queryKey: keys.recentCaptures(), queryFn: () => source.captures.recent() }, client);
  // Reading the server's list settles sent captures in the worker: read the
  // local ones again (exactly that key; the prefix would refetch this list).
  useEffect(() => {
    if (server.dataUpdatedAt) void client.invalidateQueries({ queryKey: keys.captures(), exact: true });
  }, [server.dataUpdatedAt, client]);
  const act = useMutation(
    {
      mutationFn: ({ op, id }: { op: 'retry' | 'resend' | 'discard'; id: string }) => source.captures[op](id),
      onSettled: () => client.invalidateQueries({ queryKey: keys.captures() }),
    },
    client,
  );
  const [failure, setFailure] = useState<string | null>(null);
  // Read and written in the click itself: a second click before the next render sees it.
  const running = useRef(new Set<string>());
  const [, rerender] = useState(0);
  const run = (op: 'retry' | 'resend' | 'discard') => async (id: string) => {
    if (running.current.has(id)) return;
    running.current.add(id);
    rerender((n) => n + 1);
    setFailure(null);
    try {
      await act.mutateAsync({ op, id });
    } catch (e) {
      // A daily limit refusal says what is left today; the rest as API errors read.
      setFailure(isLimitReached(e) ? (e as Error).message : describeError(e));
    } finally {
      running.current.delete(id);
      rerender((n) => n + 1);
    }
  };
  return {
    rows: mergeRecent(local.data ?? [], server.data ?? []),
    isLoading: local.isLoading,
    error: local.error,
    serverError: server.error,
    failure,
    busy: (id) => running.current.has(id),
    retry: run('retry'),
    resend: run('resend'),
    discard: run('discard'),
  };
}
