import { createApiClient } from '../api/client';
import type { KnowledgeObject } from '../api/types';
import { KnowledgeWorker, MAX_PAGE } from './knowledge';

const SERVER = 'http://localhost:8080';

function obj(id: string): KnowledgeObject {
  return { id, type: 'article', created_at: '', updated_at: '' };
}

/** A server over a recording fetch: every request the worker makes, as sent. */
function world(opts: { profile?: string; total?: number; items?: KnowledgeObject[] } = {}) {
  const requests: Array<{ url: URL; method: string; headers: Record<string, string>; body?: unknown }> = [];
  const fetchImpl = jest.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    requests.push({
      url,
      method: init?.method ?? 'GET',
      headers: (init?.headers ?? {}) as Record<string, string>,
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    });
    let body: unknown = obj('o1');
    if (url.pathname === '/api/v1/search') body = { data: opts.items ?? [obj('a'), obj('b')], total: opts.total ?? 2 };
    if (url.pathname.endsWith('/backlinks')) body = { data: [obj('b1')] };
    if (url.pathname.startsWith('/api/v1/entities/') && !url.pathname.endsWith('/backlinks'))
      body = { slug: decodeURIComponent(url.pathname.split('/').pop()!) };
    const text = JSON.stringify(body);
    // jsdom has no Response; the client reads only status, ok and text().
    return { status: 200, ok: true, text: async () => text } as Response;
  });
  const profile = jest.fn(async () => opts.profile ?? '');
  const worker = new KnowledgeWorker({
    connect: async () => ({ serverUrl: SERVER, api: createApiClient({ baseUrl: SERVER, token: 't', fetchImpl }) }),
    profile,
  });
  return { worker, requests, fetchImpl, profile };
}

describe('knowledge worker', () => {
  describe('search', () => {
    it('resolves the profile in the worker, never from the page', async () => {
      const w = world({ profile: 'work' });
      await w.worker.search('rust', { profile: 'evil', limit: 20 });
      expect(w.requests[0].url.searchParams.get('profile')).toBe('work');
      expect(w.profile).toHaveBeenCalledWith(SERVER);
    });

    it('sends no profile when the worker resolves none, whatever the page says', async () => {
      const w = world({ profile: '' });
      await w.worker.search('rust', { profile: 'evil', limit: 20 });
      expect(w.requests[0].url.searchParams.has('profile')).toBe(false);
    });

    it('pages by cursor: the next cursor is the next offset, none on the last page', async () => {
      const w = world({ total: 5 });
      const first = await w.worker.search('q', { profile: null, limit: 2 });
      expect(first).toEqual({ items: [obj('a'), obj('b')], total: 5, cursor: '2' });
      const second = await w.worker.search('q', { profile: null, limit: 2, cursor: '2' });
      expect(w.requests[1].url.searchParams.get('offset')).toBe('2');
      expect(second.cursor).toBe('4');
      const last = await w.worker.search('q', { profile: null, limit: 2, cursor: '4' });
      expect(last.cursor).toBeUndefined();
    });

    it.each(['2&history=true', '-1', '1e3', 'abc', '9999999999', ' 2'])(
      'refuses cursor %p before any request (no query injection)',
      async (cursor) => {
        const w = world();
        await expect(w.worker.search('q', { profile: null, limit: 2, cursor })).rejects.toThrow(/cursor/);
        expect(w.fetchImpl).not.toHaveBeenCalled();
      },
    );

    it('encodes the query once; nothing in it adds a parameter', async () => {
      const w = world();
      await w.worker.search('a&history=false&profile=x', { profile: null, limit: 2 });
      const p = w.requests[0].url.searchParams;
      expect(p.get('q')).toBe('a&history=false&profile=x');
      expect(p.has('history')).toBe(false);
      expect(p.has('profile')).toBe(false);
    });

    it('bounds the page size', async () => {
      const w = world();
      await w.worker.search('q', { profile: null, limit: 10_000 });
      await w.worker.search('q', { profile: null, limit: 0 });
      await w.worker.search('q', { profile: null, limit: Number.NaN });
      expect(w.requests.map((r) => r.url.searchParams.get('limit'))).toEqual([String(MAX_PAGE), '1', '20']);
    });

    it('refuses an empty or oversized query', async () => {
      const w = world();
      await expect(w.worker.search('  ', { profile: null, limit: 2 })).rejects.toThrow();
      await expect(w.worker.search('x'.repeat(5000), { profile: null, limit: 2 })).rejects.toThrow();
      expect(w.fetchImpl).not.toHaveBeenCalled();
    });
  });

  it('encodes object ids and entity slugs as one path segment', async () => {
    const w = world();
    await w.worker.objects.get('../settings?x=1');
    await w.worker.entities.get('acme/../x');
    await w.worker.entities.backlinks('a b');
    expect(w.requests.map((r) => r.url.pathname)).toEqual([
      '/api/v1/objects/..%2Fsettings%3Fx%3D1',
      '/api/v1/entities/acme%2F..%2Fx',
      '/api/v1/entities/a%20b/backlinks',
    ]);
  });

  it('backlinks come as one page', async () => {
    const w = world();
    await expect(w.worker.entities.backlinks('acme')).resolves.toEqual({ items: [obj('b1')] });
  });

  describe('patch', () => {
    it('forwards known keys only, with If-Match', async () => {
      const w = world();
      await w.worker.objects.patch(
        'o1',
        { title: 'T', tags: ['a'], stance: null, evil: 1, profile_id: 'x' } as never,
        { ifMatch: 3 },
      );
      const r = w.requests[0];
      expect(r.method).toBe('PATCH');
      expect(r.url.pathname).toBe('/api/v1/objects/o1');
      expect(r.body).toEqual({ title: 'T', tags: ['a'], stance: null });
      expect(r.headers['If-Match']).toBe('"3"');
    });

    it.each([0, -1, 1.5, Number.MAX_SAFE_INTEGER + 1, '3', Number.NaN])('refuses ifMatch %p', async (v) => {
      const w = world();
      await expect(w.worker.objects.patch('o1', { title: 'T' }, { ifMatch: v as number })).rejects.toThrow(/ifMatch/);
      expect(w.fetchImpl).not.toHaveBeenCalled();
    });

    it('refuses a patch with no known key, or a mistyped one', async () => {
      const w = world();
      await expect(w.worker.objects.patch('o1', { evil: 1 } as never)).rejects.toThrow();
      await expect(w.worker.objects.patch('o1', { tags: 'a' } as never)).rejects.toThrow();
      await expect(w.worker.objects.patch('o1', { stance: 'loved' } as never)).rejects.toThrow();
      expect(w.fetchImpl).not.toHaveBeenCalled();
    });
  });

  it('object history and lists are not supported by the server', async () => {
    const w = world();
    await expect(w.worker.objects.history()).rejects.toMatchObject({ name: 'NotSupported' });
    await expect(w.worker.lists.get()).rejects.toMatchObject({ name: 'NotSupported' });
  });
});
