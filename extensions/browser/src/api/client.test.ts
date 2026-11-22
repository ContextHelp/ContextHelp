import { createClient, describeError } from './client';
import { ApiError } from './types';

function mockFetch(res: Partial<Response> | Error) {
  const fn = jest.fn(async () => {
    if (res instanceof Error) throw res;
    return res as Response;
  });
  (globalThis as { fetch: unknown }).fetch = fn;
  return fn;
}
const ok = (body: unknown, status = 200) =>
  ({ ok: true, status, json: async () => body, text: async () => '' }) as Partial<Response>;
const fail = (status: number, text = '') =>
  ({ ok: false, status, text: async () => text }) as Partial<Response>;

const req = { content: 'u', type: 'url', source: 's', idempotency_key: 'k' } as const;

describe('client', () => {
  it('posts JSON with a bearer token', async () => {
    const f = mockFetch(ok({ job_id: 'j1' }, 202));
    const c = createClient({ serverUrl: 'http://h:1/', apiToken: 'tok' });
    await expect(c.analyze(req)).resolves.toEqual({ job_id: 'j1' });
    const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('http://h:1/api/v1/analyze');
    expect(init.headers).toEqual({ 'Content-Type': 'application/json', Authorization: 'Bearer tok' });
  });
  it('omits Authorization without a token', async () => {
    const f = mockFetch(ok({ job_id: 'j' }));
    await createClient({ serverUrl: 'http://h' }).analyze(req);
    const init = (f.mock.calls[0] as unknown as [string, RequestInit])[1];
    expect(init.headers).toEqual({ 'Content-Type': 'application/json' });
  });
  it.each([
    [401, 'unauthorized'],
    [400, 'bad-request'],
    [404, 'not-found'],
    [500, 'server'],
  ])('maps HTTP %i to %s', async (status, kind) => {
    mockFetch(fail(status));
    await expect(createClient({ serverUrl: 'http://h' }).analyze(req)).rejects.toMatchObject({ kind });
  });
  it('maps fetch rejection to network', async () => {
    mockFetch(new TypeError('Failed to fetch'));
    await expect(createClient({ serverUrl: 'http://h' }).analyze(req)).rejects.toMatchObject({
      kind: 'network',
    });
  });
  it('tags() degrades to [] on 404', async () => {
    mockFetch(fail(404));
    await expect(createClient({ serverUrl: 'http://h' }).tags('a')).resolves.toEqual([]);
  });
  it('tags() reads {label,count} rows', async () => {
    mockFetch(ok({ data: [{ label: 'x', count: 2 }] }));
    await expect(createClient({ serverUrl: 'http://h' }).tags('')).resolves.toEqual([{ label: 'x', count: 2 }]);
  });
  it('entities() reads data rows', async () => {
    const f = mockFetch(ok({ data: [{ slug: 'a.b' }] }));
    await expect(createClient({ serverUrl: 'http://h' }).entities('a b')).resolves.toEqual([{ slug: 'a.b' }]);
    expect((f.mock.calls[0] as unknown as [string])[0]).toBe('http://h/api/v1/entities?q=a%20b&limit=8');
  });
  it('describeError is friendly per kind', () => {
    for (const kind of ['unauthorized', 'bad-request', 'not-found', 'server', 'network'] as const) {
      expect(describeError(new ApiError(kind, 'm', 500))).not.toMatch(/ApiError|undefined/);
    }
  });
});
