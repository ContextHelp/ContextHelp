/**
 * Cache keys. Everything a profile can scope carries the profile, so a
 * profile switch reads (and fetches) a separate cache entry.
 */
const ROOT = 'ctxt';

export const keys = {
  all: [ROOT] as const,
  session: () => [ROOT, 'session'] as const,
  profiles: () => [ROOT, 'profiles'] as const,
  scoped: (profile: string | null) => [ROOT, 'p', profile ?? ''] as const,
  search: (profile: string | null, q: string, opts: object) =>
    [...keys.scoped(profile), 'search', q, opts] as const,
  object: (profile: string | null, id: string) => [...keys.scoped(profile), 'object', id] as const,
  entity: (profile: string | null, slug: string) => [...keys.scoped(profile), 'entity', slug] as const,
  backlinks: (profile: string | null, slug: string) =>
    [...keys.scoped(profile), 'backlinks', slug] as const,
  list: (profile: string | null, id: string) => [...keys.scoped(profile), 'list', id] as const,
  /** Every read about the active tab's page, all profiles. */
  pages: () => [ROOT, 'page'] as const,
  thisPage: (profile: string | null) => [...keys.pages(), profile ?? '', 'view'] as const,
  pageRelated: (profile: string | null, objectId: string | null) =>
    [...keys.pages(), profile ?? '', 'related', objectId ?? ''] as const,
  pageCaptures: (profile: string | null) => [...keys.pages(), profile ?? '', 'captures'] as const,
  pageSpread: (profile: string | null, objectId: string, slug: string) =>
    [...keys.pages(), profile ?? '', 'spread', objectId, slug] as const,
  /** The server's UI link: probed once per page session and server. */
  uiLink: (serverOrigin: string | null) => [ROOT, 'ui-link', serverOrigin] as const,
  /** Related for a draft: the tab and page it shows, its mentions and typed text. */
  related: (profile: string | null, draft: object) => [...keys.scoped(profile), 'related', draft] as const,
  captures: () => [ROOT, 'captures'] as const,
  /** The connection test, per saved server (its origin, else its name as the session reports it); no server: every server's. */
  connection: (server?: string | null) =>
    server === undefined ? ([ROOT, 'connection'] as const) : ([ROOT, 'connection', server ?? ''] as const),
  owner: () => [ROOT, 'owner'] as const,
  /** The server's recent capture jobs; under captures, so invalidating captures refreshes it. */
  recentCaptures: () => [ROOT, 'captures', 'recent'] as const,
  jobs: () => [ROOT, 'jobs'] as const,
  /**
   * A tab's pending captures, per session profile (their target follows
   * it); under captures, so invalidating captures refreshes it.
   */
  pending: (tabId: number, profile: string | null) => [ROOT, 'captures', 'pending', tabId, profile ?? ''] as const,
};

/** Keys holding knowledge read from the server (all profiles). */
export const knowledgeKey = [ROOT, 'p'] as const;
