import {
  ApiError,
  type AnalyzeRequest,
  type AnalyzeResponse,
  type EntitySummary,
  type TagSummary,
} from './types';

export interface ClientConfig {
  serverUrl: string;
  apiToken?: string;
}

/** Friendly, user-facing text per failure. */
export function describeError(e: unknown): string {
  if (!(e instanceof ApiError)) return 'Something went wrong. Try again.';
  switch (e.kind) {
    case 'unauthorized':
      return 'The server rejected the API token. Check it in the extension options.';
    case 'bad-request':
      return `The server rejected this capture${e.message ? `: ${e.message}` : '.'}`;
    case 'not-found':
      return 'The server does not support this request (is it up to date?).';
    case 'server':
      return `The server failed (HTTP ${e.status}). Try again shortly.`;
    case 'network':
      return 'Cannot reach the server. Check the URL in the extension options, that the server is running, and that this extension is allowed to access it (CORS or host permission).';
  }
}

export function createClient({ serverUrl, apiToken }: ClientConfig) {
  const base = serverUrl.replace(/\/+$/, '');

  async function request<T>(path: string, init?: RequestInit): Promise<T> {
    const headers: Record<string, string> = {};
    if (init?.body) headers['Content-Type'] = 'application/json';
    if (apiToken) headers.Authorization = `Bearer ${apiToken}`;

    let res: Response;
    try {
      res = await fetch(`${base}${path}`, { ...init, headers });
    } catch {
      // fetch rejects with TypeError for refused connections, DNS, CORS.
      throw new ApiError('network', 'network error');
    }
    if (!res.ok) {
      const body = (await res.text().catch(() => '')).slice(0, 200);
      if (res.status === 401 || res.status === 403)
        throw new ApiError('unauthorized', body, res.status);
      if (res.status === 400 || res.status === 422)
        throw new ApiError('bad-request', body, res.status);
      if (res.status === 404) throw new ApiError('not-found', body, res.status);
      throw new ApiError('server', body, res.status);
    }
    return (await res.json()) as T;
  }

  return {
    analyze(req: AnalyzeRequest): Promise<AnalyzeResponse> {
      return request('/api/v1/analyze', {
        method: 'POST',
        body: JSON.stringify(req),
      });
    },

    async entities(q: string, limit = 8, signal?: AbortSignal): Promise<EntitySummary[]> {
      const body = await request<{ data?: EntitySummary[] }>(
        `/api/v1/entities?q=${encodeURIComponent(q)}&limit=${limit}`,
        { signal },
      );
      return body.data ?? [];
    },

    /**
     * Tag suggestions. The endpoint may not exist on older servers: any
     * failure degrades to "no suggestions".
     */
    async tags(prefix: string, limit = 8, signal?: AbortSignal): Promise<TagSummary[]> {
      try {
        const body = await request<{ data?: Array<TagSummary | string> }>(
          `/api/v1/tags?prefix=${encodeURIComponent(prefix)}&limit=${limit}`,
          { signal },
        );
        return (body.data ?? []).map((t) => (typeof t === 'string' ? { label: t } : t));
      } catch {
        return [];
      }
    },
  };
}

export type Client = ReturnType<typeof createClient>;
