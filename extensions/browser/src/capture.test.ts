/**
 * @jest-environment node
 */
import type { BoundToken } from './server-change';
import { buildAnalyzeRequest } from './capture';
import { ApiService } from './worker/api';

const base = { captureUrl: 'https://a.test/p', title: 'T', hint: '', note: '', profile: '' };

describe('buildAnalyzeRequest', () => {
  it('builds the minimal body', () => {
    expect(buildAnalyzeRequest(base, 'k')).toEqual({
      content: 'https://a.test/p',
      type: 'url',
      source: 'browser-extension',
      source_title: 'T',
      idempotency_key: 'k',
    });
  });
  it('includes parsed hints, mentions, profile and note', () => {
    const r = buildAnalyzeRequest(
      { ...base, hint: '@a.b #x word', note: ' n ', profile: 'work' },
      'k',
    );
    expect(r).toMatchObject({
      hints: ['x', 'word'],
      mentions: ['@a.b'],
      profile: 'work',
      note: 'n',
    });
  });
  it('sends an escaped @ as a literal hint, never a mention', () => {
    const r = buildAnalyzeRequest({ ...base, hint: '\\@acme.corp jo@acme.com' }, 'k');
    expect(r.hints).toEqual(['@acme.corp', 'jo@acme.com']);
    expect(r.mentions).toBeUndefined();
  });
});

/**
 * Suggestion feedback (the server's `suggestions_feedback` capture field)
 * has no path out of the extension yet: its Firefox consent
 * (technicalAndInteraction) cannot be read until Exo exposes the grant.
 * The capture body is pinned on the wire, as the worker serializes it, to
 * exactly the fields below, so a feedback field under any name fails here.
 */
describe('analyze request on the wire', () => {
  const FIELDS = ['content', 'hints', 'idempotency_key', 'mentions', 'note', 'profile', 'source', 'source_title', 'type'];

  async function sent(input: Parameters<typeof buildAnalyzeRequest>[0]) {
    const bodies: string[] = [];
    const fetchImpl = (async (_: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(String(init?.body));
      return new Response(JSON.stringify({ job_id: 'j' }), { status: 202, headers: { 'Content-Type': 'application/json' } });
    }) as typeof fetch;
    const store = <T>(v: T) => ({ ready: Promise.resolve(), get: () => v, set: async () => undefined });
    const token: BoundToken = { origin: 'https://ctxt.example.test', token: 't' };
    const api = new ApiService({
      serverUrl: store('https://ctxt.example.test'),
      token: store(token),
      defaultServerUrl: '',
      fetchImpl,
      rules: { domainAllow: store<string[]>([]), domainDeny: store<string[]>([]), redactEnabled: store(true), redactCustom: store<string[]>([]) },
    });
    await api.analyze(buildAnalyzeRequest(input, 'k'));
    expect(bodies).toHaveLength(1);
    return JSON.parse(bodies[0]) as Record<string, unknown>;
  }

  it('carries exactly the capture fields, with every optional one set', async () => {
    const body = await sent({ ...base, hint: '@a.b #x', note: 'n', profile: 'work' });
    expect(Object.keys(body).sort()).toEqual(FIELDS);
  });

  it('carries no suggestions_feedback', async () => {
    const body = await sent({ ...base, hint: '@a.b #x', note: 'n', profile: 'work' });
    expect(body).not.toHaveProperty('suggestions_feedback');
  });
});
