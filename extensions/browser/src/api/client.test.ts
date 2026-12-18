import { createApiClient, type ApiClientConfig } from './client';
import type {
  CaptureElementRequest,
  CapturePageRequest,
  CaptureSelectionRequest,
  InboxRequest,
  Job,
  KnowledgeObject,
  Profile,
} from './types';
import {
  ApiError,
  describeError,
  Rejected,
  ServerError,
  Unauthorized,
  Unreachable,
} from './errors';

type Call = [string, RequestInit];

function respond(status: number, body: unknown = {}): Response {
  const text = typeof body === 'string' ? body : JSON.stringify(body);
  // jsdom has no Response; the client reads only status, ok and text().
  return { status, ok: status >= 200 && status < 300, text: async () => text } as Response;
}

/** Fake fetch answering every call with `res` (a Response, an Error to reject with, or a factory). */
function fakeFetch(res: Response | Error | ((url: string, init: RequestInit) => Promise<Response>)) {
  return jest.fn(async (url: string, init: RequestInit) => {
    if (typeof res === 'function') return res(url, init);
    if (res instanceof Error) throw res;
    return res;
  });
}

function client(fetchImpl: ReturnType<typeof fakeFetch>, extra: Partial<ApiClientConfig> = {}) {
  return createApiClient({
    baseUrl: 'http://h:1/',
    token: 'tok',
    fetchImpl: fetchImpl as unknown as typeof fetch,
    ...extra,
  });
}

const call = (f: ReturnType<typeof fakeFetch>, i = 0) => f.mock.calls[i] as unknown as Call;

const page = { url: 'https://e.x/a', title: 'A', content: 'body' };

describe('request headers', () => {
  it('sends the bearer token and JSON content type', async () => {
    const f = fakeFetch(respond(202, { job_id: 'j1' }));
    await expect(client(f).capturePage(page)).resolves.toEqual({ job_id: 'j1' });
    const [url, init] = call(f);
    expect(url).toBe('http://h:1/api/v1/capture/page');
    expect(init.method).toBe('POST');
    expect(init.headers).toEqual({ 'Content-Type': 'application/json', Authorization: 'Bearer tok' });
    expect(JSON.parse(init.body as string)).toEqual(page);
  });

  it('capture preview sends the URL and the pipeline only: no title, no page content', async () => {
    const answer = {
      pipeline: 'url.repo',
      strategy: 'github_repo_fetcher',
      fetched: { source: 'https://github.com/o/r', title: 'o/r', steps: ['github_repo_fetcher'] },
      word_estimate: 312,
    };
    const f = fakeFetch(respond(200, answer));
    await expect(client(f).capturePreview({ url: 'https://github.com/o/r', pipeline: 'url.repo' })).resolves.toEqual(answer);
    const [url, init] = call(f);
    expect(url).toBe('http://h:1/api/v1/capture/preview');
    expect(init.method).toBe('POST');
    expect(JSON.parse(init.body as string)).toEqual({ url: 'https://github.com/o/r', pipeline: 'url.repo' });
    await client(f).capturePreview({ url: 'https://github.com/o/r' });
    expect(JSON.parse(call(f, 1)[1].body as string)).toEqual({ url: 'https://github.com/o/r' });
  });

  it('omits Authorization when the token is empty', async () => {
    const f = fakeFetch(respond(200, { data: [], total: 0 }));
    await client(f, { token: '' }).search('x');
    expect(call(f)[1].headers).toEqual({ 'Content-Type': 'application/json' });
  });

  it('passes an abort signal on every call', async () => {
    const f = fakeFetch(respond(200, {}));
    await client(f).health();
    expect(call(f)[1].signal).toBeInstanceOf(AbortSignal);
  });
});

describe('cookies', () => {
  // Every method, so a new one that skips request() is caught here.
  const calls: Array<[string, (c: ReturnType<typeof client>) => Promise<unknown>]> = [
    ['health', (c) => c.health()],
    ['profiles', (c) => c.profiles()],
    ['pipelines', (c) => c.pipelines()],
    ['whoami', (c) => c.whoami()],
    ['capturePage', (c) => c.capturePage(page)],
    ['capturePreview', (c) => c.capturePreview({ url: 'u' })],
    ['captureSelection', (c) => c.captureSelection({ url: 'u', title: 't', selection: 's' })],
    ['captureElement', (c) => c.captureElement({ url: 'u', title: 't', elements: [{ selector: '#m', content: 'c' }] })],
    ['captureItem', (c) => c.captureItem({ content: 'c', list: { url: 'u' } })],
    ['inbox', (c) => c.inbox({ content: 'c' })],
    ['recentCaptures', (c) => c.recentCaptures()],
    ['job', (c) => c.job('j')],
    ['search', (c) => c.search('x')],
    ['lookup', (c) => c.lookup('x')],
    ['pageCaptures', (c) => c.pageCaptures('https://e.x/a')],
    ['object', (c) => c.object('o')],
    ['backlinks', (c) => c.backlinks('a.b')],
    ['entityStance', (c) => c.entityStance('a.b')],
    ['analyze', (c) => c.analyze({ content: 'u', type: 'url', source: 's', idempotency_key: 'k' })],
    ['entities', (c) => c.entities('a')],
    ['tags', (c) => c.tags('a')],
    ['suggestDraft', (c) => c.suggestDraft('tags', { title: 't' })],
    ['suggestQuery', (c) => c.suggestQuery('mentions', 'a')],
    ['entity', (c) => c.entity('a')],
    ['related', (c) => c.related({ url: 'u' })],
  ];

  it('covers every client method', () => {
    const f = fakeFetch(respond(200, {}));
    expect(calls.map(([name]) => name).sort()).toEqual(Object.keys(client(f)).sort());
  });

  it.each(calls)('%s sends only the client\'s headers: Content-Type and, with a token, its Authorization', async (_name, run) => {
    const body = { data: [], items: [], total: 0, job_id: 'j' };
    const withToken = fakeFetch(respond(200, body));
    await run(client(withToken));
    expect(call(withToken)[1].headers).toEqual({ 'Content-Type': 'application/json', Authorization: 'Bearer tok' });
    const noToken = fakeFetch(respond(200, body));
    await run(client(noToken, { token: '' }));
    expect(call(noToken)[1].headers).toEqual({ 'Content-Type': 'application/json' });
  });

  it.each(calls)('%s sends credentials: omit', async (_name, run) => {
    const f = fakeFetch(respond(200, { data: [], items: [], total: 0, job_id: 'j' }));
    await run(client(f));
    expect(f).toHaveBeenCalledTimes(1);
    expect(call(f)[1].credentials).toBe('omit');
  });
});

describe('error mapping', () => {
  it('maps 401 to Unauthorized', async () => {
    const f = fakeFetch(respond(401, { error: { code: 'UNAUTHORIZED', message: 'bad token' } }));
    const err = await client(f).job('j').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Unauthorized);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ kind: 'unauthorized', status: 401 });
  });

  it('maps 422 to Rejected carrying status and body', async () => {
    const body = { error: { code: 'INVALID_REQUEST', message: 'url is required', details: {} } };
    const f = fakeFetch(respond(422, body));
    const err = await client(f).capturePage(page).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Rejected);
    expect(err).toMatchObject({ kind: 'rejected', status: 422, body, code: 'INVALID_REQUEST' });
    expect((err as Rejected).message).toBe('url is required');
  });

  it.each([400, 403, 404, 409])('maps %i to Rejected', async (status) => {
    const f = fakeFetch(respond(status, 'plain text'));
    const err = await client(f).object('o').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Rejected);
    expect(err).toMatchObject({ status, body: 'plain text' });
  });

  it.each([500, 502, 503])('maps %i to ServerError', async (status) => {
    const f = fakeFetch(respond(status, { error: { code: 'X', message: 'boom' } }));
    const err = await client(f).object('o').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ServerError);
    expect(err).toMatchObject({ kind: 'server', status });
  });

  it('maps a network failure to Unreachable, never a raw TypeError', async () => {
    const f = fakeFetch(new TypeError('Failed to fetch'));
    const err = await client(f).capturePage(page).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Unreachable);
    expect(err).not.toBeInstanceOf(TypeError);
    expect(err).toMatchObject({ kind: 'unreachable', reason: 'network' });
  });

  it('maps an unparseable success body to ServerError', async () => {
    const f = fakeFetch(respond(200, '<html>proxy</html>'));
    const err = await client(f).job('j').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ServerError);
    expect(err).toMatchObject({ status: 200 });
  });
});

describe('timeouts', () => {
  beforeEach(() => jest.useFakeTimers());
  afterEach(() => jest.useRealTimers());

  /** A fetch that never answers and rejects like the platform once aborted. */
  const hanging = () =>
    fakeFetch(
      (_url, init) =>
        new Promise<Response>((_resolve, reject) => {
          init.signal?.addEventListener('abort', () =>
            reject(new DOMException('The operation was aborted.', 'AbortError')),
          );
        }),
    );

  it('aborts after timeoutMs and rejects with Unreachable(timeout)', async () => {
    const f = hanging();
    const p = client(f, { timeoutMs: 500 }).health();
    const settled = p.catch((e: unknown) => e);
    jest.advanceTimersByTime(499);
    expect(call(f)[1].signal?.aborted).toBe(false);
    jest.advanceTimersByTime(1);
    const err = await settled;
    expect(err).toBeInstanceOf(Unreachable);
    expect(err).toMatchObject({ reason: 'timeout' });
  });

  it('defaults to a 10s timeout', async () => {
    const f = hanging();
    const settled = client(f).health().catch((e: unknown) => e);
    jest.advanceTimersByTime(9_999);
    expect(call(f)[1].signal?.aborted).toBe(false);
    jest.advanceTimersByTime(1);
    await expect(settled).resolves.toMatchObject({ reason: 'timeout' });
  });

  it('clears the timer once the call settles', async () => {
    const f = fakeFetch(respond(200, {}));
    await client(f).health();
    expect(jest.getTimerCount()).toBe(0);
  });

  it('reports a caller abort as Unreachable(aborted)', async () => {
    const f = hanging();
    const ctrl = new AbortController();
    const settled = client(f).entities('a', 8, ctrl.signal).catch((e: unknown) => e);
    ctrl.abort();
    await expect(settled).resolves.toMatchObject({ kind: 'unreachable', reason: 'aborted' });
  });
});

describe('endpoints', () => {
  it('related posts the draft in the body, never in the URL; a null data reads as no rows', async () => {
    const f = fakeFetch(respond(200, { data: null, seen_before: null, embedding: 'none' }));
    const req = { url: 'https://example.com/a', title: 'T', content: 'draft text', mentions: ['@p.ada'], limit: 5 };
    await expect(client(f).related(req)).resolves.toEqual({ data: [], seen_before: null, embedding: 'none' });
    expect(call(f)[0]).toBe('http://h:1/api/v1/related');
    expect(call(f)[1].method).toBe('POST');
    expect(JSON.parse(call(f)[1].body as string)).toEqual(req);
  });

  it('captureSelection and captureElement post to their routes', async () => {
    const f = fakeFetch(() => Promise.resolve(respond(202, { job_id: 'j' })));
    const c = client(f);
    await c.captureSelection({ url: 'u', title: 't', selection: 's', hints: ['a'], idempotency_key: 'k' });
    await c.captureElement({ url: 'u', title: 't', elements: [{ selector: '#m', content: 'c' }] });
    expect(call(f, 0)[0]).toBe('http://h:1/api/v1/capture/selection');
    expect(JSON.parse(call(f, 0)[1].body as string)).toMatchObject({ selection: 's', idempotency_key: 'k' });
    expect(call(f, 1)[0]).toBe('http://h:1/api/v1/capture/element');
  });

  it('captureItem posts the item body to its route and answers either shape', async () => {
    const f = fakeFetch(() => Promise.resolve(respond(200, { object_id: 'o1', list_id: 'l1' })));
    const body = {
      content: 'Otters',
      source: 'https://papers.example.com/p/1',
      fields: { title: 'Otters' },
      list: { url: 'https://papers.example.com/search?q=otters', query: 'otters', pages: ['https://papers.example.com/search?q=otters'] },
      idempotency_key: 'k',
    };
    expect(await client(f).captureItem(body)).toEqual({ object_id: 'o1', list_id: 'l1' });
    expect(call(f)[0]).toBe('http://h:1/api/v1/capture/item');
    expect(call(f)[1].method).toBe('POST');
    expect(JSON.parse(call(f)[1].body as string)).toEqual(body);
  });

  it('inbox posts and returns the stored object', async () => {
    const obj = { id: 'o1', type: 'text', status: 'inbox' };
    const f = fakeFetch(respond(201, obj));
    await expect(client(f).inbox({ content: 'c', inbox_note: 'later' })).resolves.toEqual(obj);
    expect(call(f)[0]).toBe('http://h:1/api/v1/inbox');
    expect(call(f)[1].method).toBe('POST');
  });

  it('health reads /healthz', async () => {
    const f = fakeFetch(respond(200, { health: 'healthy', version: 'v1' }));
    await expect(client(f).health()).resolves.toMatchObject({ health: 'healthy' });
    expect(call(f)[0]).toBe('http://h:1/healthz');
    expect(call(f)[1].method).toBe('GET');
  });

  it('whoami reads the caller', async () => {
    const f = fakeFetch(respond(200, { principal: 'owner', roles: [], scopes: [], via: 'token' }));
    await expect(client(f).whoami()).resolves.toMatchObject({ principal: 'owner' });
    expect(call(f)[0]).toBe('http://h:1/api/v1/whoami');
    expect(call(f)[1].method).toBe('GET');
  });

  it('profiles reads the profile list', async () => {
    const rows = [{ slug: 'work', description: 'w', tags: ['a'], default: true }];
    const f = fakeFetch(respond(200, rows));
    await expect(client(f).profiles()).resolves.toEqual(rows);
    expect(call(f)[0]).toBe('http://h:1/api/v1/profiles');
  });

  it('pipelines reads the names of the pipelines in use: archived ones left out, null as none', async () => {
    const f = fakeFetch(
      respond(200, {
        pipelines: [
          { id: '1', name: 'article', description: 'Articles', archived: false, is_built_in: true },
          { id: '2', name: 'old', description: '', archived: true },
          { id: '3', name: 'paper', description: '' },
        ],
        total: 3,
      }),
    );
    await expect(client(f).pipelines()).resolves.toEqual([
      { name: 'article', description: 'Articles' },
      { name: 'paper', description: '' },
    ]);
    expect(call(f)[0]).toBe('http://h:1/api/v1/pipelines');
    expect(call(f)[1].method).toBe('GET');
    await expect(client(fakeFetch(respond(200, { pipelines: null, total: 0 }))).pipelines()).resolves.toEqual([]);
  });

  it('recentCaptures reads items', async () => {
    const jobs = [{ id: 'j', status: 'completed', pipeline: 'url.generic', source: 'u' }];
    const f = fakeFetch(respond(200, { items: jobs, total: 1 }));
    await expect(client(f).recentCaptures()).resolves.toEqual({ items: jobs, total: 1 });
    expect(call(f)[0]).toBe('http://h:1/api/v1/capture/recent');
  });

  it('job and object escape their id', async () => {
    const f = fakeFetch(() => Promise.resolve(respond(200, { id: 'x' })));
    await client(f).job('a/b');
    await client(f).object('c d');
    expect(call(f, 0)[0]).toBe('http://h:1/api/v1/jobs/a%2Fb');
    expect(call(f, 1)[0]).toBe('http://h:1/api/v1/objects/c%20d');
  });

  it('search encodes the RSQL query exactly once', async () => {
    const f = fakeFetch(respond(200, { data: [], total: 0 }));
    await expect(client(f).search('source==""')).resolves.toEqual({ data: [], total: 0 });
    const url = call(f)[0];
    expect(url).toBe('http://h:1/api/v1/search?q=source%3D%3D%22%22');
    expect(url).not.toContain('%25');
    expect(new URL(url).searchParams.get('q')).toBe('source==""');
  });

  it('search forwards limit, offset and profile', async () => {
    const f = fakeFetch(respond(200, { data: [], total: 0 }));
    await client(f).search('tags=in=(a b)', { limit: 5, offset: 10, profile: 'work' });
    const u = new URL(call(f)[0]);
    expect(u.searchParams.get('q')).toBe('tags=in=(a b)');
    expect(u.searchParams.get('limit')).toBe('5');
    expect(u.searchParams.get('offset')).toBe('10');
    expect(u.searchParams.get('profile')).toBe('work');
  });

  describe('pageCaptures', () => {
    const answer = (header: string | null, body: unknown = { data: null, total: 0 }) =>
      ({
        ...respond(200, body),
        headers: { get: (n: string) => (n.toLowerCase() === 'x-search-history' ? header : null) },
      }) as unknown as Response;

    it('asks for the selections captured from exactly that URL, recording no history', async () => {
      const f = fakeFetch(answer('off'));
      await client(f).pageCaptures('https://e.x/a?id=7');
      const u = new URL(call(f)[0]);
      expect(u.pathname).toBe('/api/v1/captures');
      expect([...u.searchParams]).toEqual([
        ['source', 'https://e.x/a?id=7'],
        ['kind', 'selection'],
        ['history', 'false'],
      ]);
      expect(call(f)[1].method).toBe('GET');
      expect(call(f)[1].body).toBeUndefined();
    });

    it('answers the rows, an empty list for null, next_cursor when more remain (null on the last page), and whether the server confirmed no history', async () => {
      const row = { object_id: 'o1', anchor: { exact: 'q', prefix: '', suffix: '' }, created_at: 't' };
      await expect(
        client(fakeFetch(answer('off', { data: [row], total: 1, next_cursor: 'c1' }))).pageCaptures('u'),
      ).resolves.toEqual({ data: [row], total: 1, next_cursor: 'c1', historyOff: true });
      await expect(client(fakeFetch(answer(null))).pageCaptures('u')).resolves.toEqual({
        data: [],
        total: 0,
        next_cursor: null,
        historyOff: false,
      });
    });

    it.each([[''], [7], [undefined]])(
      'reads the first page only: no cursor is sent, and next_cursor %p (not a non-empty string) is null',
      async (next) => {
        const f = fakeFetch(answer('off', { data: [], total: 0, next_cursor: next }));
        await expect(client(f).pageCaptures('u')).resolves.toEqual({
          data: [],
          total: 0,
          next_cursor: null,
          historyOff: true,
        });
        expect(new URL(call(f)[0]).searchParams.has('cursor')).toBe(false);
      },
    );

    it('reads next_cursor only: a cursor key is not taken for it', async () => {
      await expect(
        client(fakeFetch(answer('off', { data: [], total: 0, next_cursor: null, cursor: 'c1' }))).pageCaptures('u'),
      ).resolves.toEqual({ data: [], total: 0, next_cursor: null, historyOff: true });
    });
  });

  describe('lookup', () => {
    const withHeader = (value: string | null) =>
      ({
        ...respond(200, { data: [{ id: 'o1' }], total: 1 }),
        headers: { get: (n: string) => (n.toLowerCase() === 'x-search-history' ? value : null) },
      }) as unknown as Response;

    it('asks the server not to record the search and forwards limit and profile', async () => {
      const f = fakeFetch(withHeader('off'));
      await client(f).lookup('source=="https://e.x/a"', { limit: 5, profile: 'work' });
      const u = new URL(call(f)[0]);
      expect(u.pathname).toBe('/api/v1/search');
      expect(u.searchParams.get('q')).toBe('source=="https://e.x/a"');
      expect(u.searchParams.get('history')).toBe('false');
      expect(u.searchParams.get('limit')).toBe('5');
      expect(u.searchParams.get('profile')).toBe('work');
    });

    it('reports whether the server confirmed X-Search-History: off', async () => {
      await expect(client(fakeFetch(withHeader('off'))).lookup('q')).resolves.toEqual({
        data: [{ id: 'o1' }],
        total: 1,
        historyOff: true,
      });
      await expect(client(fakeFetch(withHeader(null))).lookup('q')).resolves.toMatchObject({ historyOff: false });
      await expect(client(fakeFetch(withHeader('on'))).lookup('q')).resolves.toMatchObject({ historyOff: false });
      // A response without headers at all is a server that did not confirm.
      const bare = fakeFetch(respond(200, { data: null, total: 0 }));
      await expect(client(bare).lookup('q')).resolves.toEqual({ data: [], total: 0, historyOff: false });
    });
  });

  it('backlinks returns the data rows', async () => {
    const f = fakeFetch(respond(200, { data: [{ id: 'o' }] }));
    await expect(client(f).backlinks('proj.foo')).resolves.toEqual([{ id: 'o' }]);
    expect(call(f)[0]).toBe('http://h:1/api/v1/entities/proj.foo/backlinks');
  });

  describe('entityStance', () => {
    const spread = { total: 3, by_stance: { agree: 2, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 1, none: 0 } };
    const answer = (header: string | null) =>
      ({
        ...respond(200, spread),
        headers: { get: (n: string) => (n.toLowerCase() === 'x-search-history' ? header : null) },
      }) as unknown as Response;

    it('reads the stance spread of the entity with history=false, no profile, nothing else sent', async () => {
      const f = fakeFetch(answer('off'));
      await expect(client(f).entityStance('proj.foo')).resolves.toEqual({ ...spread, historyOff: true });
      const u = new URL(call(f)[0]);
      expect(u.pathname).toBe('/api/v1/entities/proj.foo/stance');
      expect([...u.searchParams]).toEqual([['history', 'false']]);
      expect(call(f)[1].method).toBe('GET');
      expect(call(f)[1].body).toBeUndefined();
    });

    it('reports whether the server confirmed X-Search-History: off', async () => {
      await expect(client(fakeFetch(answer(null))).entityStance('a')).resolves.toMatchObject({ historyOff: false });
      await expect(client(fakeFetch(answer('on'))).entityStance('a')).resolves.toMatchObject({ historyOff: false });
      await expect(client(fakeFetch(respond(200, spread))).entityStance('a')).resolves.toMatchObject({ historyOff: false });
    });
  });

  it('analyze posts to /analyze', async () => {
    const f = fakeFetch(respond(202, { job_id: 'j1' }));
    const req = { content: 'u', type: 'url', source: 's', idempotency_key: 'k' } as const;
    await expect(client(f).analyze(req)).resolves.toEqual({ job_id: 'j1' });
    expect(call(f)[0]).toBe('http://h:1/api/v1/analyze');
  });

  it('entities reads data rows', async () => {
    const f = fakeFetch(respond(200, { data: [{ slug: 'a.b' }] }));
    await expect(client(f).entities('a b')).resolves.toEqual([{ slug: 'a.b' }]);
    expect(call(f)[0]).toBe('http://h:1/api/v1/entities?q=a%20b&limit=8');
  });

  it('tags degrades to [] on 404', async () => {
    const f = fakeFetch(respond(404, ''));
    await expect(client(f).tags('a')).resolves.toEqual([]);
  });

  it('tags reads {label,count} rows', async () => {
    const f = fakeFetch(respond(200, { data: [{ label: 'x', count: 2 }, 'y'] }));
    await expect(client(f).tags('')).resolves.toEqual([{ label: 'x', count: 2 }, { label: 'y' }]);
  });
});

/**
 * Wire shapes pinned to the Go handlers. Each key list is the struct's json
 * tags; a type that drifts from it fails tsc. Fixtures are the bodies the Go
 * handler tests post.
 */
type Same<A, B> = [A] extends [B] ? ([B] extends [A] ? true : false) : false;
const same = <A, B>(ok: Same<A, B>) => ok;

// captureSubmission, shared by every capture body.
type SubmissionKeys =
  | 'hints'
  | 'mentions'
  | 'note'
  | 'profile'
  | 'source_key'
  | 'idempotency_key'
  | 'sitting_id'
  | 'stance'
  | 'suggestions_feedback'
  | 'attach_to';
// Fields every capture*Request struct declares besides its own.
type CaptureCommonKeys =
  | 'url'
  | 'title'
  | 'pipeline'
  | 'auth_state'
  | 'expires_at'
  | 'expiry_scope'
  | 'encrypt'
  | 'encrypt_scope'
  | SubmissionKeys;

describe('object mentions', () => {
  // dpkms sends a stored object's mentions as URI records; the extension
  // reads them as the URI's canonical string, as the server prints it.
  const uriRecord = (id: string) => ({ Scheme: 'ctxt', Namespace: 'entity', ID: id, Query: '', Fragment: '', Original: '', Action: '' });
  const stored = { id: 'o1', type: 'text', created_at: 't', updated_at: 't', mentions: [uriRecord('person/ada'), '@org.acme', { Scheme: 'ctxt' }, 7, null] };
  const asText = ['ctxt://entity/person/ada', '@org.acme'];

  it('object, inbox, search, lookup and backlinks read them as strings; anything else is dropped', async () => {
    const f = fakeFetch((url) =>
      Promise.resolve(
        respond(
          200,
          url.includes('/search') || url.includes('/backlinks') ? { data: [stored], total: 1 } : stored,
        ),
      ),
    );
    const c = client(f);
    expect((await c.object('o1')).mentions).toEqual(asText);
    expect((await c.inbox({ content: 'c' })).mentions).toEqual(asText);
    expect((await c.search('q')).data[0].mentions).toEqual(asText);
    expect((await c.lookup('q')).data[0].mentions).toEqual(asText);
    expect((await c.backlinks('person/ada'))[0].mentions).toEqual(asText);
  });

  it('keeps the query and fragment of a URI record, as the canonical string does', async () => {
    const f = fakeFetch(respond(200, { ...stored, mentions: [{ ...uriRecord('p/a'), Query: 'x=1', Fragment: 'f' }] }));
    expect((await client(f).object('o1')).mentions).toEqual(['ctxt://entity/p/a?x=1#f']);
  });

  it('leaves an object without mentions as it came', async () => {
    const obj = { id: 'o1', type: 'text', created_at: 't', updated_at: 't' };
    const f = fakeFetch(respond(200, obj));
    expect(await client(f).object('o1')).toEqual(obj);
  });
});

describe('wire types', () => {
  it('capture bodies carry exactly the handler fields', () => {
    expect(same<keyof CapturePageRequest, CaptureCommonKeys | 'content'>(true)).toBe(true);
    expect(same<keyof CaptureSelectionRequest, CaptureCommonKeys | 'selection' | 'anchor'>(true)).toBe(true);
    expect(same<keyof CaptureElementRequest, CaptureCommonKeys | 'elements'>(true)).toBe(true);
  });

  it('inbox body carries exactly the handler fields', () => {
    type InboxKeys =
      | 'content'
      | 'type'
      | 'source'
      | 'inbox_note'
      | 'hints'
      | 'mentions'
      | 'profile'
      | 'stance'
      | 'idempotency_key'
      | 'expires_at'
      | 'expiry_scope'
      | 'encrypt'
      | 'encrypt_scope';
    expect(same<keyof InboxRequest, InboxKeys>(true)).toBe(true);
  });

  it('profile row matches profileDTO', () => {
    expect(same<keyof Profile, 'slug' | 'description' | 'tags' | 'default'>(true)).toBe(true);
  });

  it('job and object require the fields the server always sends', () => {
    type JobAlways =
      | 'id'
      | 'type'
      | 'status'
      | 'pipeline'
      | 'source'
      | 'result_id'
      | 'error'
      | 'retry_count'
      | 'max_retries'
      | 'created_at'
      | 'updated_at';
    type Required<T> = { [K in keyof T]-?: undefined extends T[K] ? never : K }[keyof T];
    expect(same<Required<Job>, JobAlways>(true)).toBe(true);
    expect(same<Required<KnowledgeObject>, 'id' | 'type' | 'created_at' | 'updated_at'>(true)).toBe(true);
  });

  // TestCapture_PassesThroughSubmissionFields (handlers_capture_test.go).
  const submission = (name: string) => ({
    hints: ['research', 'later'],
    mentions: ['@client.acme'],
    note: 'kickoff notes',
    profile: 'founder',
    source_key: `ext:${name}`,
    idempotency_key: `idem-${name}`,
  });

  it('posts the page fixture verbatim', async () => {
    const body: CapturePageRequest = {
      url: 'https://example.com/p',
      title: 'P',
      content: 'page body',
      ...submission('page'),
    };
    const f = fakeFetch(respond(202, { job_id: 'j' }));
    await client(f).capturePage(body);
    expect(call(f)[0]).toBe('http://h:1/api/v1/capture/page');
    expect(JSON.parse(call(f)[1].body as string)).toEqual(body);
  });

  it('posts the selection fixture verbatim', async () => {
    const body: CaptureSelectionRequest = {
      url: 'https://example.com/s',
      title: 'S',
      selection: 'selected text',
      pipeline: 'text.short',
      ...submission('selection'),
    };
    const f = fakeFetch(respond(202, { job_id: 'j' }));
    await client(f).captureSelection(body);
    expect(call(f)[0]).toBe('http://h:1/api/v1/capture/selection');
    expect(JSON.parse(call(f)[1].body as string)).toEqual(body);
  });

  it('posts the element fixture verbatim', async () => {
    const body: CaptureElementRequest = {
      url: 'https://example.com/e',
      title: 'E',
      elements: [{ selector: '#main', content: 'element text' }],
      pipeline: 'text.short',
      ...submission('element'),
    };
    const f = fakeFetch(respond(202, { job_id: 'j' }));
    await client(f).captureElement(body);
    expect(call(f)[0]).toBe('http://h:1/api/v1/capture/element');
    expect(JSON.parse(call(f)[1].body as string)).toEqual(body);
  });

  // The handlers encode a nil slice as null when nothing matches.
  it('recentCaptures reads null items as []', async () => {
    const f = fakeFetch(respond(200, { items: null, total: 0 }));
    await expect(client(f).recentCaptures()).resolves.toEqual({ items: [], total: 0 });
  });

  it('search reads null data as []', async () => {
    const f = fakeFetch(respond(200, { data: null, total: 0 }));
    await expect(client(f).search('x')).resolves.toEqual({ data: [], total: 0 });
  });
});

describe('describeError', () => {
  it('is friendly for every error class', () => {
    const errors = [
      new Unreachable('network'),
      new Unreachable('timeout'),
      new Unauthorized(),
      new Rejected(400, { error: { code: 'X', message: 'nope' } }),
      new Rejected(403, ''),
      new Rejected(404, ''),
      new ServerError(500, ''),
      new Error('raw'),
    ];
    for (const e of errors) expect(describeError(e)).not.toMatch(/ApiError|undefined|\[object/);
  });

  it('includes the server message for a rejection', () => {
    expect(describeError(new Rejected(422, { error: { code: 'X', message: 'url is required' } }))).toContain(
      'url is required',
    );
  });

  it('reads a structured-cloned error by kind', () => {
    const cloned = { ...new ServerError(502, ''), kind: 'server', status: 502 };
    expect(describeError(cloned)).toContain('502');
  });
});
