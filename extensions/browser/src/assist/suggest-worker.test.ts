/**
 * @jest-environment node
 */
import { createApiClient } from '../api/client';
import type { OutboundRules } from '../models/outbound';
import { SettingsUnavailable } from '../models/settings';
import { EmbeddingKinds } from '../worker/embedding-kinds';
import { SuggestWorker, type SuggestTab } from './suggest-worker';

// The hosted decision, real unless a test flips it (a server opted in to hosted).
const mockRefusesHosted = jest.fn();
jest.mock('../models/hosted', () => {
  const actual = jest.requireActual('../models/hosted');
  return { ...actual, refusesHosted: (s: { serverUrl: string }) => mockRefusesHosted(s) ?? actual.refusesHosted(s) };
});
beforeEach(() => mockRefusesHosted.mockReset());

// Assembled at runtime so secret scanners do not flag this file.
const AWS_ACCESS = 'AKIA' + 'IOSFODNN7EXAMPLE';

type Call = { method: string; url: string; body?: unknown; auth?: string };

function setup({
  server = 'http://localhost:8080',
  rules = {},
  lookups = false,
  tab = { url: 'https://example.com/post?utm_source=x#top', title: 'A post', incognito: false },
  reply = (_c: Call): { status?: number; body: unknown } => ({ body: { data: [], model: 'local', embedding: 'none' } }),
  embeddings = new EmbeddingKinds(),
  profile = '' as string | null,
}: {
  server?: string;
  rules?: Partial<OutboundRules>;
  lookups?: boolean;
  tab?: SuggestTab | null;
  reply?: (c: Call) => { status?: number; body: unknown };
  embeddings?: EmbeddingKinds;
  /** The worker's profile on a server (the session's pick there, else the default); null: unknown. */
  profile?: string | null;
} = {}) {
  const calls: Call[] = [];
  const fetchImpl = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const headers = (init?.headers ?? {}) as Record<string, string>;
    const c: Call = {
      method: init?.method ?? 'GET',
      url: String(input),
      ...(init?.body ? { body: JSON.parse(String(init.body)) } : {}),
      auth: headers.Authorization,
    };
    calls.push(c);
    const r = reply(c);
    return new Response(JSON.stringify(r.body), { status: r.status ?? 200 });
  }) as typeof fetch;
  const profileAsked: string[] = [];
  const worker = new SuggestWorker({
    connect: async () => ({ serverUrl: server, api: createApiClient({ baseUrl: server, token: 't1', fetchImpl }) }),
    rules: async () => ({ domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [], ...rules }),
    lookupsEnabled: async () => lookups,
    tab: async () => {
      if (tab === null) throw new Error('No tab with id');
      return tab;
    },
    embeddings,
    profile: async (serverUrl) => {
      profileAsked.push(serverUrl);
      if (profile === null) throw new SettingsUnavailable('defaultProfile');
      return profile;
    },
  });
  return { worker, calls, embeddings, profileAsked };
}

const rowsReply = (c: Call) =>
  c.url.includes('/suggest/tags')
    ? { body: { data: [{ value: 'go', kind: 'tag', existing: true, count: 3 }, { value: 'two words', kind: 'tag', existing: true }], model: 'none', embedding: 'local' } }
    : { body: { data: [{ value: '@person.ada', kind: 'mention', existing: false, count: 0 }], model: 'none', embedding: 'local' } };

describe('suggest worker: draft (match-only)', () => {
  it('POSTs URL and title as JSON to both suggest endpoints, no content, nothing in the query string', async () => {
    const { worker, calls } = setup({ profile: 'work', reply: rowsReply });
    const answer = await worker.draft({ tabId: 5 });
    expect(calls.map((c) => [c.method, c.url])).toEqual([
      ['POST', 'http://localhost:8080/api/v1/suggest/tags'],
      ['POST', 'http://localhost:8080/api/v1/suggest/mentions'],
    ]);
    for (const c of calls) {
      expect(c.body).toEqual({ url: 'https://example.com/post', title: 'A post', profile: 'work', limit: 8, no_hosted_model: true });
      expect(c.body).not.toHaveProperty('content');
    }
    // Tag rows get their sigil; a label that cannot be typed as one token is left out.
    expect(answer?.rows).toEqual([
      { value: '#go', kind: 'tag', existing: true, count: 3 },
      { value: '@person.ada', kind: 'mention', existing: false, count: 0 },
    ]);
  });

  it('match-only even when the model is hosted: no draft content in the body', async () => {
    const { worker, calls } = setup({
      reply: (c) => ({ body: { data: [], model: c.method === 'GET' ? 'hosted' : 'none', embedding: 'hosted' } }),
    });
    await worker.prefix({ tabId: 5, sigil: '#', query: 'go' });
    const answer = await worker.draft({ tabId: 5 });
    for (const c of calls.filter((x) => x.method === 'POST')) expect(Object.keys(c.body as object).sort()).toEqual(['limit', 'no_hosted_model', 'title', 'url']);
    // The POST's "none" is what it used; the GET said what a draft would reach.
    expect(answer?.backends).toEqual({ model: 'hosted', embedding: 'hosted' });
  });

  it('asks the server to keep each draft off hosted models while no hosted opt-in exists', async () => {
    const { worker, calls } = setup({ reply: rowsReply });
    await worker.draft({ tabId: 5 });
    expect(calls).toHaveLength(2);
    for (const c of calls) expect((c.body as { no_hosted_model?: unknown }).no_hosted_model).toBe(true);
    expect(mockRefusesHosted).toHaveBeenCalledWith({ serverUrl: 'http://localhost:8080' });
  });

  it('leaves no_hosted_model out for a server opted in to hosted', async () => {
    mockRefusesHosted.mockReturnValue(false);
    const { worker, calls } = setup({ reply: rowsReply });
    await worker.draft({ tabId: 5 });
    expect(calls).toHaveLength(2);
    for (const c of calls) expect(c.body).not.toHaveProperty('no_hosted_model');
  });

  it('redacts the title whatever the redaction setting, and canonicalises the URL', async () => {
    const { worker, calls } = setup({
      rules: { redactPreset: 'off' as const, redactCustom: ['Secret Project'] },
      tab: { url: 'https://example.com/a/#x', title: `Secret Project ${AWS_ACCESS}`, incognito: false },
    });
    await worker.draft({ tabId: 5 });
    const body = calls[0].body as { title: string; url: string };
    expect(body.url).toBe('https://example.com/a');
    expect(body.title).not.toContain('Secret Project');
    expect(body.title).not.toContain(AWS_ACCESS);
  });

  it('leaves out a URL with a credential-shaped query key, keeping the title', async () => {
    const { worker, calls } = setup({ tab: { url: 'https://example.com/a?token=abc', title: 'A', incognito: false } });
    await worker.draft({ tabId: 5 });
    expect(calls[0].body).toEqual({ title: 'A', limit: 8, no_hosted_model: true });
  });

  it.each([
    ['a page the domain lists deny', { rules: { domainDeny: ['example.com'] } }],
    ['a page outside the allow list', { rules: { domainAllow: ['other.test'] } }],
    ['a non-loopback server without lookups', { server: 'https://ctxt.example.test' }],
    ['an incognito tab', { tab: { url: 'https://example.com/', title: 'A', incognito: true } }],
    ['a page that is not http(s)', { tab: { url: 'chrome://settings', title: 'S', incognito: false } }],
    ["a page of the server itself", { tab: { url: 'http://localhost:8080/ui', title: 'S', incognito: false } }],
    ['a closed tab', { tab: null }],
  ])('sends nothing for %s', async (_name, opts) => {
    const { worker, calls } = setup(opts as Parameters<typeof setup>[0]);
    expect(await worker.draft({ tabId: 5 })).toBeNull();
    expect(calls).toEqual([]);
  });

  it('sends nothing to a non-loopback server even with lookups saved on (lookups are in effect on a local server only)', async () => {
    const { worker, calls } = setup({ server: 'https://ctxt.example.test', lookups: true });
    expect(await worker.draft({ tabId: 5 })).toBeNull();
    expect(await worker.prefix({ tabId: 5, sigil: '#', query: 'go' })).toBeNull();
    expect(calls).toEqual([]);
  });

  it('a refused half (non-owner, 403) gives the other half; both refused rejects', async () => {
    const half = setup({ reply: (c) => (c.url.includes('mentions') ? { status: 403, body: { error: { code: 'NOT_SHARED' } } } : rowsReply(c)) });
    expect((await half.worker.draft({ tabId: 5 }))?.rows.map((r) => r.value)).toEqual(['#go']);
    const none = setup({ reply: () => ({ status: 403, body: { error: { code: 'NOT_SHARED' } } }) });
    await expect(none.worker.draft({ tabId: 5 })).rejects.toBeTruthy();
  });
});

describe('suggest worker: the profile is the worker’s', () => {
  it("draft and prefix send the worker's profile on the server in effect; a page's is ignored", async () => {
    const { worker, calls, profileAsked } = setup({ profile: 'research', reply: rowsReply });
    await worker.draft({ tabId: 5, profile: 'work' } as never);
    await worker.prefix({ tabId: 5, sigil: '#', query: 'go', profile: 'work' } as never);
    expect(profileAsked).toEqual(['http://localhost:8080', 'http://localhost:8080']);
    expect(calls.slice(0, 2).map((c) => (c.body as { profile?: string }).profile)).toEqual(['research', 'research']);
    expect(calls[2].url).toBe('http://localhost:8080/api/v1/suggest/tags?q=go&profile=research&limit=8');
  });

  it('no profile (empty): none is sent', async () => {
    const { worker, calls } = setup({ profile: '' });
    await worker.draft({ tabId: 5 });
    await worker.prefix({ tabId: 5, sigil: '#', query: 'go' });
    expect(calls[0].body).not.toHaveProperty('profile');
    expect(calls[2].url).toBe('http://localhost:8080/api/v1/suggest/tags?q=go&limit=8');
  });

  it('a profile that cannot be known (no pick, default unreadable): nothing is sent, refused', async () => {
    const { worker, calls } = setup({ profile: null });
    await expect(worker.draft({ tabId: 5 })).rejects.toBeInstanceOf(SettingsUnavailable);
    await expect(worker.prefix({ tabId: 5, sigil: '#', query: 'go' })).rejects.toBeInstanceOf(SettingsUnavailable);
    expect(calls).toEqual([]);
  });

  it('a request that may not go out does not read the profile', async () => {
    const { worker, profileAsked } = setup({ server: 'https://kb.example.test' });
    expect(await worker.draft({ tabId: 5 })).toBeNull();
    expect(profileAsked).toEqual([]);
  });
});

describe('suggest worker: prefix', () => {
  it('GETs the typed token as q, tags without the sigil, and reads both backends', async () => {
    const { worker, calls } = setup({ profile: 'work', reply: () => ({ body: { data: [{ value: 'go', kind: 'tag', existing: true, count: 2 }], model: 'local', embedding: 'hosted' } }) });
    const answer = await worker.prefix({ tabId: 5, sigil: '#', query: 'go' });
    expect(calls).toEqual([
      { method: 'GET', url: 'http://localhost:8080/api/v1/suggest/tags?q=go&profile=work&limit=8', auth: 'Bearer t1' },
    ]);
    expect(answer).toEqual({ rows: [{ value: '#go', kind: 'tag', existing: true, count: 2 }], backends: { model: 'local', embedding: 'hosted' } });
  });

  it('a dotted mention is sent in mention form; a bare one as typed', async () => {
    const { worker, calls } = setup();
    await worker.prefix({ tabId: 5, sigil: '@', query: 'person/ad' });
    await worker.prefix({ tabId: 5, sigil: '@', query: 'ada' });
    expect(calls.map((c) => c.url)).toEqual([
      'http://localhost:8080/api/v1/suggest/mentions?q=%40person.ad&limit=8',
      'http://localhost:8080/api/v1/suggest/mentions?q=ada&limit=8',
    ]);
  });

  it(`sends a token of 64 characters, not one of 65`, async () => {
    const { worker, calls } = setup();
    expect(await worker.prefix({ tabId: 5, sigil: '#', query: 'é'.repeat(64) })).not.toBeNull();
    expect(await worker.prefix({ tabId: 5, sigil: '#', query: 'a'.repeat(65) })).toBeNull();
    expect(calls).toHaveLength(1);
  });

  it('sends no prefix GET for a page the domain lists deny, or an empty token', async () => {
    const { worker, calls } = setup({ rules: { domainDeny: ['example.com'] } });
    expect(await worker.prefix({ tabId: 5, sigil: '#', query: 'go' })).toBeNull();
    const open = setup();
    expect(await open.worker.prefix({ tabId: 5, sigil: '#', query: '' })).toBeNull();
    expect([...calls, ...open.calls]).toEqual([]);
  });

  it('refuses a malformed request before anything is read', async () => {
    const { worker, calls } = setup();
    await expect(worker.prefix({ tabId: 5, sigil: '!' as '#', query: 'go' })).rejects.toBeInstanceOf(TypeError);
    await expect(worker.draft({ tabId: 'x' as unknown as number })).rejects.toBeInstanceOf(TypeError);
    expect(calls).toEqual([]);
  });

  it('remembers backends per server: another server starts unknown', async () => {
    let server = 'http://localhost:8080';
    const fetchImpl = (async () => new Response(JSON.stringify({ data: [], model: 'hosted', embedding: 'local' }))) as typeof fetch;
    const silent = (async () => new Response(JSON.stringify({ data: [] }))) as typeof fetch;
    let impl = fetchImpl;
    const worker = new SuggestWorker({
      connect: async () => ({ serverUrl: server, api: createApiClient({ baseUrl: server, fetchImpl: (i, n) => impl(i, n) }) }),
      rules: async () => ({ domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] }),
      lookupsEnabled: async () => false,
      tab: async () => ({ url: 'https://example.com/', title: 'A', incognito: false }),
      embeddings: new EmbeddingKinds(),
      profile: async () => '',
    });
    await worker.prefix({ tabId: 1, sigil: '#', query: 'a' });
    impl = silent;
    expect((await worker.prefix({ tabId: 1, sigil: '#', query: 'b' }))?.backends).toEqual({ model: 'hosted', embedding: 'local' });
    server = 'http://127.0.0.1:9090';
    expect((await worker.prefix({ tabId: 1, sigil: '#', query: 'b' }))?.backends).toEqual({ model: null, embedding: null });
  });
});

describe('suggest worker: the embedder kind shared with related (ADR-092 rule 18)', () => {
  const ORIGIN = 'http://localhost:8080';

  it("every answer, GET or POST, sets the server's kind in the shared EmbeddingKinds", async () => {
    let embedding = 'hosted';
    const { worker, embeddings } = setup({ reply: () => ({ body: { data: [], model: 'none', embedding } }) });
    await worker.prefix({ tabId: 5, sigil: '#', query: 'go' });
    expect(embeddings.get(ORIGIN)).toBe('hosted');
    embedding = 'local';
    await worker.draft({ tabId: 5 });
    expect(embeddings.get(ORIGIN)).toBe('local');
    embedding = 'none';
    await worker.prefix({ tabId: 5, sigil: '@', query: 'ada' });
    expect(embeddings.get(ORIGIN)).toBe('none');
  });

  it('an answer silent on the kind, or naming an unknown one, leaves it; the backends show the shared kind', async () => {
    const embeddings = new EmbeddingKinds();
    embeddings.note(ORIGIN, 'hosted');
    let body: Record<string, unknown> = { data: [], model: 'local' };
    const { worker } = setup({ embeddings, reply: () => ({ body }) });
    expect((await worker.prefix({ tabId: 5, sigil: '#', query: 'go' }))?.backends).toEqual({ model: 'local', embedding: 'hosted' });
    body = { data: [], model: 'local', embedding: 'cloud' };
    expect((await worker.prefix({ tabId: 5, sigil: '#', query: 'go' }))?.backends).toEqual({ model: 'local', embedding: 'hosted' });
    expect(embeddings.get(ORIGIN)).toBe('hosted');
  });

  it('nothing sent, nothing learned: a refused page leaves the kind as it was', async () => {
    const { worker, embeddings } = setup({ rules: { domainDeny: ['example.com'] }, reply: () => ({ body: { data: [], embedding: 'local' } }) });
    await worker.prefix({ tabId: 5, sigil: '#', query: 'go' });
    await worker.draft({ tabId: 5 });
    expect(embeddings.get(ORIGIN)).toBeUndefined();
  });
});
