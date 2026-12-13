import { useInfiniteQuery, useMutation, useQuery } from '@tanstack/react-query';
import type { EntitySummary, Job, KnowledgeObject, Profile } from '../api/types';
import { keys } from './keys';
import { useData } from './provider';
import {
  NotSupported,
  isNotSupported,
  type BacklinksPage,
  type CaptureSummary,
  type KnowledgeList,
  type SearchPage,
  type ThisPagePage,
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
  activeProfile: string | null;
  /** True until the session is read; profile-scoped hooks wait for it. */
  isLoading: boolean;
  setActiveProfile(slug: string | null): Promise<void>;
}

/** The session's active profile, shared by every page through the source. */
export function useSession(): SessionState {
  const { source, client } = useData();
  const q = useQuery({ queryKey: keys.session(), queryFn: () => source.session.get() }, client);
  const set = useMutation(
    {
      mutationFn: (slug: string | null) => source.session.setActiveProfile(slug),
      onSuccess: (_, slug) => client.setQueryData(keys.session(), { activeProfile: slug }),
    },
    client,
  );
  return {
    activeProfile: q.data?.activeProfile ?? null,
    isLoading: q.isLoading,
    setActiveProfile: (slug) => set.mutateAsync(slug),
  };
}

/** Explicit profile, else the session's; `ready` false while the session loads. */
function useProfile(explicit: string | null | undefined): { profile: string | null; ready: boolean } {
  const session = useSession();
  if (explicit !== undefined) return { profile: explicit, ready: true };
  return { profile: session.activeProfile, ready: !session.isLoading };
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
      isLoading: query.isLoading,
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
    ...loadable(entity),
    backlinks: {
      ...loadable({
        data: backlinks.data?.pages.flatMap((p) => p.items),
        isLoading: backlinks.isLoading,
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
    isLoading: query.isLoading,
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

/** Objects captured from the active tab's page; unsupported while the source has no such read. */
export function useThisPage(opts: { profile?: string | null } = {}): PagedLoadable<KnowledgeObject> {
  const { source, client } = useData();
  const { profile, ready } = useProfile(opts.profile);
  const query = useInfiniteQuery(
    {
      queryKey: keys.thisPage(profile),
      queryFn: ({ pageParam }) =>
        source.thisPage
          ? source.thisPage.objects({ cursor: pageParam })
          : Promise.reject(new NotSupported('this page')),
      initialPageParam: undefined as string | undefined,
      getNextPageParam: (last: ThisPagePage) => last.cursor,
      enabled: ready,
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
