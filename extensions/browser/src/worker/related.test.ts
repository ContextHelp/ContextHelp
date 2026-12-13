/** @jest-environment node */
/**
 * Related and seen-before in the worker (FR-19, ADR-092 rules 8, 18): the
 * tab is read from the browser, the lookup, domain and redaction rules
 * apply, and the title and typed text go out only when the server's
 * embedder is known not to be hosted. Every body is asserted as posted,
 * through the real API client against a fake server.
 */
import { createApiClient } from '../api/client';
import type { RelatedDraftResponse } from '../api/types';
import type { OutboundRules } from '../models/outbound';
import type { TabFacts } from './capture';
import { EmbeddingKinds, RelatedWorker } from './related';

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

function world(opts: { serverUrl?: string; lookups?: boolean; rules?: Partial<OutboundRules>; answer?: RelatedDraftResponse } = {}) {
  const posted: Array<{ path: string; search: string; body: Record<string, unknown> }> = [];
  let answer = opts.answer ?? ANSWER;
  const fetchImpl = (async (url: string, init: RequestInit) => {
    const u = new URL(url);
    posted.push({ path: u.pathname, search: u.search, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    return new Response(JSON.stringify(answer), { status: 200 });
  }) as unknown as typeof fetch;
  const serverUrl = opts.serverUrl ?? LOCAL;
  const rules: OutboundRules = { domainAllow: [], domainDeny: [], redactEnabled: true, redactCustom: [], ...opts.rules };
  const tabs = new Map<number, TabFacts & { title?: string }>([[TAB, { url: PAGE, incognito: false, title: `Orbital ${GH}` }]]);
  const embeddings = new EmbeddingKinds();
  const worker = new RelatedWorker({
    connect: async () => ({ serverUrl, rules, api: createApiClient({ baseUrl: serverUrl, token: 't', fetchImpl }) }),
    lookupsEnabled: async () => opts.lookups ?? true,
    tabInfo: {
      get: async (id) => {
        const t = tabs.get(id);
        if (!t) throw new Error(`No tab with id: ${id}.`);
        return t;
      },
    },
    embeddings,
  });
  return { worker, posted, tabs, embeddings, serverOrigin: new URL(serverUrl).origin, setAnswer: (a: RelatedDraftResponse) => (answer = a) };
}

const DRAFT = { tabId: TAB, mentions: ['@person.ada'], content: `my note ${GH}`, profile: 'work' };

describe('related worker: what is sent', () => {
  it('embedder not known yet: URL (from the tab), mentions and profile only; no title, no typed text', async () => {
    const w = world();
    const a = await w.worker.forDraft(DRAFT);
    expect(w.posted).toEqual([
      { path: '/api/v1/related', search: '', body: { url: PAGE, mentions: ['@person.ada'], profile: 'work', limit: 5 } },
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

  it('the embedder is known per server: another origin starts unknown', async () => {
    const w = world();
    w.embeddings.note('http://localhost:9999', 'local');
    await w.worker.forDraft(DRAFT);
    expect(w.posted[0].body).not.toHaveProperty('content');
  });

  it('no profile and no mentions: neither field is sent; blank typed text is not sent', async () => {
    const w = world();
    w.embeddings.note(w.serverOrigin, 'local');
    await w.worker.forDraft({ tabId: TAB, content: '   ', profile: null });
    expect(w.posted[0].body).toEqual({ url: PAGE, title: expect.any(String), limit: 5 });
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
