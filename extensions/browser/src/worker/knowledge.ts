import type { ApiClient } from '../api/client';
import type { EntitySummary, KnowledgeObject } from '../api/types';
import { NotSupported, type BacklinksPage, type JobsPage, type PageParams, type SearchPage, type SearchParams } from '../data/source';
import { NotImplemented } from '../services/contracts';
import type { HistoryPage, KnowledgeList, KnowledgeService } from '../services/knowledge';

/** Most rows one page asks for. */
export const MAX_PAGE = 50;
/** Rows a page asks for when the caller gives no usable size. */
const DEFAULT_PAGE = 20;
/** Longest search query, id or slug taken over RPC. */
const MAX_ARG = 512;
/** A cursor is the next offset, in decimal digits; anything else is refused. */
const CURSOR = /^\d{1,6}$/;

/** A request the worker refuses before sending anything. Matched by name across RPC. */
export class InvalidRequest extends Error {
  override readonly name = 'InvalidRequest';
}

export interface KnowledgeWorkerDeps {
  /** The server in effect and a client for it with its token. Worker only. */
  connect(): Promise<{ serverUrl: string; api: ApiClient }>;
  /**
   * The profile reads use on `serverUrl`: the session's pick when it was
   * made on that server, else the options default; empty for none.
   */
  profile(serverUrl: string): Promise<string>;
}

function arg(value: unknown, what: string): string {
  if (typeof value !== 'string' || value.trim() === '' || value.length > MAX_ARG) {
    throw new InvalidRequest(`${what} must be a non-empty string of at most ${MAX_ARG} characters`);
  }
  return value;
}

function pageSize(limit: unknown): number {
  if (typeof limit !== 'number' || !Number.isFinite(limit)) return DEFAULT_PAGE;
  return Math.min(MAX_PAGE, Math.max(1, Math.trunc(limit)));
}

function offset(cursor: unknown): number {
  if (cursor === undefined) return 0;
  if (typeof cursor !== 'string' || !CURSOR.test(cursor)) throw new InvalidRequest('cursor is not one this worker issued');
  return Number(cursor);
}

/**
 * Knowledge reads for extension pages (DR-3), with the token,
 * in the worker. Every argument from a page is checked before a request:
 * ids and slugs go as one encoded path segment, a cursor only as the
 * offset it stands for, page sizes bounded. Search reads the profile here
 * (the session's pick on this server, else the options default); a
 * profile a page passes is ignored.
 */
export class KnowledgeWorker implements KnowledgeService {
  constructor(private readonly deps: KnowledgeWorkerDeps) {}

  async search(q: string, params: SearchParams): Promise<SearchPage> {
    const query = arg(q, 'query');
    const limit = pageSize(params?.limit);
    const from = offset(params?.cursor);
    const { serverUrl, api } = await this.deps.connect();
    const profile = (await this.deps.profile(serverUrl)).trim();
    const res = await api.search(query, { limit, offset: from, ...(profile ? { profile } : {}) });
    const next = from + res.data.length;
    return {
      items: res.data,
      total: res.total,
      ...(res.data.length > 0 && next < res.total ? { cursor: String(next) } : {}),
    };
  }

  readonly objects = {
    get: async (id: string): Promise<KnowledgeObject> => {
      const objectId = arg(id, 'object id');
      return (await this.deps.connect()).api.object(objectId);
    },
    /** No page edits objects yet: not served until one does. */
    patch: (): Promise<KnowledgeObject> => Promise.reject(new NotImplemented('knowledge.objects.patch')),
    history: (): Promise<HistoryPage> => Promise.reject(new NotSupported('object history')),
  };

  readonly entities = {
    get: async (slug: string): Promise<EntitySummary> => (await this.deps.connect()).api.entity(arg(slug, 'entity slug')),
    /** The server answers every backlink at once: one page, no cursor. */
    backlinks: async (slug: string, params?: PageParams): Promise<BacklinksPage> => {
      const s = arg(slug, 'entity slug');
      if (offset(params?.cursor) > 0) return { items: [] };
      return { items: await (await this.deps.connect()).api.backlinks(s) };
    },
  };

  readonly lists = {
    get: (): Promise<KnowledgeList> => Promise.reject(new NotSupported('lists')),
  };

  readonly jobs = {
    list: (): Promise<JobsPage> => Promise.reject(new NotImplemented('knowledge.jobs.list')),
  };
}
