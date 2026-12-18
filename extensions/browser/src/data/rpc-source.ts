import type { MessageBus } from '@exo/types';
import type { Profile } from '../api/types';
import { relatedService, type RelatedService } from '../assist/related';
import type { Capture } from '../models/captures';
import { apiService } from '../services/api';
import { NotImplemented, captureService, type CaptureService } from '../services/contracts';
import { knowledgeService } from '../services/knowledge';
import { ACTIVE_TAB_CHANGED, pageService, type PageEvents, type PageService } from '../services/page';
import { sessionService, type SessionService, type SessionView } from '../services/session';
import { pendingService, type PendingService } from '../services/pending';
import { settingsService } from '../services/settings';
import type { ApiService } from '../worker/api';
import type { ConnectionState, SettingsService } from '../worker/settings';
import type { KnowledgeService } from '../services/knowledge';
import type { CaptureSummary, KnowledgeSource, Session, SourceChange } from './source';

export interface RpcSourceDeps {
  /** The worker's knowledge service proxy (`knowledgeService.get()`). */
  knowledge: KnowledgeService;
  /** The worker's capture service proxy (`captureService.get()`). */
  capture: Pick<CaptureService, 'list' | 'recent' | 'retry' | 'resend' | 'discard'>;
  /** Profiles as the worker's api service reads them. */
  profiles(): Promise<Profile[]>;
  /** The worker's api service proxy, for the caller check. */
  api?: Pick<ApiService, 'isOwner'>;
  /** The worker's connection test (settings service). */
  testConnection?(): Promise<ConnectionState>;
  /** The worker's related service proxy. */
  related?: RelatedService;
  /** The worker's session service proxy: the active profile. */
  session?: SessionService;
  /** The worker's settings service proxy, for "make default". */
  settings?: Pick<SettingsService, 'update'>;
  /**
   * Calls the listener after any settings write (the worker's
   * `settings:changed`); returns the unsubscribe. Absent: a session read made before a server change stays
   * cached until this page re-reads it.
   */
  settingsChanged?(listener: () => void): () => void;
  /** The worker's pending captures service proxy (`pendingService.get()`). */
  pending?: PendingService;
  /** The worker's page service proxy: the page sections. */
  page?: PageService;
  /**
   * The window this page acts on, read per call (a popup window follows
   * focus): page reads are about its active tab. Absent or undefined: the
   * last focused window's.
   */
  windowId?: () => number | undefined;
  /** Calls the listener when that window's active tab changed or loaded; returns the unsubscribe. */
  tabChanged?(listener: () => void): () => void;
}

/**
 * The tab-change watch for one window over a page's bus: the worker's
 * `activeTab.changed` broadcasts for the window `windowId` names when
 * each arrives (any window when undefined). The payload is a cue only;
 * pages read the page again through the worker and never pass its URL on.
 */
export function watchActiveTab(
  bus: Pick<MessageBus<PageEvents>, 'subscribe'>,
  windowId: () => number | undefined,
): (listener: () => void) => () => void {
  return (listener) =>
    bus.subscribe(ACTIVE_TAB_CHANGED, ({ data }) => {
      const id = windowId();
      if (id === undefined || data?.windowId === id) listener();
    });
}

/** The worker's session view as pages hold it: the default's value only when it could be read. */
export function toSession(v: SessionView): Session {
  const d = v.defaultProfile;
  return {
    activeProfile: v.activeProfile,
    defaultProfile: d.status === 'ok' ? d.value || null : null,
    ...(d.status === 'ok' ? {} : { defaultUnreadable: true }),
    server: v.server,
    ...(v.serverUnknown ? { serverUnknown: true } : {}),
    ...(v.serverOrigin ? { serverOrigin: v.serverOrigin } : {}),
  };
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
 * mount it in their DataProvider and never call HTTP themselves. Without
 * the page service there is no this-page read (hooks hide it). Without a
 * session service the session has no active profile and refuses to switch.
 */
export function createRpcSource({
  knowledge,
  capture,
  profiles,
  api,
  testConnection,
  related,
  session,
  settings,
  settingsChanged,
  pending,
  page,
  windowId,
  tabChanged,
}: RpcSourceDeps): KnowledgeSource {
  // The window rides every page read; the worker resolves its active tab.
  const at = (): { windowId?: number } => {
    const id = windowId?.();
    return id === undefined ? {} : { windowId: id };
  };
  const watches: Array<(listener: (c: SourceChange) => void) => () => void> = [];
  // A server change drops the pick in the worker; the page re-reads it.
  // A settings write can change the profile and whether the page may be looked up (lookups, domain lists).
  if (settingsChanged)
    watches.push((listener) =>
      settingsChanged(() => {
        listener({ kind: 'session' });
        listener({ kind: 'page' });
      }),
    );
  if (tabChanged) watches.push((listener) => tabChanged(() => listener({ kind: 'page' })));
  return {
    ...(pending ? { pending } : {}),
    ...(watches.length
      ? {
          subscribe: (listener) => {
            const offs = watches.map((w) => w(listener));
            return () => offs.forEach((off) => off());
          },
        }
      : {}),
    ...(page
      ? {
          // The profile a page passes only scopes its cache; it is not sent.
          thisPage: {
            view: () => page.view({ ...at() }),
            related: ({ objectId }) => page.related({ objectId, ...at() }),
            captures: () => page.captures({ ...at() }),
            stanceSpread: ({ objectId, slug }) => page.stanceSpread({ objectId, slug, ...at() }),
          },
          uiLink: () => page.uiLink(),
        }
      : {}),
    ...(related ? { related: { forDraft: (r) => related.forDraft(r) } } : {}),
    ...(testConnection ? { connection: { test: () => testConnection() } } : {}),
    ...(api ? { caller: { isOwner: () => api.isOwner() } } : {}),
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
      get: async () => (session ? toSession(await session.get()) : { activeProfile: null }),
      setActiveProfile: (slug) =>
        session ? session.setActiveProfile(slug) : Promise.reject(new NotImplemented('session.setActiveProfile')),
      ...(settings
        ? { makeDefault: (slug: string) => settings.update({ defaultProfile: slug }).then(() => undefined) }
        : {}),
    },
  };
}

/**
 * The source over the live worker services, for a page's DataProvider;
 * the session is re-read whenever `settingsChanged` calls back (the
 * worker's `settings:changed`), the page sections when `page.tabChanged` fires.
 */
export function createWorkerSource(
  settingsChanged?: (listener: () => void) => () => void,
  page: { windowId?: () => number | undefined; tabChanged?: (listener: () => void) => () => void } = {},
): KnowledgeSource {
  const api = apiService.get();
  const settings = settingsService.get();
  return createRpcSource({
    page: pageService.get(),
    ...page,
    knowledge: knowledgeService.get(),
    capture: captureService.get(),
    profiles: () => api.profiles(),
    api,
    testConnection: () => settings.testConnection(),
    related: relatedService.get(),
    session: sessionService.get(),
    settings,
    ...(settingsChanged ? { settingsChanged } : {}),
    pending: pendingService.get(),
  });
}
