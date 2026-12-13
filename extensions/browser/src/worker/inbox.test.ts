/** @jest-environment node */
/**
 * Note to inbox in the worker: the active tab is resolved here, refused
 * like a capture, checked against the domain lists, counted against the
 * daily limit, then sent through the real job runtime and API client to a
 * fake server. Every body is asserted as posted.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import { createApiClient } from '../api/client';
import { createCaptureJobs } from '../jobs/registry';
import { createCaptureStore } from '../models/captures';
import { createDailyLimit } from '../models/daily-limit';
import { CaptureOff, CaptureRefused, type OutboundRules } from '../models/outbound';
import { isLimitReached } from '../services/contracts';
import type { InboxNote } from '../services/inbox';
import type { CaptureSettings, TabFacts } from './capture';
import { InboxWorker } from './inbox';

const SERVER = 'http://kb.test:8080';
const PAGE = 'https://example.com/post?id=7';
const GH = 'ghp_' + 'c'.repeat(36);

interface Call {
  method: string;
  path: string;
  body: Record<string, unknown>;
}

function world() {
  const clock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const calls: Call[] = [];
  const settings: CaptureSettings = {
    serverUrl: `${SERVER}/`,
    defaultProfile: '',
    defaultPipeline: '',
    rules: { domainAllow: [], domainDeny: [], redactEnabled: true, redactCustom: [] } as OutboundRules,
  };
  let dailyLimit = 500;
  const fetchImpl = async (url: string, init: RequestInit) => {
    calls.push({
      method: String(init.method),
      path: new URL(url).pathname,
      body: JSON.parse(String(init.body)) as Record<string, unknown>,
    });
    const text = JSON.stringify({ id: `obj-${calls.length}`, type: 'note', created_at: '', updated_at: '' });
    return { status: 201, ok: true, text: async () => text } as Response;
  };
  const captures = createCaptureStore({ adapter, now: clock.now });
  const jobs = createCaptureJobs({
    adapter,
    captures,
    limit: createDailyLimit({ adapter, now: clock.now, limit: () => dailyLimit }),
    connect: () => ({
      serverUrl: settings.serverUrl,
      rules: settings.rules,
      api: createApiClient({ baseUrl: settings.serverUrl, token: 'tok', fetchImpl: fetchImpl as unknown as typeof fetch }),
    }),
    alarms: createFakeAlarms(clock),
    now: clock.now,
  });
  const tab = { current: { url: PAGE, incognito: false } as TabFacts | undefined };
  const worker = new InboxWorker({ captures, jobs, activeTab: async () => tab.current, settings: async () => settings });

  return {
    calls,
    settings,
    captures,
    tab,
    setDailyLimit: (n: number) => (dailyLimit = n),
    async send(input: InboxNote) {
      const r = await worker.send(input);
      await jobs.settled();
      return r;
    },
  };
}

type World = ReturnType<typeof world>;

async function refusal(w: World, input: InboxNote = { content: 'a thought' }) {
  const err = await w.send(input).catch((e: unknown) => e);
  expect(w.calls).toHaveLength(0);
  expect(await w.captures.list()).toHaveLength(0);
  return err;
}

describe('note to inbox: the posted body', () => {
  it('posts content, the active tab URL as source, the note, hints, mentions, profile and stance', async () => {
    const w = world();
    await w.send({
      content: 'compare with the 2019 paper',
      note: 'why I kept it',
      hints: ['reading'],
      mentions: ['@project.ctxt'],
      profile: 'work',
      stance: 'lean-agree',
    });
    expect(w.calls).toHaveLength(1);
    const [{ method, path, body }] = w.calls;
    expect(method).toBe('POST');
    expect(path).toBe('/api/v1/inbox');
    expect(body).toEqual({
      content: 'compare with the 2019 paper',
      source: PAGE,
      inbox_note: 'why I kept it',
      hints: ['reading'],
      mentions: ['@project.ctxt'],
      profile: 'work',
      stance: 'lean-agree',
      idempotency_key: expect.any(String),
    });
  });

  it('omits what is empty: no note, hints, mentions or stance unless given', async () => {
    const w = world();
    await w.send({ content: 'just this', note: '  ', hints: [], mentions: [] });
    expect(w.calls[0].body).toEqual({ content: 'just this', source: PAGE, idempotency_key: expect.any(String) });
  });

  it('profile defaults to the one set in options', async () => {
    const w = world();
    w.settings.defaultProfile = 'research';
    await w.send({ content: 'x' });
    expect(w.calls[0].body.profile).toBe('research');
  });

  it('takes the source from the browser, never from the caller', async () => {
    const w = world();
    await w.send({ content: 'x', url: 'https://elsewhere.test/', source: 'https://elsewhere.test/' } as InboxNote);
    expect(w.calls[0].body.source).toBe(PAGE);
  });

  it('redacts content, note and hints before they leave the worker', async () => {
    const w = world();
    await w.send({ content: `token ${GH}`, note: `see ${GH}`, hints: [GH] });
    const posted = JSON.stringify(w.calls[0].body);
    expect(posted).not.toContain(GH);
    expect(posted).toContain('[GITHUB_PAT_REDACTED]');
  });

  it('is stored as a done note capture once the server answers', async () => {
    const w = world();
    const { captureId } = await w.send({ content: 'x' });
    const c = await w.captures.get(captureId);
    expect(c).toMatchObject({ kind: 'note', state: 'done', objectId: 'obj-1', url: PAGE });
  });
});

describe('note to inbox: refusals, nothing sent', () => {
  it('an incognito tab', async () => {
    const w = world();
    w.tab.current = { url: PAGE, incognito: true };
    const err = await refusal(w);
    expect(err).toBeInstanceOf(CaptureRefused);
    expect((err as CaptureRefused).reason).toBe('incognito');
  });

  it('a page on the configured server', async () => {
    const w = world();
    w.tab.current = { url: `${SERVER}/objects/1`, incognito: false };
    expect(((await refusal(w)) as CaptureRefused).reason).toBe('server');
  });

  it.each(['chrome://settings', 'file:///etc/hosts', 'about:blank', undefined])('a tab at %s', async (url) => {
    const w = world();
    w.tab.current = { url, incognito: false };
    expect(((await refusal(w)) as CaptureRefused).reason).toBe('scheme');
  });

  it('no active tab', async () => {
    const w = world();
    w.tab.current = undefined;
    expect(((await refusal(w)) as CaptureRefused).reason).toBe('scheme');
  });

  it('a page the domain lists refuse: CaptureOff', async () => {
    const w = world();
    w.settings.rules.domainDeny = ['example.com'];
    expect(await refusal(w)).toBeInstanceOf(CaptureOff);
  });

  it('past the daily limit: LimitReached, counted before any server call, nothing left staged', async () => {
    const w = world();
    w.setDailyLimit(0);
    expect(isLimitReached(await refusal(w))).toBe(true);
  });

  it('empty content', async () => {
    const w = world();
    expect(await refusal(w, { content: '   ' })).toBeInstanceOf(Error);
  });

  it('a stance outside the five, or a malformed mention', async () => {
    const w = world();
    expect(await refusal(w, { content: 'x', stance: 'maybe' as never })).toBeInstanceOf(Error);
    expect(await refusal(w, { content: 'x', mentions: ['@Nope'] })).toBeInstanceOf(Error);
  });

  it('the refusal message names no URL', async () => {
    const w = world();
    w.tab.current = { url: `${SERVER}/objects/1`, incognito: false };
    const err = (await refusal(w)) as Error;
    expect(err.message).not.toMatch(/https?:|kb\.test/);
  });
});
