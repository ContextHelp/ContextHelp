/**
 * @jest-environment node
 */
import type { BoundToken } from '../server-change';
import { ApiService, serverConnection } from './api';
import type { Store } from './settings';
import { memoryGuarded } from './testing/storage';

function store<T>(value: T): Store<T> & { value: T } {
  const s = { value, ready: Promise.resolve(), get: () => s.value, set: async (v: T) => void (s.value = v) };
  return s;
}

function noRules() {
  return {
    domainAllow: memoryGuarded<string[]>('domainAllow', []),
    domainDeny: memoryGuarded<string[]>('domainDeny', []),
    redactPreset: memoryGuarded('redactPreset', 'off' as const),
    redactCustom: memoryGuarded<string[]>('redactCustom', []),
  };
}

function setup(body: unknown = [], status = 200) {
  const calls: { url: string; auth?: string }[] = [];
  const fetchImpl = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const headers = (init?.headers ?? {}) as Record<string, string>;
    calls.push({ url: String(input), auth: headers.Authorization });
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
  }) as typeof fetch;
  const serverUrl = memoryGuarded('serverUrl', 'https://ctxt.example.test');
  const token = store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' });
  const api = new ApiService({ serverUrl, token, fetchImpl, rules: noRules() });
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

  it.each(['invalid', 'unreadable', 'lost'] as const)('refuses every call, with no request, while the server setting is %s', async (cause) => {
    const { api, calls, serverUrl } = setup();
    serverUrl.cause = cause;
    await expect(api.tags('ab', 8)).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'serverUrl' });
    await expect(api.connect()).rejects.toMatchObject({ field: 'serverUrl' });
    expect(calls).toEqual([]);
  });

  it('lists pipelines from the configured server with the stored token', async () => {
    const { api, calls } = setup({ pipelines: [{ name: 'raw', description: '' }], total: 1 });
    expect(await api.pipelines()).toEqual([{ name: 'raw', description: '' }]);
    expect(calls).toEqual([{ url: 'https://ctxt.example.test/api/v1/pipelines', auth: 'Bearer t1' }]);
  });

  it('lists profiles from the configured server with the stored token', async () => {
    const { api, calls } = setup();
    expect(await api.profiles()).toEqual([]);
    expect(calls).toEqual([{ url: 'https://ctxt.example.test/api/v1/profiles', auth: 'Bearer t1' }]);
  });
});

describe('serverConnection', () => {
  it('reads server, token and outbound rules together, for the capture jobs', async () => {
    const calls: { url: string; auth?: string }[] = [];
    const fetchImpl = (async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), auth: ((init?.headers ?? {}) as Record<string, string>).Authorization });
      return new Response(JSON.stringify({ job_id: 'j' }), { status: 202, headers: { 'Content-Type': 'application/json' } });
    }) as typeof fetch;
    const rules = { ...noRules(), domainDeny: memoryGuarded('domainDeny', ['x.test']), redactPreset: memoryGuarded('redactPreset', 'default' as const) };
    const c = await serverConnection({
      serverUrl: memoryGuarded('serverUrl', 'https://ctxt.example.test'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' }),
      fetchImpl,
      rules,
    });
    expect(c.serverUrl).toBe('https://ctxt.example.test');
    expect(c.rules).toEqual({ domainAllow: [], domainDeny: ['x.test'], redactPreset: 'default' as const, redactCustom: [] });
    await c.api.capturePage({ url: 'https://a.test/', title: 'a', content: 'x' });
    expect(calls).toEqual([{ url: 'https://ctxt.example.test/api/v1/capture/page', auth: 'Bearer t1' }]);
  });

  it('refuses while the server setting cannot be read: never a build default', async () => {
    const serverUrl = memoryGuarded<string>('serverUrl');
    const token = store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' });
    await expect(serverConnection({ serverUrl, token, rules: noRules() })).rejects.toMatchObject({ field: 'serverUrl' });
  });

  it('refuses while a domain list cannot be read, never reading it as empty', async () => {
    const rules = { ...noRules(), domainAllow: memoryGuarded<string[]>('domainAllow') };
    const c = serverConnection({
      serverUrl: memoryGuarded('serverUrl', 'https://ctxt.example.test'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' }),
      rules,
    });
    await expect(c).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'domainAllow' });
  });

  it('redacts with the Default preset, and the exact text still readable, while the preset cannot be read', async () => {
    const rules = { ...noRules(), redactPreset: memoryGuarded<'default'>('redactPreset'), redactCustom: memoryGuarded('redactCustom', ['x']) };
    const c = await serverConnection({
      serverUrl: memoryGuarded('serverUrl', 'https://ctxt.example.test'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' }),
      rules,
    });
    expect(c.rules).toMatchObject({ redactPreset: 'default' as const, redactCustom: ['x'] });
  });

  it('keeps the preset, with no exact text, while the exact text cannot be read', async () => {
    const rules = { ...noRules(), redactPreset: memoryGuarded('redactPreset', 'strict' as const), redactCustom: memoryGuarded<string[]>('redactCustom') };
    const c = await serverConnection({
      serverUrl: memoryGuarded('serverUrl', 'https://ctxt.example.test'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' }),
      rules,
    });
    expect(c.rules).toMatchObject({ redactPreset: 'strict' as const, redactCustom: [] });
  });
});

describe('ApiService.isOwner', () => {
  it('is true when the stored token is the owner\'s', async () => {
    const { api, calls } = setup({ principal: 'owner', roles: ['admin'], scopes: [], via: 'token' });
    await expect(api.isOwner()).resolves.toBe(true);
    expect(calls).toEqual([{ url: 'https://ctxt.example.test/api/v1/whoami', auth: 'Bearer t1' }]);
  });

  it('is false for any other principal', async () => {
    const { api } = setup({ principal: 'prn_phone', roles: ['writer'], scopes: [], via: 'token', shared: { owner: 'Ada', policies: ['p'] } });
    await expect(api.isOwner()).resolves.toBe(false);
  });

  it('rejects when the caller cannot be read', async () => {
    const { api } = setup({ error: { code: 'INSUFFICIENT_SCOPE' } }, 403);
    await expect(api.isOwner()).rejects.toBeDefined();
  });
});
