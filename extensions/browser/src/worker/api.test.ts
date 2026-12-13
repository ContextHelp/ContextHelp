/**
 * @jest-environment node
 */
import { describeError } from '../api/errors';
import type { AnalyzeRequest } from '../api/types';
import { CAPTURE_OFF, CaptureOff, type OutboundRules } from '../models/outbound';
import type { BoundToken } from '../server-change';
import { ApiService, serverConnection } from './api';
import type { Store } from './settings';

function store<T>(value: T): Store<T> & { value: T } {
  const s = { value, ready: Promise.resolve(), get: () => s.value, set: async (v: T) => void (s.value = v) };
  return s;
}

function noRules() {
  return { domainAllow: store<string[]>([]), domainDeny: store<string[]>([]), redactEnabled: store(false), redactCustom: store<string[]>([]) };
}

function setup(body: unknown = [], status = 200) {
  const calls: { url: string; auth?: string }[] = [];
  const fetchImpl = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const headers = (init?.headers ?? {}) as Record<string, string>;
    calls.push({ url: String(input), auth: headers.Authorization });
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
  }) as typeof fetch;
  const serverUrl = store('https://ctxt.example.test');
  const token = store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' });
  const api = new ApiService({ serverUrl, token, defaultServerUrl: 'https://default.example.test', fetchImpl, rules: noRules() });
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
    const rules = { ...noRules(), domainDeny: store(['x.test']), redactEnabled: store(true) };
    const c = await serverConnection({
      serverUrl: store('https://ctxt.example.test/'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' }),
      defaultServerUrl: 'https://default.example.test',
      fetchImpl,
      rules,
    });
    expect(c.serverUrl).toBe('https://ctxt.example.test');
    expect(c.rules).toEqual({ domainAllow: [], domainDeny: ['x.test'], redactEnabled: true, redactCustom: [] });
    await c.api.capturePage({ url: 'https://a.test/', title: 'a', content: 'x' });
    expect(calls).toEqual([{ url: 'https://ctxt.example.test/api/v1/capture/page', auth: 'Bearer t1' }]);
  });

  it('falls back to the build default, without the token, for an unusable saved URL', async () => {
    const c = await serverConnection({
      serverUrl: store('ftp://nope'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't1' }),
      defaultServerUrl: 'https://default.example.test',
      rules: noRules(),
    });
    expect(c.serverUrl).toBe('https://default.example.test');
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

describe('ApiService.analyze outbound rules', () => {
  const SECRET_CUSTOM = 'Project Nightjar';
  const OPENAI = 'sk-' + 'a'.repeat(24);

  function server(rules: Partial<OutboundRules> = {}) {
    const bodies: Record<string, unknown>[] = [];
    const fetchImpl = (async (_: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)) as Record<string, unknown>);
      return new Response(JSON.stringify({ job_id: 'j' }), { status: 202, headers: { 'Content-Type': 'application/json' } });
    }) as typeof fetch;
    const stores = {
      domainAllow: store<string[]>([]),
      domainDeny: store<string[]>([]),
      redactEnabled: store(true),
      redactCustom: store<string[]>([SECRET_CUSTOM]),
    };
    for (const [k, v] of Object.entries(rules)) (stores as Record<string, { value: unknown }>)[k].value = v;
    const api = new ApiService({
      serverUrl: store('https://ctxt.example.test'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't' }),
      defaultServerUrl: '',
      fetchImpl,
      rules: stores,
    });
    return { api, bodies, stores };
  }

  const req = (content: string, extra: Partial<AnalyzeRequest> = {}): AnalyzeRequest => ({
    content,
    type: 'url',
    source: 'browser-extension',
    idempotency_key: 'k',
    ...extra,
  });

  it.each([
    ['a denied host', { domainDeny: ['bank.example'] }, 'https://bank.example/a'],
    ['the bare domain of a denied *. entry', { domainDeny: ['*.bank.example'] }, 'https://bank.example/a'],
    ['a subdomain of a denied *. entry', { domainDeny: ['*.bank.example'] }, 'https://x.bank.example/a'],
    ['a host off the allow list', { domainAllow: ['docs.example'] }, 'https://news.example/a'],
    ['the bare domain of an allowed *. entry', { domainAllow: ['*.docs.example'] }, 'https://docs.example/a'],
    ['a page that is not http(s)', {}, 'file:///etc/hosts'],
  ])('refuses %s with CaptureOff and sends nothing', async (_, rules, url) => {
    const { api, bodies } = server(rules);
    const err = await api.analyze(req(url)).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(CaptureOff);
    expect(err).toMatchObject({ kind: 'capture-off', message: CAPTURE_OFF });
    expect(describeError(err)).toBe(CAPTURE_OFF);
    expect(bodies).toEqual([]);
  });

  it('reads the lists per call', async () => {
    const { api, bodies, stores } = server();
    await api.analyze(req('https://bank.example/a'));
    stores.domainDeny.value = ['bank.example'];
    await expect(api.analyze(req('https://bank.example/a'))).rejects.toBeInstanceOf(CaptureOff);
    expect(bodies).toHaveLength(1);
  });

  it('sends an allowed subdomain of an allowed *. entry', async () => {
    const { api, bodies } = server({ domainAllow: ['*.docs.example'] });
    await api.analyze(req('https://a.docs.example/x'));
    expect(bodies).toHaveLength(1);
  });

  it('redacts title, note, hints and mentions with the bundled rules and the exact text', async () => {
    const { api, bodies } = server();
    await api.analyze(
      req('https://example.com/a', {
        source_title: `${SECRET_CUSTOM} plan`,
        note: `key ${OPENAI} ssn 123-45-6789`,
        hints: [`about ${SECRET_CUSTOM}`],
        mentions: ['ctxt://entity/ok'],
      }),
    );
    expect(bodies[0]).toMatchObject({
      content: 'https://example.com/a',
      source_title: '[REDACTED] plan',
      note: 'key [OPENAI_KEY_REDACTED] ssn [SSN_REDACTED]',
      hints: ['about [REDACTED]'],
      mentions: ['ctxt://entity/ok'],
    });
    expect(JSON.stringify(bodies)).not.toContain(SECRET_CUSTOM);
    expect(JSON.stringify(bodies)).not.toContain(OPENAI);
  });

  it('redacts nothing when redaction is off', async () => {
    const { api, bodies } = server({ redactEnabled: false });
    await api.analyze(req('https://example.com/a', { source_title: SECRET_CUSTOM, note: OPENAI }));
    expect(bodies[0]).toMatchObject({ source_title: SECRET_CUSTOM, note: OPENAI });
  });

  it('sends the page URL as given: URLs are checked, not redacted', async () => {
    const url = 'https://example.com/someorg/somerepositoryname/blob/main/README';
    const { api, bodies } = server();
    await api.analyze(req(url));
    expect(bodies[0].content).toBe(url);
  });

  it('never puts the exact text into a refusal or a server error', async () => {
    const { api } = server({ domainDeny: ['bank.example'] });
    const off = await api.analyze(req('https://bank.example/a', { note: SECRET_CUSTOM })).catch((e: unknown) => e);
    expect(JSON.stringify({ ...(off as object), message: (off as Error).message, stack: (off as Error).stack })).not.toContain(
      SECRET_CUSTOM,
    );

    // A server that echoes the body back in its error sees only the redacted text.
    const echo = new ApiService({
      serverUrl: store('https://ctxt.example.test'),
      token: store<BoundToken>({ origin: 'https://ctxt.example.test', token: 't' }),
      defaultServerUrl: '',
      fetchImpl: (async (_: RequestInfo | URL, init?: RequestInit) =>
        new Response(JSON.stringify({ error: { code: 'invalid', message: `bad: ${String(init?.body)}` } }), {
          status: 400,
          headers: { 'Content-Type': 'application/json' },
        })) as typeof fetch,
      rules: { domainAllow: store([]), domainDeny: store([]), redactEnabled: store(true), redactCustom: store([SECRET_CUSTOM]) },
    });
    const rejected = await echo.analyze(req('https://example.com/a', { note: SECRET_CUSTOM })).catch((e: unknown) => e);
    expect(describeError(rejected)).not.toContain(SECRET_CUSTOM);
    expect((rejected as Error).message).not.toContain(SECRET_CUSTOM);
  });
});
