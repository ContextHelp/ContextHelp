import { Rejected, ServerError, Unauthorized, Unreachable } from './errors';
import type {
  AnalyzeRequest,
  AnalyzeResponse,
  CaptureElementRequest,
  CapturePageRequest,
  CaptureResponse,
  CaptureSelectionRequest,
  EntitySummary,
  Health,
  InboxRequest,
  Job,
  KnowledgeObject,
  Profile,
  RecentCapturesResponse,
  SearchOptions,
  SearchResponse,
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

  async function request<T>(
    method: 'GET' | 'POST',
    path: string,
    { body, signal }: { body?: unknown; signal?: AbortSignal } = {},
  ): Promise<T> {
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
      if (!res.ok) throw new ServerError(res.status, data);
      if (typeof data !== 'object' || data === null) throw new ServerError(res.status, data);
      return data as T;
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener('abort', onAbort);
    }
  }

  const id = encodeURIComponent;

  return {
    health: (): Promise<Health> => request('GET', '/healthz'),

    profiles: (): Promise<Profile[]> => request('GET', '/api/v1/profiles'),

    whoami: (): Promise<Whoami> => request('GET', '/api/v1/whoami'),

    capturePage: (req: CapturePageRequest): Promise<CaptureResponse> =>
      request('POST', '/api/v1/capture/page', { body: req }),

    captureSelection: (req: CaptureSelectionRequest): Promise<CaptureResponse> =>
      request('POST', '/api/v1/capture/selection', { body: req }),

    captureElement: (req: CaptureElementRequest): Promise<CaptureResponse> =>
      request('POST', '/api/v1/capture/element', { body: req }),

    inbox: (req: InboxRequest): Promise<KnowledgeObject> => request('POST', '/api/v1/inbox', { body: req }),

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
      return { ...res, data: res.data ?? [] };
    },

    object: (objectId: string): Promise<KnowledgeObject> => request('GET', `/api/v1/objects/${id(objectId)}`),

    async backlinks(slug: string): Promise<KnowledgeObject[]> {
      const res = await request<{ data?: KnowledgeObject[] }>('GET', `/api/v1/entities/${id(slug)}/backlinks`);
      return res.data ?? [];
    },

    analyze: (req: AnalyzeRequest): Promise<AnalyzeResponse> => request('POST', '/api/v1/analyze', { body: req }),

    async entities(q: string, limit = 8, signal?: AbortSignal): Promise<EntitySummary[]> {
      const res = await request<{ data?: EntitySummary[] }>('GET', `/api/v1/entities${query({ q, limit })}`, {
        signal,
      });
      return res.data ?? [];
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
