import type { Profile } from '../api/types';
import { apiService } from '../services/api';
import { NotImplemented } from '../services/contracts';
import { knowledgeService } from '../services/knowledge';
import type { KnowledgeService } from '../services/knowledge';
import type { KnowledgeSource } from './source';

export interface RpcSourceDeps {
  /** The worker's knowledge service proxy (`knowledgeService.get()`). */
  knowledge: KnowledgeService;
  /** Profiles as the worker's api service reads them. */
  profiles(): Promise<Profile[]>;
}

/**
 * The data layer's source over worker RPC, for any extension page: pages
 * mount it in their DataProvider and never call HTTP themselves. Not wired
 * yet, so absent or refusing: the this-page read (hooks hide it), the
 * captures list (capture jobs) and switching the session profile (the
 * profile switcher); until then the session has no active profile.
 */
export function createRpcSource({ knowledge, profiles }: RpcSourceDeps): KnowledgeSource {
  return {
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
  return createRpcSource({ knowledge: knowledgeService.get(), profiles: () => apiService.get().profiles() });
}
