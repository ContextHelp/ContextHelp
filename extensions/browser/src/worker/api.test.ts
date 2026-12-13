/**
 * @jest-environment node
 */
import type { BoundToken } from '../server-change';
import { ApiService } from './api';
import type { Store } from './settings';

function store<T>(value: T): Store<T> & { value: T } {
  const s = { value, ready: Promise.resolve(), get: () => s.value, set: async (v: T) => void (s.value = v) };
  return s;
}

function setup() {
  const calls: { url: string; auth?: string }[] = [];
  const fetchImpl = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const headers = (init?.headers ?? {}) as Record<string, string>;
    calls.push({ url: String(input), auth: headers.Authorization });
    return new Response(JSON.stringify([]), { status: 200, headers: { 'Content-Type': 'application/json' } });
  }) as typeof fetch;
  const serverUrl = store('https://ctxt.example.test');
  const token = store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' });
  const api = new ApiService({ serverUrl, token, defaultServerUrl: 'https://default.example.test', fetchImpl });
  return { api, calls, serverUrl, token };
}

describe('ApiService', () => {
  it('calls the configured server with the stored token', async () => {
    const { api, calls } = setup();
    await api.tags('ab', 8);
    expect(calls).toEqual([{ url: expect.stringMatching(/^https:\/\/ctxt\.example\.test\/api\/v1\/tags\?/), auth: 'Bearer t1' }]);
  });

  it('reads server and token per call', async () => {
    const { api, calls, serverUrl, token } = setup();
    await api.entities('x', 8);
    serverUrl.value = 'https://other.example.test';
    token.value = { origin: 'https://other.example.test', token: 't2' };
    await api.entities('x', 8);
    expect(calls[1]).toEqual({ url: expect.stringMatching(/^https:\/\/other\.example\.test\//), auth: 'Bearer t2' });
  });

  it.each(['https://other.example.test', 'https://ctxt.example.test:8443', 'http://127.0.0.1:8080'])(
    'sends no token to %s, a server it was not saved for',
    async (url) => {
      const { api, calls, serverUrl } = setup();
      serverUrl.value = url;
      await api.tags('ab', 8);
      expect(calls).toEqual([{ url: expect.stringContaining(new URL(url).host), auth: undefined }]);
    },
  );

  it('sends the token to another path on its own origin', async () => {
    const { api, calls, serverUrl } = setup();
    serverUrl.value = 'https://ctxt.example.test/ctxt';
    await api.tags('ab', 8);
    expect(calls[0].auth).toBe('Bearer t1');
  });

  it('sends no token to the build default when the saved URL is unusable', async () => {
    const { api, calls, serverUrl } = setup();
    serverUrl.value = 'not a url';
    await api.tags('ab', 8);
    expect(calls[0].auth).toBeUndefined();
  });

  it('falls back to the build default for an unusable saved URL', async () => {
    const { api, calls, serverUrl } = setup();
    serverUrl.value = 'not a url';
    await api.tags('ab', 8);
    expect(calls[0].url).toMatch(/^https:\/\/default\.example\.test\//);
  });
});
