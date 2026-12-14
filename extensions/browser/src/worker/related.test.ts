/** @jest-environment node */
/**
 * Related and seen-before in the worker (FR-19, ADR-092 rules 8, 18): the
 * tab is read from the browser, the lookup, domain and redaction rules
 * apply, and the title and typed text go out only when the server's
 * embedder is known not to be hosted. Every body is asserted as posted,
 * through the real API client against a fake server.
 */
import { createApiClient } from '../api/client';
import type { RelatedDraftResponse, SuggestResponse } from '../api/types';
import type { OutboundRules } from '../models/outbound';
import { SettingsUnavailable } from '../models/settings';
import type { TabFacts } from './capture';
import { EmbeddingKinds, RelatedWorker } from './related';

// The hosted decision, real unless a test flips it (a server opted in to hosted).
const mockRefusesHosted = jest.fn();
jest.mock('../models/hosted', () => {
  const actual = jest.requireActual('../models/hosted');
  return { ...actual, refusesHosted: (s: { serverUrl: string }) => mockRefusesHosted(s) ?? actual.refusesHosted(s) };
});
beforeEach(() => mockRefusesHosted.mockReset());

const LOCAL = 'http://127.0.0.1:8080';
const REMOTE = 'https://kb.example.test';
const PAGE = 'https://example.com/post?id=7';
const TAB = 5;
const GH = 'ghp_' + 'c'.repeat(36);

const ANSWER: RelatedDraftResponse = {
  data: [
    { object_id: 'o4', title: 'Notes with Ada', type: 'note', created_at: '2026-10-28T14:10:00Z', reason: 'shared_mention', stance: null },
    { object_id: 'o9', title: 'Orbital primer', type: 'article', created_at: '2026-11-02T09:00:00Z', reason: 'same_source', stance: 'lean-agree' },
  ],
  seen_before: { object_id: 'o9', captured_at: '2026-11-02T09:00:00Z', count: 2 },
  embedding: 'none',
};

/** What the server's GET /suggest/tags answers: an embedder kind, a 404 (an older server), or a held answer. */
type Probe = string | 'missing' | { held: Promise<string> };

function world(
  opts: {
    serverUrl?: string;
    lookups?: boolean;
    rules?: Partial<OutboundRules>;
    answer?: RelatedDraftResponse;
    probe?: Probe;
    /** The worker's profile on a server (the session's pick there, else the default); null: unknown. */
    profile?: string | null;
  } = {},
) {
  const posted: Array<{ path: string; search: string; body: Record<string, unknown> }> = [];
  const probes: Array<{ origin: string; path: string; search: string; method: string; body: unknown }> = [];
  const probe: Probe = opts.probe ?? 'missing';
  // A related answer names the same embedder the probe did, as one server does.
  let answer = opts.answer ?? { ...ANSWER, embedding: probe === 'local' || probe === 'hosted' ? probe : 'none' };
  const fetchImpl = (async (url: string, init: RequestInit) => {
    const u = new URL(url);
    if (u.pathname === '/api/v1/suggest/tags') {
      probes.push({ origin: u.origin, path: u.pathname, search: u.search, method: String(init.method), body: init.body });
      if (probe === 'missing') return new Response(JSON.stringify({ error: { code: 'NOT_FOUND', message: 'no route' } }), { status: 404 });
      const embedding = typeof probe === 'string' ? probe : await probe.held;
      return new Response(JSON.stringify({ data: [], model: 'none', embedding }), { status: 200 });
    }
    posted.push({ path: u.pathname, search: u.search, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    return new Response(JSON.stringify(answer), { status: 200 });
  }) as unknown as typeof fetch;
  let serverUrl = opts.serverUrl ?? LOCAL;
  const rules: OutboundRules = { domainAllow: [], domainDeny: [], redactEnabled: true, redactCustom: [], ...opts.rules };
  const tabs = new Map<number, TabFacts & { title?: string }>([[TAB, { url: PAGE, incognito: false, title: `Orbital ${GH}` }]]);
  const embeddings = new EmbeddingKinds();
  const profileAsked: string[] = [];
  const worker = new RelatedWorker({
    connect: async () => ({ serverUrl, rules, api: createApiClient({ baseUrl: serverUrl, token: 't', fetchImpl }) }),
    lookupsEnabled: async () => opts.lookups ?? true,
    profile: async (server) => {
      profileAsked.push(server);
      if (opts.profile === null) throw new SettingsUnavailable('defaultProfile');
      return opts.profile ?? 'work';
    },
    tabInfo: {
      get: async (id) => {
        const t = tabs.get(id);
        if (!t) throw new Error(`No tab with id: ${id}.`);
        return t;
      },
    },
    embeddings,
  });
  return {
    worker,
    posted,
    probes,
    profileAsked,
    tabs,
    embeddings,
    serverOrigin: new URL(serverUrl).origin,
    setAnswer: (a: RelatedDraftResponse) => (answer = a),
    setServer: (url: string) => (serverUrl = url),
  };
}

const DRAFT = { tabId: TAB, mentions: ['@person.ada'], content: `my note ${GH}` };

describe('related worker: what is sent', () => {
  it('embedder not known yet: URL (from the tab), mentions and profile only; no title, no typed text', async () => {
    const w = world();
    const a = await w.worker.forDraft(DRAFT);
    expect(w.posted).toEqual([
      {
        path: '/api/v1/related',
        search: '',
        body: { url: PAGE, mentions: ['@person.ada'], profile: 'work', limit: 5, no_hosted_embedding: true },
      },
    ]);
    expect(a).toMatchObject({ status: 'ok', draftSent: false, withheld: 'unknown' });
  });

  it('embedding hosted (no opt-in yet): no draft content and no title sent; the answer says why', async () => {
    const w = world();
    w.embeddings.note(w.serverOrigin, 'hosted');
    const a = await w.worker.forDraft(DRAFT);
    expect(w.posted[0].body).not.toHaveProperty('content');
    expect(w.posted[0].body).not.toHaveProperty('title');
    expect(a).toMatchObject({ status: 'ok', draftSent: false, withheld: 'hosted' });
  });

  it.each(['local', 'none'] as const)('embedding %s: title and typed text go out, redacted', async (kind) => {
    const w = world();
    w.embeddings.note(w.serverOrigin, kind);
    const a = await w.worker.forDraft(DRAFT);
    expect(w.posted[0].body).toEqual({
      url: PAGE,
      title: expect.not.stringContaining(GH),
      content: expect.not.stringContaining(GH),
      mentions: ['@person.ada'],
      profile: 'work',
      limit: 5,
      no_hosted_embedding: true,
    });
    expect(String(w.posted[0].body.content)).toContain('my note');
    expect(a).toMatchObject({ status: 'ok', draftSent: true });
    expect(a).not.toHaveProperty('withheld');
  });

  it('a server that answers hosted is not sent the draft again', async () => {
    const w = world({ answer: { ...ANSWER, embedding: 'hosted' } });
    w.embeddings.note(w.serverOrigin, 'local');
    await w.worker.forDraft(DRAFT);
    await w.worker.forDraft(DRAFT);
    expect(w.posted[1].body).not.toHaveProperty('content');
    expect(w.embeddings.get(w.serverOrigin)).toBe('hosted');
  });

  it("a related answer's embedding is the server's kind: it replaces the cached one, none included", async () => {
    const w = world({ answer: { ...ANSWER, embedding: 'local' } });
    w.embeddings.note(w.serverOrigin, 'hosted');
    await w.worker.forDraft(DRAFT);
    expect(w.embeddings.get(w.serverOrigin)).toBe('local');
    w.setAnswer({ ...ANSWER, embedding: 'none' });
    await w.worker.forDraft(DRAFT);
    expect(w.embeddings.get(w.serverOrigin)).toBe('none');
  });

  it('the embedder is known per server: another origin starts unknown', async () => {
    const w = world();
    w.embeddings.note('http://localhost:9999', 'local');
    await w.worker.forDraft(DRAFT);
    expect(w.posted[0].body).not.toHaveProperty('content');
  });

  it('no profile and no mentions: neither field is sent; blank typed text is not sent', async () => {
    const w = world({ profile: '' });
    w.embeddings.note(w.serverOrigin, 'local');
    await w.worker.forDraft({ tabId: TAB, content: '   ' });
    expect(w.posted[0].body).toEqual({ url: PAGE, title: expect.any(String), limit: 5, no_hosted_embedding: true });
  });
});

describe('related worker: the profile is the worker’s (FR-22)', () => {
  it("sends the worker's profile on the server in effect; a page's is ignored", async () => {
    const w = world({ profile: 'research' });
    await w.worker.forDraft({ ...DRAFT, profile: 'work' } as never);
    expect(w.profileAsked).toEqual([LOCAL]);
    expect(w.posted[0].body.profile).toBe('research');
  });

  it('a profile that cannot be known (no pick, default unreadable): nothing is sent, refused', async () => {
    const w = world({ profile: null });
    w.embeddings.note(w.serverOrigin, 'local');
    await expect(w.worker.forDraft(DRAFT)).rejects.toBeInstanceOf(SettingsUnavailable);
    expect(w.posted).toEqual([]);
  });

  it('lookups off: the profile is not even read', async () => {
    const w = world({ lookups: false });
    await w.worker.forDraft(DRAFT);
    expect(w.profileAsked).toEqual([]);
  });
});

describe('related worker: the server refuses a hosted embedder too (FR-19 amendment)', () => {
  it.each([undefined, 'hosted', 'local', 'none'] as const)('every related body carries no_hosted_embedding: true (kind %s)', async (kind) => {
    const w = world();
    if (kind) w.embeddings.note(w.serverOrigin, kind);
    await w.worker.forDraft(DRAFT);
    expect(w.posted[0].body.no_hosted_embedding).toBe(true);
  });

  it('takes the flag from the hosted decision for the server in effect', async () => {
    const w = world({ probe: 'local' });
    await w.worker.forDraft(DRAFT);
    expect(mockRefusesHosted).toHaveBeenCalledWith({ serverUrl: LOCAL });
    expect(w.posted[0].body.no_hosted_embedding).toBe(true);
  });

  it('leaves no_hosted_embedding out for a server opted in to hosted', async () => {
    mockRefusesHosted.mockReturnValue(false);
    const w = world({ probe: 'local' });
    await w.worker.forDraft(DRAFT);
    expect(w.posted).toHaveLength(1);
    expect(w.posted[0].body).not.toHaveProperty('no_hosted_embedding');
  });

  /**
   * A server double that honours the flag as dpkms does: a hosted
   * embedder embeds the draft only when the body does not refuse it, and
   * every answer names the server's embedder, embedded or not.
   */
  function switchingServer() {
    let embedder: 'local' | 'hosted' = 'local';
    const embedded: string[] = [];
    const posted: Array<Record<string, unknown>> = [];
    const fetchImpl = (async (url: string, init: RequestInit) => {
      const u = new URL(url);
      if (u.pathname === '/api/v1/suggest/tags')
        return new Response(JSON.stringify({ data: [], model: 'none', embedding: embedder }), { status: 200 });
      const body = JSON.parse(String(init.body)) as Record<string, unknown>;
      posted.push(body);
      const text = [body.title, body.content].filter(Boolean).join('\n\n');
      const runs = text !== '' && (embedder === 'local' || body.no_hosted_embedding !== true);
      if (runs) embedded.push(`${embedder}:${text}`);
      const similar = { object_id: 's1', title: 'Similar', type: 'note', created_at: '2026-11-02T09:00:00Z', reason: 'similar', stance: null };
      return new Response(JSON.stringify({ data: runs ? [similar] : [], seen_before: null, embedding: embedder }), {
        status: 200,
      });
    }) as unknown as typeof fetch;
    const embeddings = new EmbeddingKinds();
    const worker = new RelatedWorker({
      connect: async () => ({
        serverUrl: LOCAL,
        rules: { domainAllow: [], domainDeny: [], redactEnabled: true, redactCustom: [] },
        api: createApiClient({ baseUrl: LOCAL, token: 't', fetchImpl }),
      }),
      lookupsEnabled: async () => true,
      tabInfo: { get: async () => ({ url: PAGE, incognito: false, title: 'Orbital' }) },
      embeddings,
      profile: async () => '',
    });
    return { worker, embeddings, embedded, posted, switchTo: (k: 'local' | 'hosted') => (embedder = k) };
  }

  it('probe said local, then the server switched to hosted: the flag keeps the draft from it, the answer says hosted, and the next request carries no title and no typed text', async () => {
    const s = switchingServer();
    const first = await s.worker.forDraft(DRAFT);
    expect(first).toMatchObject({ status: 'ok', embedding: 'local', draftSent: true });
    expect(s.embedded).toHaveLength(1);

    s.switchTo('hosted');
    const switched = await s.worker.forDraft(DRAFT);
    // The worker's kind is stale (local): it still sends title and text, with the flag.
    expect(s.posted[1]).toMatchObject({ title: 'Orbital', content: expect.stringContaining('my note'), no_hosted_embedding: true });
    expect(s.embedded.filter((e) => e.startsWith('hosted:'))).toEqual([]);
    expect(switched).toMatchObject({ status: 'ok', embedding: 'hosted', rows: [] });
    expect(s.embeddings.get(LOCAL)).toBe('hosted');

    // Hosted learned: no title, no typed text; the textless answer still says hosted, so it stays.
    const next = await s.worker.forDraft(DRAFT);
    const after = await s.worker.forDraft(DRAFT);
    for (const body of s.posted.slice(2)) {
      expect(body).not.toHaveProperty('title');
      expect(body).not.toHaveProperty('content');
      expect(body.no_hosted_embedding).toBe(true);
    }
    expect(next).toMatchObject({ status: 'ok', embedding: 'hosted', draftSent: false, withheld: 'hosted' });
    expect(after).toMatchObject({ draftSent: false, withheld: 'hosted' });
    expect(s.embedded).toHaveLength(1);
  });
});

describe('related worker: learning the embedder (ADR-092 rule 18)', () => {
  it('kind not known: one GET /suggest/tags?q=a&limit=1 first, with no page data, then related', async () => {
    const w = world({ probe: 'local' });
    await w.worker.forDraft(DRAFT);
    expect(w.probes).toEqual([{ origin: w.serverOrigin, path: '/api/v1/suggest/tags', search: '?q=a&limit=1', method: 'GET', body: undefined }]);
    expect(w.posted).toHaveLength(1);
  });

  it.each(['local', 'none'] as const)('probe answers %s: the first related request carries title and typed text (similar leg)', async (kind) => {
    const w = world({ probe: kind });
    const a = await w.worker.forDraft(DRAFT);
    expect(w.posted[0].body).toMatchObject({ title: expect.stringContaining('Orbital'), content: expect.stringContaining('my note') });
    expect(a).toMatchObject({ status: 'ok', draftSent: true });
    expect(a).not.toHaveProperty('withheld');
    expect(w.embeddings.get(w.serverOrigin)).toBe(kind);
  });

  it('probe answers hosted: no title, no typed text; the answer says hosted', async () => {
    const w = world({ probe: 'hosted' });
    const a = await w.worker.forDraft(DRAFT);
    expect(w.posted[0].body).toEqual({ url: PAGE, mentions: ['@person.ada'], profile: 'work', limit: 5, no_hosted_embedding: true });
    expect(a).toMatchObject({ status: 'ok', draftSent: false, withheld: 'hosted' });
  });

  it('no title or typed text before the kind is known: related waits for the probe', async () => {
    let answer!: (kind: string) => void;
    const w = world({ probe: { held: new Promise<string>((r) => (answer = r)) } });
    const first = w.worker.forDraft(DRAFT);
    const second = w.worker.forDraft(DRAFT);
    await new Promise((r) => setTimeout(r, 10));
    expect(w.probes).toHaveLength(1);
    expect(w.posted).toEqual([]);
    answer('hosted');
    await Promise.all([first, second]);
    expect(w.posted).toHaveLength(2);
    for (const p of w.posted) {
      expect(p.body).not.toHaveProperty('title');
      expect(p.body).not.toHaveProperty('content');
    }
  });

  it('probed once per server for the worker lifetime, whatever it answered', async () => {
    const w = world({ probe: 'local' });
    await w.worker.forDraft(DRAFT);
    await w.worker.forDraft(DRAFT);
    await w.worker.forDraft(DRAFT);
    expect(w.probes).toHaveLength(1);
  });

  it('a failed probe (an older server) leaves the kind unknown and is not retried: the draft stays home until an answer names it', async () => {
    const w = world({ probe: 'missing', answer: { ...ANSWER, embedding: 'hosted' } });
    const a = await w.worker.forDraft(DRAFT);
    const b = await w.worker.forDraft(DRAFT);
    expect(w.probes).toHaveLength(1);
    expect(a).toMatchObject({ status: 'ok', draftSent: false, withheld: 'unknown' });
    expect(b).toMatchObject({ status: 'ok', draftSent: false, withheld: 'hosted' });
    for (const p of w.posted) {
      expect(p.body).not.toHaveProperty('title');
      expect(p.body).not.toHaveProperty('content');
    }
  });

  it('another server is probed on its own', async () => {
    const w = world({ probe: 'local' });
    await w.worker.forDraft(DRAFT);
    w.setServer('http://localhost:9999');
    await w.worker.forDraft(DRAFT);
    expect(w.probes.map((p) => p.origin)).toEqual([w.serverOrigin, 'http://localhost:9999']);
  });

  it('a kind already known (a related answer said hosted) needs no probe', async () => {
    const w = world({ probe: 'local', answer: { ...ANSWER, embedding: 'hosted' } });
    w.embeddings.note(w.serverOrigin, 'hosted');
    await w.worker.forDraft(DRAFT);
    expect(w.probes).toEqual([]);
    expect(w.posted[0].body).not.toHaveProperty('content');
  });

  it.each<[string, Parameters<typeof world>[0]]>([
    ['lookups off', { lookups: false }],
    ['a remote server', { serverUrl: REMOTE }],
    ['a page never looked up', { rules: { domainDeny: ['example.com'] } }],
  ])('no probe under the lookups gate: %s', async (_, opts) => {
    const w = world({ probe: 'local', ...opts });
    await w.worker.forDraft(DRAFT);
    expect(w.probes).toEqual([]);
    expect(w.posted).toEqual([]);
  });

  it('an unrecognised kind, from a suggest or a related answer, leaves it unknown: the draft stays home', async () => {
    const w = world({ probe: 'cloud', answer: { ...ANSWER, embedding: 'remote' as never } });
    await w.worker.forDraft(DRAFT);
    const a = await w.worker.forDraft(DRAFT);
    expect(w.embeddings.get(w.serverOrigin)).toBeUndefined();
    for (const p of w.posted) expect(p.body).not.toHaveProperty('content');
    expect(a).toMatchObject({ draftSent: false, withheld: 'unknown' });
  });

  it('EmbeddingKinds.fromSuggest replaces the kind (the probe, and every suggest answer the suggest worker gets)', async () => {
    const w = world({ probe: 'hosted' });
    await w.worker.forDraft(DRAFT);
    const later: SuggestResponse = { data: [], model: 'none', embedding: 'local' };
    w.embeddings.fromSuggest(w.serverOrigin, later);
    const a = await w.worker.forDraft(DRAFT);
    expect(w.posted[1].body).toHaveProperty('content');
    expect(a).toMatchObject({ draftSent: true });
  });
});

describe('related worker: the answer', () => {
  it('rows, seen-before and embedding as the server answered them', async () => {
    const w = world();
    const a = await w.worker.forDraft(DRAFT);
    expect(a).toEqual({
      status: 'ok',
      rows: [
        { objectId: 'o4', title: 'Notes with Ada', type: 'note', createdAt: '2026-10-28T14:10:00Z', reason: 'shared_mention', stance: null },
        { objectId: 'o9', title: 'Orbital primer', type: 'article', createdAt: '2026-11-02T09:00:00Z', reason: 'same_source', stance: 'lean-agree' },
      ],
      seenBefore: { objectId: 'o9', capturedAt: '2026-11-02T09:00:00Z', count: 2 },
      embedding: 'none',
      draftSent: false,
      withheld: 'unknown',
    });
  });

  it("a restricted caller's rows carry no stance key", async () => {
    const w = world({ answer: { data: [{ object_id: 'o1', title: 't', type: 'note', created_at: '', reason: 'similar' }], seen_before: null, embedding: 'none' } });
    const a = await w.worker.forDraft(DRAFT);
    expect(a.status === 'ok' && a.rows[0]).not.toHaveProperty('stance');
  });
});

describe('related worker: refusals send nothing', () => {
  it('lookups off in options', async () => {
    const w = world({ lookups: false });
    expect(await w.worker.forDraft(DRAFT)).toEqual({ status: 'off', reason: 'lookups' });
    expect(w.posted).toEqual([]);
  });

  it('a remote server, lookups on or not: remote lookups stay off', async () => {
    const w = world({ serverUrl: REMOTE, lookups: true });
    expect(await w.worker.forDraft(DRAFT)).toEqual({ status: 'off', reason: 'remote' });
    expect(w.posted).toEqual([]);
  });

  it.each<[string, TabFacts]>([
    ['incognito', { url: PAGE, incognito: true }],
    ['not http(s)', { url: 'file:///etc/hosts', incognito: false }],
    ["the server's own page", { url: `${LOCAL}/ui`, incognito: false }],
    ['a credential-shaped URL', { url: 'https://example.com/cb?code=abc', incognito: false }],
  ])('%s', async (_, tab) => {
    const w = world();
    w.tabs.set(TAB, tab);
    expect(await w.worker.forDraft(DRAFT)).toEqual({ status: 'off', reason: 'page' });
    expect(w.posted).toEqual([]);
  });

  it('a domain the lists refuse', async () => {
    const w = world({ rules: { domainDeny: ['example.com'] } });
    expect(await w.worker.forDraft(DRAFT)).toEqual({ status: 'off', reason: 'page' });
    expect(w.posted).toEqual([]);
  });

  it('a closed tab', async () => {
    const w = world();
    expect(await w.worker.forDraft({ ...DRAFT, tabId: 99 })).toEqual({ status: 'off', reason: 'page' });
  });

  it.each([
    ['a tab id that is not a number', { tabId: '5' }],
    ['a mention that is not @ns.name', { mentions: ['<x>'] }],
    ['typed text that is not text', { content: 5 }],
  ])('%s is refused', async (_, patch) => {
    const w = world();
    await expect(w.worker.forDraft({ ...DRAFT, ...patch } as never)).rejects.toThrow(TypeError);
    expect(w.posted).toEqual([]);
  });
});
