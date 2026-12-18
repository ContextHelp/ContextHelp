/** @jest-environment node */
/**
 * Note to inbox in the worker: the tab the panel names is read here from
 * the browser, refused like a capture, checked against the domain lists, counted against the
 * daily limit, then sent through the real job runtime and API client to a
 * fake server. Every body is asserted as posted.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import { createApiClient } from '../api/client';
import { createCaptureJobs } from '../jobs/registry';
import { createCaptureStore } from '../models/captures';
import { seededCaptureCounter } from './testing/day-counter';
import { MAX_MARKDOWN_BYTES } from '../models/markdown';
import { CaptureOff, CaptureRefused, REFUSED_TEXT, type OutboundRules } from '../models/outbound';
import { isLimitReached } from '../services/contracts';
import type { InboxNote } from '../services/inbox';
import type { CaptureSettings, TabFacts } from './capture';
import { InboxWorker } from './inbox';

const SERVER = 'http://kb.test:8080';
const PAGE = 'https://example.com/post?id=7';
const OTHER = 'https://other.test/read';
const TAB = 5;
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
    serverUrl: SERVER,
    // Stamped by the worker: the session's pick on this server, else the options default.
    profile: 'work',
    pipeline: '',
    rules: { domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] } as OutboundRules,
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
    limit: seededCaptureCounter({ adapter, now: clock.now, limit: () => dailyLimit }),
    connect: () => ({
      serverUrl: settings.serverUrl,
      rules: settings.rules,
      api: createApiClient({ baseUrl: settings.serverUrl, token: 'tok', fetchImpl: fetchImpl as unknown as typeof fetch }),
    }),
    alarms: createFakeAlarms(clock),
    now: clock.now,
  });
  // The browser's tabs by id; a missing id is a closed tab (tabs.get rejects).
  const tabs = new Map<number, TabFacts>([
    [TAB, { url: PAGE, incognito: false }],
    [9, { url: OTHER, incognito: false }],
  ]);
  const reads: number[] = [];
  const tabInfo = {
    get: async (id: number) => {
      reads.push(id);
      const t = tabs.get(id);
      if (!t) throw new Error(`No tab with id: ${id}.`);
      return t;
    },
  };
  const tab = {
    set current(t: TabFacts) {
      tabs.set(TAB, t);
    },
  };
  const worker = new InboxWorker({ captures, jobs, tabInfo, settings: async () => settings });

  return {
    calls,
    settings,
    captures,
    tab,
    tabs,
    reads,
    setDailyLimit: (n: number) => (dailyLimit = n),
    async send(input: Omit<InboxNote, 'tabId'> & { tabId?: number }) {
      const r = await worker.send({ tabId: TAB, ...input });
      await jobs.settled();
      return r;
    },
  };
}

type World = ReturnType<typeof world>;

async function refusal(w: World, input: Parameters<World['send']>[0] = { content: 'a thought' }) {
  const err = await w.send(input).catch((e: unknown) => e);
  expect(w.calls).toHaveLength(0);
  expect(await w.captures.list()).toHaveLength(0);
  return err;
}

describe('note to inbox: the posted body', () => {
  it('posts content, the named tab URL as source, the note, hints, mentions, the stamped profile and stance', async () => {
    const w = world();
    await w.send({
      content: 'compare with the 2019 paper',
      note: 'why I kept it',
      hints: ['reading'],
      mentions: ['@project.ctxt'],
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

  it('omits what is empty: no note, hints, mentions, stance or profile unless given', async () => {
    const w = world();
    w.settings.profile = '';
    await w.send({ content: 'just this', note: '  ', hints: [], mentions: [] });
    expect(w.calls[0].body).toEqual({ content: 'just this', source: PAGE, idempotency_key: expect.any(String) });
  });

  it('the profile is the stamped one; one the caller names is ignored', async () => {
    const w = world();
    w.settings.profile = 'research';
    await w.send({ content: 'x', profile: 'other' } as unknown as InboxNote);
    expect(w.calls[0].body.profile).toBe('research');
  });

  it('refuses, storing and sending nothing, while the profile cannot be known', async () => {
    const w = world();
    w.settings.profile = null;
    await expect(w.send({ content: 'x' })).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'defaultProfile' });
    expect(w.calls).toEqual([]);
  });

  it('reads the tab the panel names from the browser and sends its URL', async () => {
    const w = world();
    await w.send({ tabId: 9, content: 'x' });
    expect(w.reads).toEqual([9]);
    expect(w.calls[0].body.source).toBe(OTHER);
  });

  it('takes the source from the browser, never from the caller', async () => {
    const w = world();
    await w.send({ content: 'x', url: 'https://elsewhere.test/', source: 'https://elsewhere.test/' } as Parameters<World['send']>[0]);
    expect(w.calls[0].body.source).toBe(PAGE);
  });

  it('content, note and hints at the size cap are sent', async () => {
    const w = world();
    const full = 'a'.repeat(MAX_MARKDOWN_BYTES);
    await w.send({ content: full, note: full, hints: ['b'.repeat(MAX_MARKDOWN_BYTES)] });
    expect(w.calls).toHaveLength(1);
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

  it('the named tab is gone: refused with a fixed text, nothing staged', async () => {
    const w = world();
    w.tabs.delete(TAB);
    const err = (await refusal(w)) as CaptureRefused;
    expect(err).toBeInstanceOf(CaptureRefused);
    expect(err.reason).toBe('gone');
    expect(err.message).toBe(REFUSED_TEXT.gone);
    expect(err.message).not.toMatch(/https?:|\d/);
  });

  it.each([
    ['content', { content: 'a'.repeat(MAX_MARKDOWN_BYTES + 1) }],
    ['content, counted in UTF-8 bytes', { content: 'é'.repeat(MAX_MARKDOWN_BYTES / 2 + 1) }],
    ['the note', { content: 'x', note: 'n'.repeat(MAX_MARKDOWN_BYTES + 1) }],
    ['the hints, together', { content: 'x', hints: ['h'.repeat(MAX_MARKDOWN_BYTES / 2), 'h'.repeat(MAX_MARKDOWN_BYTES / 2 + 1)] }],
  ])('%s over the size cap: refused with a fixed text, before the tab is read', async (_, input) => {
    const w = world();
    const err = (await refusal(w, input)) as CaptureRefused;
    expect(err).toBeInstanceOf(CaptureRefused);
    expect(err.reason).toBe('size');
    expect(err.message).toBe(REFUSED_TEXT.size);
    expect(w.reads).toEqual([]);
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
