import type { Profile } from '../api/types';
import type { Capture } from '../models/captures';
import { apiService } from '../services/api';
import { NotImplemented, captureService, type CaptureService } from '../services/contracts';
import { knowledgeService } from '../services/knowledge';
import { sessionService, type SessionService } from '../services/session';
import { settingsService } from '../services/settings';
import type { ApiService } from '../worker/api';
import type { ConnectionState, SettingsService } from '../worker/settings';
import type { KnowledgeService } from '../services/knowledge';
import type { CaptureSummary, KnowledgeSource } from './source';

export interface RpcSourceDeps {
  /** The worker's knowledge service proxy (`knowledgeService.get()`). */
  knowledge: KnowledgeService;
  /** The worker's capture service proxy (`captureService.get()`). */
  capture: Pick<CaptureService, 'list' | 'recent' | 'retry' | 'resend' | 'discard'>;
  /** Profiles as the worker's api service reads them. */
  profiles(): Promise<Profile[]>;
  /** The worker's api service proxy, for the caller check and completion. */
  api?: Pick<ApiService, 'isOwner' | 'tags' | 'entities'>;
  /** The worker's connection test (settings service). */
  testConnection?(): Promise<ConnectionState>;
  /** The worker's session service proxy: the active profile (FR-22). */
  session?: SessionService;
  /** The worker's settings service proxy, for "make default". */
  settings?: Pick<SettingsService, 'update'>;
}

/** A capture as lists show it: no key, body, hints or anchor. */
export function toCaptureSummary(c: Capture): CaptureSummary {
  return {
    id: c.id,
    kind: c.kind,
    url: c.url,
    title: c.title,
    profile: c.profile ?? '',
    state: c.state,
    ...(c.stance ? { stance: c.stance } : {}),
    ...(c.note ? { note: c.note } : {}),
    ...(c.jobId ? { jobId: c.jobId } : {}),
    ...(c.objectId ? { objectId: c.objectId } : {}),
    serverOrigin: c.serverOrigin,
    ...(c.error ? { error: c.error } : {}),
    createdAt: new Date(c.createdAt).toISOString(),
    updatedAt: new Date(c.updatedAt).toISOString(),
  };
}

/**
 * The data layer's source over worker RPC, for any extension page: pages
 * mount it in their DataProvider and never call HTTP themselves. Not wired
 * yet, so absent: the this-page read (hooks hide it). Without a session
 * service the session has no active profile and refuses to switch.
 */
export function createRpcSource({
  knowledge,
  capture,
  profiles,
  api,
  testConnection,
  session,
  settings,
}: RpcSourceDeps): KnowledgeSource {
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
    captures: {
      list: async () =>
        (await capture.list())
          .slice()
          .sort((a, b) => b.createdAt - a.createdAt)
          .map(toCaptureSummary),
      recent: () => capture.recent(),
      retry: (id) => capture.retry(id),
      resend: (id) => capture.resend(id),
      discard: (id) => capture.discard(id),
    },
    session: {
      get: () => (session ? session.get() : Promise.resolve({ activeProfile: null })),
      setActiveProfile: (slug) =>
        session ? session.setActiveProfile(slug) : Promise.reject(new NotImplemented('session.setActiveProfile')),
      ...(settings
        ? { makeDefault: (slug: string) => settings.update({ defaultProfile: slug }).then(() => undefined) }
        : {}),
    },
  };
}

/** The source over the live worker services, for a page's DataProvider. */
export function createWorkerSource(): KnowledgeSource {
  const api = apiService.get();
  const settings = settingsService.get();
  return createRpcSource({
    knowledge: knowledgeService.get(),
    capture: captureService.get(),
    profiles: () => api.profiles(),
    api,
    testConnection: () => settings.testConnection(),
    session: sessionService.get(),
    settings,
  });
}
