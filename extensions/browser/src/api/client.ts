import { withMentionText } from './mentions';
import { Rejected, ServerError, Unauthorized, Unreachable } from './errors';
import type {
  AnalyzeRequest,
  AnalyzeResponse,
  CaptureElementRequest,
  CaptureItemRequest,
  CaptureItemResponse,
  CapturePageRequest,
  CapturePreviewRequest,
  CapturePreviewResponse,
  CaptureResponse,
  CaptureSelectionRequest,
  EntitySummary,
  EntityStanceSpread,
  Health,
  InboxRequest,
  Job,
  PageCapturesResponse,
  KnowledgeObject,
  PipelineSummary,
  Profile,
  RecentCapturesResponse,
  RelatedDraftRequest,
  RelatedDraftResponse,
  SearchOptions,
  SearchResponse,
  SuggestDraftRequest,
  SuggestResponse,
  TagSummary,
  Whoami,
} from './types';

export interface ApiClientConfig {
  baseUrl: string;
  /** Bearer token; empty or absent sends no Authorization header. */
  token?: string;
  fetchImpl?: typeof fetch;
  timeoutMs?: number;
}

const DEFAULT_TIMEOUT_MS = 10_000;

/** Response header a server sets to `off` when it did not record the search. */
export const SEARCH_HISTORY_HEADER = 'X-Search-History';

/** A search answer, and whether the server confirmed it recorded no history. */
export interface LookupResponse extends SearchResponse {
  historyOff: boolean;
}

/** A page-captures answer, and whether the server confirmed it recorded no history. */
export interface PageCapturesLookup extends PageCapturesResponse {
  historyOff: boolean;
}

/** A stance spread, and whether the server confirmed it recorded no history. */
export interface EntityStanceLookup extends EntityStanceSpread {
  historyOff: boolean;
}

/** T with key K as the server may send it: null instead of an empty list. */
type Nullable<T, K extends keyof T> = Omit<T, K> & { [P in K]: T[P] | null };

/** `?k=v&…` with each value URI-encoded once; undefined values are skipped. */
function query(params: Record<string, string | number | undefined>): string {
  const parts = Object.entries(params)
    .filter(([, v]) => v !== undefined)
    .map(([k, v]) => `${k}=${encodeURIComponent(String(v))}`);
  return parts.length ? `?${parts.join('&')}` : '';
}

async function readBody(res: Response): Promise<unknown> {
  const text = await res.text();
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return text;
  }
}

export function createApiClient({
  baseUrl,
  token,
  fetchImpl = (input, init) => globalThis.fetch(input, init),
  timeoutMs = DEFAULT_TIMEOUT_MS,
}: ApiClientConfig) {
  const base = baseUrl.replace(/\/+$/, '');

  type Method = 'GET' | 'POST';
  type RequestOpts = { body?: unknown; signal?: AbortSignal };

  async function request<T>(method: Method, path: string, opts: RequestOpts = {}): Promise<T> {
    return (await exchange<T>(method, path, opts)).data;
  }

  /** `request`, with the response headers. */
  async function exchange<T>(
    method: Method,
    path: string,
    { body, signal }: RequestOpts = {},
  ): Promise<{ data: T; headers: Pick<Headers, 'get'> | undefined }> {
    // The client's headers only: no caller adds or replaces one.
    const headers: Record<string, string> = { 'Content-Type': 'application/json' };
    if (token) headers.Authorization = `Bearer ${token}`;

    const ctrl = new AbortController();
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      ctrl.abort();
    }, timeoutMs);
    const onAbort = () => ctrl.abort();
    if (signal?.aborted) ctrl.abort();
    else signal?.addEventListener('abort', onAbort, { once: true });

    // Anything thrown before a status is known (fetch rejecting, an abort
    // while the body streams) means the server was not reached.
    const unreachable = (cause: unknown) =>
      new Unreachable(timedOut ? 'timeout' : signal?.aborted ? 'aborted' : 'network', { cause });

    try {
      let res: Response;
      let data: unknown;
      try {
        res = await fetchImpl(`${base}${path}`, {
          method,
          headers,
          body: body === undefined ? undefined : JSON.stringify(body),
          signal: ctrl.signal,
          // A dpkms session cookie would widen what the bearer token may do.
          credentials: 'omit',
        });
        data = await readBody(res);
      } catch (e) {
        throw unreachable(e);
      }
      if (res.status === 401) throw new Unauthorized(data);
      if (res.status >= 400 && res.status < 500) throw new Rejected(res.status, data);
      if (!res.ok) throw new ServerError(res.status, data, res.headers?.get('Retry-After') ?? undefined);
      if (typeof data !== 'object' || data === null) throw new ServerError(res.status, data);
      return { data: data as T, headers: res.headers as Pick<Headers, 'get'> | undefined };
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener('abort', onAbort);
    }
  }

  const id = encodeURIComponent;

  return {
    health: (): Promise<Health> => request('GET', '/healthz'),

    profiles: (): Promise<Profile[]> => request('GET', '/api/v1/profiles'),

    /** The pipelines in use (archived ones left out), by name; listing needs the read:pipelines scope. */
    async pipelines(): Promise<PipelineSummary[]> {
      const res = await request<{ pipelines: { name: string; description?: string; archived?: boolean }[] | null }>('GET', '/api/v1/pipelines');
      return (res.pipelines ?? []).filter((p) => !p.archived).map((p) => ({ name: p.name, description: p.description ?? '' }));
    },

    whoami: (): Promise<Whoami> => request('GET', '/api/v1/whoami'),

    capturePage: (req: CapturePageRequest): Promise<CaptureResponse> =>
      request('POST', '/api/v1/capture/page', { body: req }),

    capturePreview: (req: CapturePreviewRequest): Promise<CapturePreviewResponse> =>
      request('POST', '/api/v1/capture/preview', { body: { url: req.url, ...(req.pipeline ? { pipeline: req.pipeline } : {}) } }),

    captureSelection: (req: CaptureSelectionRequest): Promise<CaptureResponse> =>
      request('POST', '/api/v1/capture/selection', { body: req }),

    captureElement: (req: CaptureElementRequest): Promise<CaptureResponse> =>
      request('POST', '/api/v1/capture/element', { body: req }),

    captureItem: (req: CaptureItemRequest): Promise<CaptureItemResponse> =>
      request('POST', '/api/v1/capture/item', { body: req }),

    inbox: async (req: InboxRequest): Promise<KnowledgeObject> =>
      withMentionText(await request<KnowledgeObject>('POST', '/api/v1/inbox', { body: req })),

    // Both lists arrive as null when nothing matches.
    async recentCaptures(): Promise<RecentCapturesResponse> {
      const res = await request<Nullable<RecentCapturesResponse, 'items'>>('GET', '/api/v1/capture/recent');
      return { ...res, items: res.items ?? [] };
    },

    job: (jobId: string): Promise<Job> => request('GET', `/api/v1/jobs/${id(jobId)}`),

    async search(q: string, { limit, offset, profile }: SearchOptions = {}): Promise<SearchResponse> {
      const res = await request<Nullable<SearchResponse, 'data'>>(
        'GET',
        `/api/v1/search${query({ q, limit, offset, profile })}`,
      );
      return { ...res, data: (res.data ?? []).map(withMentionText) };
    },

    /**
     * A URL lookup or the history probe: GET /search with history=false.
     * `historyOff` is whether the server confirmed, with
     * `X-Search-History: off`, that it recorded nothing; a server that
     * predates the opt-out records the search and sends no header.
     */
    async lookup(q: string, { limit, profile }: Pick<SearchOptions, 'limit' | 'profile'> = {}): Promise<LookupResponse> {
      const { data, headers } = await exchange<Nullable<SearchResponse, 'data'>>(
        'GET',
        `/api/v1/search${query({ q, limit, profile, history: 'false' })}`,
      );
      const historyOff = headers?.get?.(SEARCH_HISTORY_HEADER)?.trim().toLowerCase() === 'off';
      return { data: (data.data ?? []).map(withMentionText), total: data.total, historyOff };
    },

    /**
     * The page-captures lookup: the highlight captures whose source
     * or source key is `source`, or whose source key is a selection key on
     * it (`<source>#sel:`), with history=false. The URL alone is sent: the
     * first page only, never a cursor; the answer's `next_cursor` is passed
     * on, null unless a non-empty string. `historyOff` as for `lookup`.
     */
    async pageCaptures(source: string): Promise<PageCapturesLookup> {
      type Answer = Nullable<Omit<PageCapturesResponse, 'next_cursor'>, 'data'> & { next_cursor?: unknown };
      const { data, headers } = await exchange<Answer>(
        'GET',
        `/api/v1/captures${query({ source, kind: 'selection', history: 'false' })}`,
      );
      const historyOff = headers?.get?.(SEARCH_HISTORY_HEADER)?.trim().toLowerCase() === 'off';
      const next = typeof data.next_cursor === 'string' && data.next_cursor !== '' ? data.next_cursor : null;
      return { data: data.data ?? [], total: data.total, next_cursor: next, historyOff };
    },

    object: async (objectId: string): Promise<KnowledgeObject> =>
      withMentionText(await request<KnowledgeObject>('GET', `/api/v1/objects/${id(objectId)}`)),

    entity: (slug: string): Promise<EntitySummary> => request('GET', `/api/v1/entities/${id(slug)}`),

    /**
     * The stance spread of an entity: the owner's objects that
     * mention it, counted by stance. Owner only: anyone else gets 403
     * `OWNER_ONLY_FIELD`. No profile, so the counts match the unscoped
     * `mention==` searches the panel links to. The slug comes from the
     * page's object, so it goes as a lookup does: history=false,
     * `historyOff` as for `lookup`.
     */
    async entityStance(slug: string): Promise<EntityStanceLookup> {
      const { data, headers } = await exchange<EntityStanceSpread>(
        'GET',
        `/api/v1/entities/${id(slug)}/stance${query({ history: 'false' })}`,
      );
      const historyOff = headers?.get?.(SEARCH_HISTORY_HEADER)?.trim().toLowerCase() === 'off';
      return { ...data, historyOff };
    },

    async backlinks(slug: string): Promise<KnowledgeObject[]> {
      const res = await request<{ data?: KnowledgeObject[] }>('GET', `/api/v1/entities/${id(slug)}/backlinks`);
      return (res.data ?? []).map(withMentionText);
    },

    /** Related objects and seen-before for a draft; the draft travels in the body, never the URL. */
    async related(req: RelatedDraftRequest): Promise<RelatedDraftResponse> {
      const res = await request<Nullable<RelatedDraftResponse, 'data'>>('POST', '/api/v1/related', { body: req });
      return { ...res, data: res.data ?? [] };
    },

    analyze: (req: AnalyzeRequest): Promise<AnalyzeResponse> => request('POST', '/api/v1/analyze', { body: req }),

    async entities(q: string, limit = 8, signal?: AbortSignal): Promise<EntitySummary[]> {
      const res = await request<{ data?: EntitySummary[] }>('GET', `/api/v1/entities${query({ q, limit })}`, {
        signal,
      });
      return res.data ?? [];
    },

    /** Suggestions for a draft; its body never goes in the query string. */
    async suggestDraft(kind: 'tags' | 'mentions', body: SuggestDraftRequest): Promise<SuggestResponse> {
      const res = await request<Nullable<SuggestResponse, 'data'>>('POST', `/api/v1/suggest/${kind}`, { body });
      return { ...res, data: res.data ?? [] };
    },

    /** Existing tags or entities for a typed `#`/`@` token (`q`): autocomplete. */
    async suggestQuery(
      kind: 'tags' | 'mentions',
      q: string,
      { profile, limit }: { profile?: string; limit?: number } = {},
    ): Promise<SuggestResponse> {
      const res = await request<Nullable<SuggestResponse, 'data'>>(
        'GET',
        `/api/v1/suggest/${kind}${query({ q, profile, limit })}`,
      );
      return { ...res, data: res.data ?? [] };
    },

    /**
     * Tag suggestions. The endpoint may not exist on older servers: any
     * failure degrades to "no suggestions".
     */
    async tags(prefix: string, limit = 8, signal?: AbortSignal): Promise<TagSummary[]> {
      try {
        const res = await request<{ data?: Array<TagSummary | string> }>(
          'GET',
          `/api/v1/tags${query({ prefix, limit })}`,
          { signal },
        );
        return (res.data ?? []).map((t) => (typeof t === 'string' ? { label: t } : t));
      } catch {
        return [];
      }
    },
  };
}

export type ApiClient = ReturnType<typeof createApiClient>;
