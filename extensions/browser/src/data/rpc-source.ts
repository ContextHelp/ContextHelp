import type { Profile } from '../api/types';
import { apiService } from '../services/api';
import { NotImplemented } from '../services/contracts';
import { knowledgeService } from '../services/knowledge';
import { settingsService } from '../services/settings';
import type { ApiService } from '../worker/api';
import type { ConnectionState } from '../worker/settings';
import type { KnowledgeService } from '../services/knowledge';
import type { KnowledgeSource } from './source';

export interface RpcSourceDeps {
  /** The worker's knowledge service proxy (`knowledgeService.get()`). */
  knowledge: KnowledgeService;
  /** Profiles as the worker's api service reads them. */
  profiles(): Promise<Profile[]>;
  /** The worker's api service proxy, for the caller check and completion. */
  api?: Pick<ApiService, 'isOwner' | 'tags' | 'entities'>;
  /** The worker's connection test (settings service). */
  testConnection?(): Promise<ConnectionState>;
}

/**
 * The data layer's source over worker RPC, for any extension page: pages
 * mount it in their DataProvider and never call HTTP themselves. Not wired
 * yet, so absent or refusing: the this-page read (hooks hide it), the
 * captures list (capture jobs) and switching the session profile (the
 * profile switcher); until then the session has no active profile.
 */
export function createRpcSource({ knowledge, profiles, api, testConnection }: RpcSourceDeps): KnowledgeSource {
  return {
    ...(testConnection ? { connection: { test: () => testConnection() } } : {}),
    ...(api
      ? {
          caller: { isOwner: () => api.isOwner() },
          suggest: { tags: (prefix, limit) => api.tags(prefix, limit), entities: (q, limit) => api.entities(q, limit) },
        }
      : {}),
    search: (q, params) => knowledge.search(q, params),
    objects: { get: (id) => knowledge.objects.get(id) },
    entities: {
      get: (slug) => knowledge.entities.get(slug),
      backlinks: (slug, params) => knowledge.entities.backlinks(slug, params),
    },
    lists: { get: (id, params) => knowledge.lists.get(id, params) },
    jobs: { list: (params) => knowledge.jobs.list(params) },
    profiles,
    captures: { list: () => Promise.reject(new NotImplemented('captures.list')) },
    session: {
      get: () => Promise.resolve({ activeProfile: null }),
      setActiveProfile: () => Promise.reject(new NotImplemented('session.setActiveProfile')),
    },
  };
}

/** The source over the live worker services, for a page's DataProvider. */
export function createWorkerSource(): KnowledgeSource {
  const api = apiService.get();
  const settings = settingsService.get();
  return createRpcSource({
    knowledge: knowledgeService.get(),
    profiles: () => api.profiles(),
    api,
    testConnection: () => settings.testConnection(),
  });
}
